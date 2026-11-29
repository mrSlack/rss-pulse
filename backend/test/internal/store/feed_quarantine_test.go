package store_test

import (
	"context"
	"github.com/pulse-reader/app/internal/feeds"
	"github.com/pulse-reader/app/internal/store"
	"testing"
	"time"
)

func TestQuarantinePersistsPayloadAndDecisions(t *testing.T) {
	ctx := context.Background()
	pool := isolatedPostgres(t)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	admin, err := store.EnsureInitialAdministrator(ctx, pool, "admin@example.com", "long-bootstrap-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateSharedSources(ctx, pool, admin); err != nil {
		t.Fatal(err)
	}
	var source int64
	if err := pool.QueryRow(ctx, `INSERT INTO feed_sources(normalized_url,url,title) VALUES ('https://example.com/rss','https://example.com/rss','News') RETURNING id`).Scan(&source); err != nil {
		t.Fatal(err)
	}
	s := store.New(pool)
	published := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	item := feeds.Item{GUID: "blocked", Title: "adult content", URL: "https://example.com/a", Summary: "original summary", PublishedAt: published, HasPublishedAt: true}
	refresh := func() {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE feed_sources SET lease_token='test',lease_expires_at=NOW()+INTERVAL '1 minute' WHERE id=$1`, source); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CommitSourceRefresh(ctx, store.SourceLease{ID: source, Token: "test"}, feeds.Document{Title: "News", Items: []feeds.Item{item}}); err != nil {
			t.Fatal(err)
		}
	}
	list := func() store.BlockedFeedArticle {
		t.Helper()
		rows, err := s.ListBlockedFeedArticles(ctx, 100)
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows=%v err=%v", rows, err)
		}
		return rows[0]
	}
	refresh()
	row := list()
	if row.ArticleGUID != item.GUID || row.Summary != item.Summary || row.PublishedAt == nil || !row.PublishedAt.Equal(published) || row.Status != "pending" || !row.CanModerate {
		t.Fatalf("incomplete quarantine: %+v", row)
	}
	if err := s.ModerateBlockedFeedArticle(ctx, row.ID, false, admin); err != nil {
		t.Fatal(err)
	}
	item.Summary = "updated summary"
	refresh()
	row = list()
	if row.Status != "rejected" || row.Summary != item.Summary || row.DecidedAt == nil {
		t.Fatalf("refresh lost decision/content: %+v", row)
	}
	// A failed decision must roll back article promotion as well as the status.
	if err := s.ModerateBlockedFeedArticle(ctx, row.ID, true, 999999); err == nil {
		t.Fatal("invalid moderator succeeded")
	}
	if list().Status != "rejected" {
		t.Fatal("failed transaction changed status")
	}
	var premature int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM articles WHERE feed_source_id=$1`, source).Scan(&premature); err != nil {
		t.Fatal(err)
	}
	if premature != 0 {
		t.Fatal("failed transaction promoted article")
	}
	if err := s.ModerateBlockedFeedArticle(ctx, row.ID, true, admin); err != nil {
		t.Fatal(err)
	}
	if err := s.ModerateBlockedFeedArticle(ctx, row.ID, true, admin); err != nil {
		t.Fatal(err)
	}
	refresh()
	row = list()
	if row.Status != "allowed" {
		t.Fatalf("status=%s", row.Status)
	}
	var count int
	var stored time.Time
	if err := pool.QueryRow(ctx, `SELECT COUNT(*),MIN(published_at) FROM articles WHERE feed_source_id=$1`, source).Scan(&count, &stored); err != nil {
		t.Fatal(err)
	}
	if count != 1 || !stored.Equal(published) {
		t.Fatalf("promoted count=%d time=%v", count, stored)
	}
	var reader int64
	if err := pool.QueryRow(ctx, `INSERT INTO users(email,password_hash,role) VALUES ('reader@example.com','test','Reader') RETURNING id`).Scan(&reader); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubscribeSource(ctx, reader, source, nil); err != nil {
		t.Fatal(err)
	}
	visible, err := s.ListArticlesForUser(ctx, reader, "all", nil, nil, "", nil, 100, 0, nil, nil)
	if err != nil || len(visible) != 1 {
		t.Fatalf("subscriber articles=%v err=%v", visible, err)
	}
	hidden, err := s.ListArticlesForUser(ctx, admin, "all", nil, nil, "", nil, 100, 0, nil, nil)
	if err != nil || len(hidden) != 0 {
		t.Fatalf("unsubscribed articles=%v err=%v", hidden, err)
	}
	if list().CanModerate {
		t.Fatal("allowed history still moderatable")
	}
	if err := s.ModerateBlockedFeedArticle(ctx, row.ID, false, admin); err != store.ErrQuarantineUnavailable {
		t.Fatalf("allowed reject error=%v", err)
	}
	var legacy int64
	if err := pool.QueryRow(ctx, `INSERT INTO blocked_feed_articles(feed_source_id,article_guid,article_title,feed_title,feed_url,matched_term) VALUES ($1,'legacy','Legacy','News','https://example.com/rss','adult content') RETURNING id`, source).Scan(&legacy); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListBlockedFeedArticles(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == legacy && (r.CanModerate || r.PublishedAt != nil) {
			t.Fatalf("legacy moderatable: %+v", r)
		}
	}
	if err := s.ModerateBlockedFeedArticle(ctx, legacy, true, admin); err == nil {
		t.Fatal("legacy allow succeeded")
	}
	if err := s.ModerateBlockedFeedArticle(ctx, 999999, true, admin); err != store.ErrNotFound {
		t.Fatalf("missing error=%v", err)
	}
}

