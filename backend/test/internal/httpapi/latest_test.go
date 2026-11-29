package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/pulse-reader/app/internal/httpapi"
	"github.com/pulse-reader/app/internal/store"
	"github.com/pulse-reader/app/internal/syncer"
)

func TestLatestListsUnreadRankedAndPages(t *testing.T) {
	pool, adminID, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	cookie := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	ids := seedPagingArticles(t, pool, adminID, "latest", time.Now().UTC().Add(-2*time.Hour), 3)
	// A like outweighs a few minutes of age, so the oldest seeded article leads.
	liked := ids[2]
	if response := authenticatedRequest(t, handler, http.MethodPatch, "/api/articles/"+intString(liked), `{"isLiked":true}`, cookie); response.Code != http.StatusOK {
		t.Fatalf("like = %d %s", response.Code, response.Body.String())
	}
	read := ids[0]
	if response := authenticatedRequest(t, handler, http.MethodPatch, "/api/articles/"+intString(read), `{"isRead":true}`, cookie); response.Code != http.StatusOK {
		t.Fatalf("mark read = %d %s", response.Code, response.Body.String())
	}

	params := url.Values{"filter": {"latest"}, "limit": {"1"}}
	var order []int64
	for pageNumber := 0; ; pageNumber++ {
		if pageNumber > 10 {
			t.Fatal("paging did not terminate")
		}
		page := getArticlePage(t, handler, cookie, params)
		if len(page.Items) != 1 {
			t.Fatalf("page %d has %d items, want 1", pageNumber, len(page.Items))
		}
		order = append(order, page.Items[0].ID)
		if !page.HasMore {
			break
		}
		params.Set("before", *page.NextCursor)
	}
	if order[0] != liked {
		t.Fatalf("latest order = %v, want the liked article %d first", order, liked)
	}
	seen := map[int64]bool{}
	for _, id := range order {
		if seen[id] {
			t.Fatalf("article %d listed twice in %v", id, order)
		}
		seen[id] = true
		if id == read {
			t.Fatalf("read article %d listed in %v", id, order)
		}
	}
	if !seen[ids[1]] {
		t.Fatalf("unread article %d missing from %v", ids[1], order)
	}
}

func TestPatchIsLikedIdempotent(t *testing.T) {
	pool, adminID, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	cookie := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	ids := seedPagingArticles(t, pool, adminID, "like", time.Now().UTC().Add(-time.Hour), 1)
	for range 2 {
		response := authenticatedRequest(t, handler, http.MethodPatch, "/api/articles/"+intString(ids[0]), `{"isLiked":true}`, cookie)
		if response.Code != http.StatusOK {
			t.Fatalf("like = %d %s", response.Code, response.Body.String())
		}
		var article struct {
			LikeCount int  `json:"likeCount"`
			IsLiked   bool `json:"isLiked"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &article); err != nil {
			t.Fatal(err)
		}
		if article.LikeCount != 1 || !article.IsLiked {
			t.Fatalf("article = %+v, want likeCount 1 and isLiked true", article)
		}
	}
}

func TestLatestRejectsDateCursor(t *testing.T) {
	pool, _, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	cookie := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	date := store.EncodeArticleCursor(store.ArticleCursor{PublishedAt: time.Now(), ID: 1})
	rank := store.EncodeRankCursor(store.RankCursor{Key: 1, ID: 1})
	for _, query := range []string{"filter=latest&before=" + url.QueryEscape(date), "filter=all&before=" + url.QueryEscape(rank)} {
		response := authenticatedRequest(t, handler, http.MethodGet, "/api/articles?"+query, "", cookie)
		if response.Code != http.StatusBadRequest || !containsErrorCode(response.Body.String(), "article.cursor_invalid") {
			t.Fatalf("GET ?%s = %d %s, want 400 article.cursor_invalid", query, response.Code, response.Body.String())
		}
	}
}

func containsErrorCode(body, code string) bool {
	var parsed struct {
		Code string `json:"code"`
	}
	return json.Unmarshal([]byte(body), &parsed) == nil && parsed.Code == code
}

func TestMarkReadLatestMarksOnlyTheWindow(t *testing.T) {
	pool, adminID, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	cookie := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	recent := seedPagingArticles(t, pool, adminID, "window", time.Now().UTC().Add(-time.Hour), 3)
	old := seedPagingArticles(t, pool, adminID, "old", time.Now().UTC().Add(-8*24*time.Hour), 1)[0]
	// Every unread article of the fixture except old lies in the 7-day window.
	want := len(unreadArticleIDs(t, pool, adminID)) - 1
	body := `{"filter":"latest","upToId":` + intString(old) + `}`
	response := authenticatedRequest(t, handler, http.MethodPost, "/api/articles/mark-read", body, cookie)
	var decoded struct {
		Marked int `json:"marked"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &decoded) != nil || decoded.Marked != want {
		t.Fatalf("mark-read latest = %d %s, want 200 marked=%d", response.Code, response.Body.String(), want)
	}
	unread := unreadArticleIDs(t, pool, adminID)
	for _, id := range recent {
		if unread[id] {
			t.Fatalf("article %d in the window stayed unread", id)
		}
	}
	if len(unread) != 1 || !unread[old] {
		t.Fatalf("unread after mark-read = %v, want only the article %d outside the window", unread, old)
	}
}
