package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/pulse-reader/app/internal/feeds"
	"github.com/pulse-reader/app/internal/httpapi"
	"github.com/pulse-reader/app/internal/store"
	"github.com/pulse-reader/app/internal/syncer"
)

func TestUnsubscribeRemovesOnlyTheUsersOwnState(t *testing.T) {
	pool, adminID, readerID := isolatedAPIDatabase(t)
	ctx := context.Background()
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	var sourceID, articleID, readerFeed, adminFeed int64
	if err := pool.QueryRow(ctx, `INSERT INTO feed_sources (title,url,normalized_url) VALUES ('Shared','https://example.com/unsubscribe','https://example.com/unsubscribe') RETURNING id`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO articles (feed_source_id,guid,title,url,summary,published_at) VALUES ($1,'g','T','https://example.com/1','S',NOW()) RETURNING id`, sourceID).Scan(&articleID); err != nil {
		t.Fatal(err)
	}
	for user, target := range map[int64]*int64{readerID: &readerFeed, adminID: &adminFeed} {
		if err := pool.QueryRow(ctx, `INSERT INTO user_feeds (user_id,feed_source_id) VALUES ($1,$2) RETURNING id`, user, sourceID).Scan(target); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO user_article_states (user_id,article_id,is_saved) VALUES ($1,$2,TRUE)`, user, articleID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO article_likes (user_id,article_id) VALUES ($1,$2)`, user, articleID); err != nil {
			t.Fatal(err)
		}
	}
	session := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodDelete, "/api/feeds/"+intString(adminFeed), "", session), http.StatusNotFound, "feed.not_found")
	if response := authenticatedRequest(t, handler, http.MethodDelete, "/api/feeds/"+intString(readerFeed), "", session); response.Code != http.StatusNoContent {
		t.Fatalf("unsubscribe = %d %s", response.Code, response.Body.String())
	}
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodDelete, "/api/feeds/"+intString(readerFeed), "", session), http.StatusNotFound, "feed.not_found")
	var readerRows, adminRows, likes int
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT COUNT(*) FROM user_article_states WHERE user_id=$1 AND article_id=$3) + (SELECT COUNT(*) FROM article_likes WHERE user_id=$1 AND article_id=$3) + (SELECT COUNT(*) FROM user_feeds WHERE user_id=$1 AND feed_source_id=$4),
		(SELECT COUNT(*) FROM user_article_states WHERE user_id=$2 AND article_id=$3) + (SELECT COUNT(*) FROM article_likes WHERE user_id=$2 AND article_id=$3) + (SELECT COUNT(*) FROM user_feeds WHERE user_id=$2 AND feed_source_id=$4),
		(SELECT like_count FROM articles WHERE id=$3)`, readerID, adminID, articleID, sourceID).Scan(&readerRows, &adminRows, &likes); err != nil {
		t.Fatal(err)
	}
	if readerRows != 0 || adminRows != 3 || likes != 1 {
		t.Errorf("reader rows = %d, admin rows = %d, likes = %d; want 0, 3, 1", readerRows, adminRows, likes)
	}
}

func TestAdministratorResetsAnotherUsersPassword(t *testing.T) {
	pool, adminID, readerID := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	admin := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	reader := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	path := "/api/admin/users/" + intString(readerID) + "/password"
	const body = `{"password":"a-brand-new-password"}`
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, path, body, reader), http.StatusForbidden, "auth.administrator_required")
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, path, `{"password":"short"}`, admin), http.StatusBadRequest, "admin.password_too_short")
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, "/api/admin/users/"+intString(adminID)+"/password", body, admin), http.StatusConflict, "admin.cannot_reset_own_password")
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, "/api/admin/users/999999/password", body, admin), http.StatusNotFound, "user.not_found")
	if response := authenticatedRequest(t, handler, http.MethodPost, path, body, admin); response.Code != http.StatusNoContent {
		t.Fatalf("reset = %d %s", response.Code, response.Body.String())
	}
	if response := authenticatedRequest(t, handler, http.MethodGet, "/api/auth/me", "", reader); response.Code != http.StatusUnauthorized {
		t.Errorf("old session = %d, want 401", response.Code)
	}
	loginForTest(t, handler, "reader@example.com", "a-brand-new-password", false)
}