func TestQuarantinePreservesPublicationTimeOnUndatedRefresh(t *testing.T) {
	ctx := context.Background()
	pool := isolatedPostgres(t)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	admin, err := store.EnsureInitialAdministrator(ctx, pool, "admin@example.com", "long-bootstrap-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateSharedSources(ctx, pool, admin); err != nil {
		t.Fatal(err)
	}
	var source int64
	if err := pool.QueryRow(ctx, `INSERT INTO feed_sources(normalized_url,url,title) VALUES ('https://example.com/rss','https://example.com/rss','News') RETURNING id`).Scan(&source); err != nil {
		t.Fatal(err)
	}
	s := store.New(pool)
	original := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	item := feeds.Item{GUID: "dated", Title: "adult content", Summary: "original summary", PublishedAt: original, HasPublishedAt: true}
	for _, hasDate := range []bool{true, false} {
		item.HasPublishedAt = hasDate
		if !hasDate {
			item.PublishedAt = time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
			item.Summary = "updated undated content"
		}
		if _, err := pool.Exec(ctx, `UPDATE feed_sources SET lease_token='test',lease_expires_at=NOW()+INTERVAL '1 minute' WHERE id=$1`, source); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CommitSourceRefresh(ctx, store.SourceLease{ID: source, Token: "test"}, feeds.Document{Title: "News", Items: []feeds.Item{item}}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.ListBlockedFeedArticles(ctx, 100)
	if err != nil || len(rows) != 1 {
		t.Fatalf("quarantine=%v err=%v", rows, err)
	}
	row := rows[0]
	if row.PublishedAt == nil || !row.PublishedAt.Equal(original) {
		t.Fatalf("quarantine publication time=%v, want %v", row.PublishedAt, original)
	}
	if row.Summary != item.Summary {
		t.Fatalf("summary=%q, want refreshed content", row.Summary)
	}
	if err := s.ModerateBlockedFeedArticle(ctx, row.ID, true, admin); err != nil {
		t.Fatal(err)
	}
	var promoted time.Time
	if err := pool.QueryRow(ctx, `SELECT published_at FROM articles WHERE feed_source_id=$1 AND guid='dated'`, source).Scan(&promoted); err != nil {
		t.Fatal(err)
	}
	if !promoted.Equal(original) {
		t.Fatalf("promoted publication time=%v, want %v", promoted, original)
	}
}

func TestHistoricalQuarantineRemainsUnavailableAfterDatedRefresh(t *testing.T) {
	ctx := context.Background()
	pool := isolatedPostgres(t)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	admin, err := store.EnsureInitialAdministrator(ctx, pool, "admin@example.com", "long-bootstrap-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateSharedSources(ctx, pool, admin); err != nil {
		t.Fatal(err)
	}
	// Recreate the schema immediately before migration 010.
	if _, err := pool.Exec(ctx, `ALTER TABLE blocked_feed_articles DROP COLUMN IF EXISTS moderation_eligible; DELETE FROM schema_migrations WHERE name='010_quarantine_eligibility.sql'`); err != nil {
		t.Fatal(err)
	}
	var source, legacy int64
	if err := pool.QueryRow(ctx, `INSERT INTO feed_sources(normalized_url,url,title,lease_token,lease_expires_at) VALUES ('https://example.com/rss','https://example.com/rss','News','test',NOW()+INTERVAL '1 minute') RETURNING id`).Scan(&source); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO blocked_feed_articles(feed_source_id,article_guid,article_title,feed_title,feed_url,matched_term,summary,published_at) VALUES ($1,'legacy','Legacy','News','https://example.com/rss','adult content','Already complete before eligibility tracking',$2) RETURNING id`, source, time.Date(2019, 2, 3, 4, 5, 6, 0, time.UTC)).Scan(&legacy); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateSharedSources(ctx, pool, admin); err != nil {
		t.Fatal(err)
	}
	s := store.New(pool)
	item := feeds.Item{GUID: "legacy", Title: "adult content", Summary: "Recovered complete content", PublishedAt: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC), HasPublishedAt: true}
	if _, err := s.CommitSourceRefresh(ctx, store.SourceLease{ID: source, Token: "test"}, feeds.Document{Title: "News", Items: []feeds.Item{item}}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListBlockedFeedArticles(ctx, 100)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if rows[0].CanModerate {
		t.Error("historical row became moderatable after dated refresh")
	}
	for _, allow := range []bool{false, true} {
		if err := s.ModerateBlockedFeedArticle(ctx, legacy, allow, admin); err != store.ErrQuarantineUnavailable {
			t.Errorf("legacy allow=%v error=%v, want ErrQuarantineUnavailable", allow, err)
		}
	}
}

func TestQuarantinePromotionSetsRankKey(t *testing.T) {
	ctx := context.Background()
	f := newRetentionFixture(t)
	published := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	if _, err := f.pool.Exec(ctx, `UPDATE feed_sources SET lease_token='test',lease_expires_at=NOW()+INTERVAL '1 minute' WHERE id=$1`, f.sourceID); err != nil {
		t.Fatal(err)
	}
	item := feeds.Item{GUID: "promoted", Title: "adult content", URL: "https://example.com/p", Summary: "summary", PublishedAt: published, HasPublishedAt: true}
	if _, err := f.store.CommitSourceRefresh(ctx, store.SourceLease{ID: f.sourceID, Token: "test"}, feeds.Document{Title: "News", Items: []feeds.Item{item}}); err != nil {
		t.Fatal(err)
	}
	rows, err := f.store.ListBlockedFeedArticles(ctx, 100)
	if err != nil || len(rows) != 1 {
		t.Fatalf("quarantine rows=%v err=%v", rows, err)
	}
	if err := f.store.ModerateBlockedFeedArticle(ctx, rows[0].ID, true, f.adminID); err != nil {
		t.Fatal(err)
	}
	var id int64
	var key *float64
	if err := f.pool.QueryRow(ctx, `SELECT id, rank_key FROM articles WHERE feed_source_id=$1 AND guid='promoted'`, f.sourceID).Scan(&id, &key); err != nil {
		t.Fatal(err)
	}
	want := f.queryFloat(t, `SELECT ln(4.0/3.0) * extract(epoch FROM LEAST(published_at, created_at))/86400 FROM articles WHERE id=$1`, id)
	if key == nil {
		t.Fatal("promoted article has no rank key")
	}
	assertClose(t, "rank_key", *key, want)
	latest, err := f.store.ListArticlesForUser(ctx, f.readerID, "latest", nil, nil, "", nil, 20, 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ids := articleIDs(latest); len(ids) != 1 || ids[0] != id {
		t.Fatalf("latest = %v, want the promoted article %d", ids, id)
	}
}
