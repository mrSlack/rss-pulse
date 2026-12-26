package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pulse-reader/app/internal/httpapi"
	"github.com/pulse-reader/app/internal/store"
	"github.com/pulse-reader/app/internal/syncer"
)

func TestRulesAPI(t *testing.T) {
	pool, _, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	reader := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	admin := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	created := authenticatedRequest(t, handler, http.MethodPost, "/api/rules", `{"term":"  Breaking  NEWS ","action":"hide"}`, reader)
	var rule store.Rule
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &rule) != nil || rule.Term != "breaking news" || rule.FeedID != nil {
		t.Fatalf("create = %d %s", created.Code, created.Body.String())
	}
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, "/api/rules", `{"term":"breaking news","action":"hide"}`, reader), http.StatusConflict, "rule.exists")
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, "/api/rules", `{"term":"x","action":"delete"}`, reader), http.StatusBadRequest, "rule.action_invalid")
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, "/api/rules", `{"term":"?","action":"read"}`, reader), http.StatusBadRequest, "rule.term_invalid")
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodDelete, "/api/rules/"+intString(rule.ID), "", admin), http.StatusNotFound, "rule.not_found")
	if response := authenticatedRequest(t, handler, http.MethodDelete, "/api/rules/"+intString(rule.ID), "", reader); response.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", response.Code, response.Body.String())
	}
	if list := authenticatedRequest(t, handler, http.MethodGet, "/api/rules", "", reader); list.Code != http.StatusOK || list.Body.String() != "[]\n" {
		t.Fatalf("list = %d %q", list.Code, list.Body.String())
	}
}