func TestAdministratorPreviewsRequestAndApprovesFoundFeed(t *testing.T) {
	pool, _, readerID := isolatedAPIDatabase(t)
	var asked []string
	previewer := func(_ context.Context, address string) (feeds.Preview, error) {
		asked = append(asked, address)
		if len(asked) > 1 {
			return feeds.Preview{}, errors.New("the source returned HTTP 404")
		}
		return feeds.Preview{URL: address, Title: "Blog", Articles: []string{}, Candidates: []feeds.FeedCandidate{{URL: "https://blog.example/feed.xml", Title: "Posts"}}}, nil
	}
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false, httpapi.WithFeedPreviewer(previewer))
	admin := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	reader := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	if response := authenticatedRequest(t, handler, http.MethodPost, "/api/feeds", `{"url":"https://blog.example/","folderId":null}`, reader); response.Code != http.StatusAccepted {
		t.Fatalf("request = %d %s", response.Code, response.Body.String())
	}
	if len(asked) != 0 {
		t.Fatal("the server loaded an address nobody approved")
	}
	path := "/api/admin/feed-requests/" + intString(pendingRequests(t, handler, admin)[0].ID)
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, path+"/preview", "", reader), http.StatusForbidden, "auth.administrator_required")
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, "/api/admin/feed-requests/999999/preview", "", admin), http.StatusNotFound, "feed.request_not_found")
	var preview struct {
		feeds.Preview
		Problem string `json:"problem"`
	}
	for _, problem := range []string{"", "the source returned HTTP 404"} {
		response := authenticatedRequest(t, handler, http.MethodPost, path+"/preview", "", admin)
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &preview) != nil || preview.Problem != problem || preview.URL != "https://blog.example/" {
			t.Fatalf("preview = %d %s, want problem %q", response.Code, response.Body.String(), problem)
		}
	}
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPost, path+"/approve", `{"url":"file:///etc/passwd"}`, admin), http.StatusBadRequest, "feed.url_invalid")
	if response := authenticatedRequest(t, handler, http.MethodPost, path+"/approve", `{"url":"https://blog.example/feed.xml"}`, admin); response.Code != http.StatusNoContent {
		t.Fatalf("approve = %d %s", response.Code, response.Body.String())
	}
	if subscriptionsTo(t, pool, readerID, "https://blog.example/feed.xml") != 1 || subscriptionsTo(t, pool, readerID, "https://blog.example/") != 0 {
		t.Error("the requester is not subscribed to the chosen feed only")
	}
}

func TestBlockedArticleLogIsPaged(t *testing.T) {
	pool, _, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	if _, err := pool.Exec(context.Background(), `WITH source AS (INSERT INTO feed_sources (title,url,normalized_url) VALUES ('B','https://blocked.example/','https://blocked.example/') RETURNING id)
		INSERT INTO blocked_feed_articles (feed_source_id,article_guid,article_title,article_url,feed_title,feed_url,matched_term,status,last_blocked_at)
		SELECT source.id, n::text, 'Article '||n, '', 'B', 'https://blocked.example/', 'term', CASE WHEN n%2=0 THEN 'pending' ELSE 'rejected' END, NOW() - (n/3)*INTERVAL '1 hour' FROM source, generate_series(1,11) n`); err != nil {
		t.Fatal(err)
	}
	admin := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	type page struct {
		Articles   []store.BlockedFeedArticle `json:"articles"`
		NextCursor *string                    `json:"nextCursor"`
	}
	load := func(query string) page {
		t.Helper()
		var result page
		response := authenticatedRequest(t, handler, http.MethodGet, "/api/admin/blocked-articles?"+query, "", admin)
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil {
			t.Fatalf("list %s = %d %s", query, response.Code, response.Body.String())
		}
		return result
	}
	ids := func(items []store.BlockedFeedArticle) (result []int64) {
		for _, item := range items {
			result = append(result, item.ID)
		}
		return result
	}
	want := ids(load("limit=100").Articles)
	var got []int64
	query := "limit=2"
	for range 10 {
		current := load(query)
		got = append(got, ids(current.Articles)...)
		if current.NextCursor == nil {
			break
		}
		query = "limit=2&after=" + *current.NextCursor
	}
	if len(want) != 11 || !slices.Equal(got, want) {
		t.Errorf("paged ids = %v, want %v", got, want)
	}
	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodGet, "/api/admin/blocked-articles?after=x", "", admin), http.StatusBadRequest, "admin.blocked_articles_cursor_invalid")
}
