package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/pulse-reader/app/internal/store"
)

// insertArticleAt stores an article published and created at at with the given like count.
func (f retentionFixture) insertArticleAt(t *testing.T, sourceID int64, guid string, at time.Time, likes int) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	if err := f.pool.QueryRow(ctx, `INSERT INTO articles (feed_source_id,guid,title,published_at,created_at)
		VALUES ($1,$2,$2,$3,$3) RETURNING id`, sourceID, guid, at).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if likes > 0 {
		if _, err := f.pool.Exec(ctx, `UPDATE articles SET like_count=$2 WHERE id=$1`, id, likes); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (f retentionFixture) insertArticleWithCreated(t *testing.T, guid string, published, created time.Time, likes int) int64 {
	t.Helper()
	var id int64
	if err := f.pool.QueryRow(context.Background(), `INSERT INTO articles (feed_source_id,guid,title,published_at,created_at,like_count)
		VALUES ($1,$2,$2,$3,$4,$5) RETURNING id`, f.sourceID, guid, published, created, likes).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func articleIDs(articles []store.Article) []int64 {
	ids := make([]int64, 0, len(articles))
	for _, article := range articles {
		ids = append(ids, article.ID)
	}
	return ids
}

// seedLatest creates articles A-G of the Latest tests.
func seedLatest(t *testing.T, f retentionFixture) (a, b, c, d, e, ff, g int64) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	a = f.insertArticleAt(t, f.sourceID, "A", now.Add(-24*time.Hour), 100)
	b = f.insertArticleAt(t, f.sourceID, "B", now.Add(-2*time.Hour), 10)
	c = f.insertArticleAt(t, f.sourceID, "C", now, 0)
	d = f.insertArticleAt(t, f.sourceID, "D", now.Add(-5*24*time.Hour), 30)
	e = f.insertArticleAt(t, f.sourceID, "E", now.Add(-8*24*time.Hour), 1000)
	ff = f.insertArticleAt(t, f.sourceID, "F", now.Add(-24*time.Hour), 100)
	if _, err := f.pool.Exec(ctx, `INSERT INTO user_article_states (user_id,article_id,is_read) VALUES ($1,$2,TRUE)`, f.adminID, ff); err != nil {
		t.Fatal(err)
	}
	var other int64
	if err := f.pool.QueryRow(ctx, `INSERT INTO feed_sources (normalized_url,title,url) VALUES ('https://other.example/rss','Other','https://other.example/rss') RETURNING id`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	g = f.insertArticleAt(t, other, "G", now, 50)
	return
}

func TestLatestOrderFollowsFormula(t *testing.T) {
	f := newRetentionFixture(t)
	a, b, c, d, _, _, _ := seedLatest(t, f)
	now := time.Now().UTC()
	// Outside the window by either timestamp alone.
	f.insertArticleWithCreated(t, "old-published", now.Add(-8*24*time.Hour), now, 1000)
	f.insertArticleWithCreated(t, "old-created", now, now.Add(-8*24*time.Hour), 1000)
	articles, err := f.store.ListArticlesForUser(context.Background(), f.adminID, "latest", nil, nil, "", nil, 20, 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := articleIDs(articles), []int64{a, b, d, c}; !reflect.DeepEqual(got, want) {
		t.Fatalf("latest ids = %v, want %v", got, want)
	}
}

func TestLatestPagingByRankCursor(t *testing.T) {
	ctx := context.Background()
	f := newRetentionFixture(t)
	base := time.Now().UTC().Truncate(time.Second)
	// Rank runs against id order (later articles have fewer likes), and a lone
	// top-ranked article comes first, so with limit 2 every page boundary after
	// the first falls inside an equal-key pair and the (rank_key, id) tie-break
	// is exercised by the cursor. Pages: [top, a2], [a1, b2], [b1, c2], [c1, d].
	f.insertArticleAt(t, f.sourceID, "top", base, 9)
	for i := 0; i < 7; i++ {
		// Pairs share time and likes, so their keys are equal.
		f.insertArticleAt(t, f.sourceID, string(rune('a'+i)), base.Add(-time.Duration(i/2)*time.Hour), 6-i/2)
	}
	all, err := f.store.ListArticlesForUser(ctx, f.adminID, "latest", nil, nil, "", nil, 50, 0, nil, nil)
	if err != nil || len(all) != 8 {
		t.Fatalf("single page = %d articles, %v, want 8", len(all), err)
	}
	var paged []int64
	var cursor *store.RankCursor
	for page := 0; page < 10; page++ {
		got, err := f.store.ListArticlesForUser(ctx, f.adminID, "latest", nil, nil, "", nil, 2, 0, nil, cursor)
		if err != nil {
			t.Fatal(err)
		}
		more := len(got) > 2
		if more {
			got = got[:2]
		}
		paged = append(paged, articleIDs(got)...)
		if !more {
			break
		}
		last := got[len(got)-1]
		cursor = &store.RankCursor{Key: last.RankKey, ID: last.ID}
	}
	if want := articleIDs(all); !reflect.DeepEqual(paged, want) {
		t.Fatalf("paged ids = %v, want %v", paged, want)
	}
}

func TestMarkReadLatestFilter(t *testing.T) {
	ctx := context.Background()
	f := newRetentionFixture(t)
	a, b, c, d, e, _, _ := seedLatest(t, f)
	maxID, err := f.store.LatestArticleID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := f.store.MarkArticlesReadForUser(ctx, f.adminID, store.ArticleFilter{Filter: "latest"}, store.MarkReadBound{ArticleID: &maxID})
	if err != nil {
		t.Fatal(err)
	}
	if changed != 4 {
		t.Fatalf("changed = %d, want 4", changed)
	}
	for _, id := range []int64{a, b, c, d} {
		if f.count(t, `SELECT COUNT(*) FROM user_article_states WHERE user_id=$1 AND article_id=$2 AND is_read`, f.adminID, id) != 1 {
			t.Fatalf("article %d not read", id)
		}
	}
	if f.count(t, `SELECT COUNT(*) FROM user_article_states WHERE user_id=$1 AND article_id=$2`, f.adminID, e) != 0 {
		t.Fatalf("article E must stay unread")
	}
}
