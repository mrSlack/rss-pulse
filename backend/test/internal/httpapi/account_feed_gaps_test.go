package httpapi_test

import (
	"context"
	"net/http"
	"testing"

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
