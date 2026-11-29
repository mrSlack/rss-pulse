package store_test

import (
	"context"
	"math"
	"testing"
)

func (f retentionFixture) rankKey(t *testing.T, articleID int64) float64 {
	t.Helper()
	var key float64
	if err := f.pool.QueryRow(context.Background(), `SELECT rank_key FROM articles WHERE id=$1`, articleID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	return key
}

func (f retentionFixture) queryFloat(t *testing.T, query string, args ...any) float64 {
	t.Helper()
	var value float64
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func assertClose(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func TestRankKeyOnInsert(t *testing.T) {
	f := newRetentionFixture(t)
	id := f.insertArticle(t, "rank-insert", 1, 1)
	want := f.queryFloat(t, `SELECT ln(4.0/3.0) * extract(epoch FROM published_at)/86400 FROM articles WHERE id=$1`, id)
	assertClose(t, "rank_key", f.rankKey(t, id), want)
}

func TestRankKeyClampsFutureDate(t *testing.T) {
	ctx := context.Background()
	f := newRetentionFixture(t)
	var id int64
	if err := f.pool.QueryRow(ctx, `INSERT INTO articles (feed_source_id,guid,title,published_at,created_at)
		VALUES ($1,'future','future',NOW()+INTERVAL '3 days',NOW()) RETURNING id`, f.sourceID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	want := f.queryFloat(t, `SELECT ln(4.0/3.0) * extract(epoch FROM created_at)/86400 FROM articles WHERE id=$1`, id)
	assertClose(t, "rank_key", f.rankKey(t, id), want)
}

func TestRankKeyFollowsPublishedAtUpdate(t *testing.T) {
	ctx := context.Background()
	f := newRetentionFixture(t)
	id := f.insertArticle(t, "rank-update", 1, 1)
	before := f.rankKey(t, id)
	if _, err := f.pool.Exec(ctx, `UPDATE articles SET published_at = published_at - INTERVAL '2 days' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	assertClose(t, "rank_key decrease", before-f.rankKey(t, id), 2*math.Log(4.0/3.0))
}

func TestLikeCountTriggers(t *testing.T) {
	ctx := context.Background()
	f := newRetentionFixture(t)
	id := f.insertArticle(t, "likes", 1, 1)
	before := f.rankKey(t, id)
	if _, err := f.pool.Exec(ctx, `INSERT INTO article_likes (user_id,article_id) VALUES ($1,$3),($2,$3)`, f.adminID, f.readerID, id); err != nil {
		t.Fatal(err)
	}
	if got := f.count(t, `SELECT like_count FROM articles WHERE id=$1`, id); got != 2 {
		t.Fatalf("like_count = %d, want 2", got)
	}
	assertClose(t, "rank_key increase", f.rankKey(t, id)-before, math.Log(3))
	if _, err := f.pool.Exec(ctx, `DELETE FROM article_likes WHERE user_id=$1 AND article_id=$2`, f.adminID, id); err != nil {
		t.Fatal(err)
	}
	if got := f.count(t, `SELECT like_count FROM articles WHERE id=$1`, id); got != 1 {
		t.Fatalf("like_count after delete = %d, want 1", got)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, f.readerID); err != nil {
		t.Fatal(err)
	}
	if got := f.count(t, `SELECT like_count FROM articles WHERE id=$1`, id); got != 0 {
		t.Fatalf("like_count after user deletion = %d, want 0", got)
	}
}
