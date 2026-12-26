package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/pulse-reader/app/internal/httpapi"
	"github.com/pulse-reader/app/internal/store"
	"github.com/pulse-reader/app/internal/syncer"
)

func TestPasswordChangeIsRateLimitedWithoutLockingSignIn(t *testing.T) {
	pool, _, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	session := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	const wrong = `{"currentPassword":"not-the-password","newPassword":"another-long-password"}`
	for attempt := 1; attempt <= 10; attempt++ {
		if response := authenticatedRequest(t, handler, http.MethodPost, "/api/auth/password", wrong, session); response.Code != http.StatusForbidden {
			t.Fatalf("attempt %d = %d %s, want 403", attempt, response.Code, response.Body.String())
		}
	}
	limited := authenticatedRequest(t, handler, http.MethodPost, "/api/auth/password", wrong, session)
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") == "" {
		t.Fatalf("11th attempt = %d, want 429 with Retry-After", limited.Code)
	}
	loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
}

func TestNULCharactersNeverReachTheDatabase(t *testing.T) {
	pool, _, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	session := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	for _, query := range []string{"a%00b", "%00", "%ff"} {
		if response := authenticatedRequest(t, handler, http.MethodGet, "/api/articles?q="+query, "", session); response.Code != http.StatusOK {
			t.Errorf("search %q = %d %s, want 200", query, response.Code, response.Body.String())
		}
	}
	escape := string(rune(92)) + "u0000"
	if response := authenticatedRequest(t, handler, http.MethodPost, "/api/folders", `{"name":"a`+escape+`b"}`, session); response.Code != http.StatusBadRequest {
		t.Errorf("folder name with NUL = %d, want 400", response.Code)
	}
	// An escaped backslash followed by the same letters is ordinary text.
	if response := authenticatedRequest(t, handler, http.MethodPost, "/api/folders", `{"name":"a`+string(rune(92))+escape+`b"}`, session); response.Code != http.StatusCreated {
		t.Errorf("folder name with an escaped backslash = %d %s, want 201", response.Code, response.Body.String())
	}
}
