package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/pulse-reader/app/internal/feeds"
	"github.com/pulse-reader/app/internal/httpapi"
	"github.com/pulse-reader/app/internal/store"
	"github.com/pulse-reader/app/internal/syncer"
)

type imagePage struct {
	Items []struct {
		ID     int64 `json:"id"`
		Images []struct {
			Src string `json:"src"`
			Alt string `json:"alt"`
		} `json:"images"`
	} `json:"items"`
}

func TestImageProxyServesOnlyImagesOfTheUsersArticles(t *testing.T) {
	pool, _, readerID := isolatedAPIDatabase(t)
	repository := store.New(pool)
	var loaded []string
	failing := false
	load := func(_ context.Context, address string) (feeds.Image, error) {
		loaded = append(loaded, address)
		if failing {
			return feeds.Image{}, errors.New("unavailable")
		}
		return feeds.Image{ContentType: "image/png", Body: []byte("png")}, nil
	}
	handler := httpapi.New(repository, syncer.NewControl(), false, httpapi.WithImageProxy(load))
	reader := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	admin := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	greaderFixture(t, pool, repository, readerID, 2)
	if _, err := pool.Exec(context.Background(), `UPDATE articles SET summary='<img src="/cover.jpg" alt="Cover">' WHERE title='Article 1'`); err != nil {
		t.Fatal(err)
	}

	articles := func(handler http.Handler) imagePage {
		t.Helper()
		var page imagePage
		response := authenticatedRequest(t, handler, http.MethodGet, "/api/articles", "", reader)
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 2 || len(page.Items[0].Images) != 1 || page.Items[1].Images == nil {
			t.Fatalf("articles = %d %s", response.Code, response.Body.String())
		}
		return page
	}
	page := articles(handler)
	source := page.Items[0].Images[0].Src
	if !strings.HasPrefix(source, "/api/articles/"+intString(page.Items[0].ID)+"/images/") || page.Items[0].Images[0].Alt != "Cover" {
		t.Fatalf("image = %+v", page.Items[0].Images[0])
	}

	// Nothing is requested for other users, other articles, or unknown keys.
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodGet, source, "", admin), http.StatusNotFound, "article.not_found")
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodGet, source+"0", "", reader), http.StatusNotFound, "article.image_not_found")
	other := strings.Replace(source, "/"+intString(page.Items[0].ID)+"/", "/"+intString(page.Items[1].ID)+"/", 1)
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodGet, other, "", reader), http.StatusNotFound, "article.image_not_found")
	if len(loaded) != 0 {
		t.Fatalf("refused requests loaded %v", loaded)
	}

	response := authenticatedRequest(t, handler, http.MethodGet, source, "", reader)
	if response.Code != http.StatusOK || response.Body.String() != "png" || response.Header().Get("Content-Type") != "image/png" ||
		response.Header().Get("X-Content-Type-Options") != "nosniff" || response.Header().Get("Cache-Control") != "private, max-age=86400" {
		t.Fatalf("image = %d %v %q", response.Code, response.Header(), response.Body.String())
	}
	if len(loaded) != 1 || loaded[0] != "https://news.example/cover.jpg" {
		t.Fatalf("loaded = %v", loaded)
	}
	failing = true
	failed := authenticatedRequest(t, handler, http.MethodGet, source, "", reader)
	assertErrorCode(t, failed, http.StatusBadGateway, "article.image_failed")
	if failed.Header().Get("Cache-Control") != "" {
		t.Fatalf("a failure is cacheable: %v", failed.Header())
	}

	direct := httpapi.New(repository, syncer.NewControl(), false)
	if source := articles(direct).Items[0].Images[0].Src; source != "https://news.example/cover.jpg" {
		t.Fatalf("source without the proxy = %q", source)
	}
	assertErrorCode(t, authenticatedRequest(t, direct, http.MethodGet, source, "", reader), http.StatusNotFound, "article.image_not_found")
}
