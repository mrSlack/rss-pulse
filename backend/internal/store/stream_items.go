package store

import (
	"context"
	"strings"
	"time"
)

// StreamQuery selects articles for the Google Reader compatible API. Apps synchronize by
// the time an article arrived, so the order and the time limits use ingestion (article
// IDs and created_at), not publication: an article published last week that arrives now
// is new to the app.
type StreamQuery struct {
	FeedID, FolderID *int64
	Read, Saved      *bool
	Since, Until     *time.Time
	OldestFirst      bool
	// After continues after this article ID in the chosen order; 0 starts at the beginning.
	After int64
	Limit int
}

// StreamRef identifies an article of a stream.
type StreamRef struct {
	ID        int64
	FeedID    int64
	CreatedAt time.Time
}

// StreamItem is an article with what an app needs to show it.
type StreamItem struct {
	Article
	SiteURL    string
	FolderName *string
	CreatedAt  time.Time
}

// ListStreamRefs returns up to query.Limit articles and whether more follow. Articles
// hidden by the user's rules are left out like in every other list.
func (s *Store) ListStreamRefs(ctx context.Context, userID int64, query StreamQuery) ([]StreamRef, bool, error) {
	filter := ArticleFilter{Filter: "all", FeedID: query.FeedID, FolderID: query.FolderID}
	if query.Saved != nil && *query.Saved {
		filter.Filter = "saved"
	}
	q := newArticleQuery(userID, filter)
	if query.Saved != nil && !*query.Saved {
		q.conditions = append(q.conditions, "NOT COALESCE(state.is_saved, FALSE)")
	}
	if query.Read != nil {
		q.conditions = append(q.conditions, "COALESCE(state.is_read, FALSE) = "+q.add(*query.Read))
	}
	if query.Since != nil {
		q.conditions = append(q.conditions, "a.created_at >= "+q.add(*query.Since))
	}
	if query.Until != nil {
		q.conditions = append(q.conditions, "a.created_at <= "+q.add(*query.Until))
	}
	direction, comparison := "DESC", "<"
	if query.OldestFirst {
		direction, comparison = "ASC", ">"
	}
	if query.After > 0 {
		q.conditions = append(q.conditions, "a.id "+comparison+" "+q.add(query.After))
	}
	rows, err := s.pool.Query(ctx, `SELECT a.id, uf.id, a.created_at
		FROM articles a JOIN user_feeds uf ON uf.feed_source_id = a.feed_source_id
		LEFT JOIN user_article_states state ON state.user_id = uf.user_id AND state.article_id = a.id
		WHERE `+strings.Join(q.conditions, " AND ")+`
		ORDER BY a.id `+direction+` LIMIT `+q.add(query.Limit+1), q.args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	refs := make([]StreamRef, 0)
	for rows.Next() {
		var ref StreamRef
		if err := rows.Scan(&ref.ID, &ref.FeedID, &ref.CreatedAt); err != nil {
			return nil, false, err
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(refs) > query.Limit {
		return refs[:query.Limit], true, nil
	}
	return refs, false, nil
}

// StreamItems returns the articles with these IDs that belong to the user's
// subscriptions, newest first or, with oldestFirst, oldest first.
func (s *Store) StreamItems(ctx context.Context, userID int64, ids []int64, oldestFirst bool) ([]StreamItem, error) {
	direction := "DESC"
	if oldestFirst {
		direction = "ASC"
	}
	rows, err := s.pool.Query(ctx, `SELECT a.id, uf.id, COALESCE(uf.title_override, fs.title), fs.url, fs.site_url, d.name,
		a.title, a.url, a.summary, a.published_at, a.created_at,
		COALESCE(state.is_read, FALSE), COALESCE(state.is_saved, FALSE),
		CASE WHEN a.enclosure_url <> '' THEN jsonb_build_object('url', a.enclosure_url, 'type', a.enclosure_type) END
		FROM articles a JOIN user_feeds uf ON uf.feed_source_id = a.feed_source_id AND uf.user_id = $1
		JOIN feed_sources fs ON fs.id = a.feed_source_id
		LEFT JOIN folders d ON d.id = uf.folder_id
		LEFT JOIN user_article_states state ON state.user_id = $1 AND state.article_id = a.id
		WHERE a.id = ANY($2::bigint[]) AND (NOT COALESCE(state.is_hidden, FALSE) OR state.is_saved)
		ORDER BY a.id `+direction, userID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]StreamItem, 0, len(ids))
	for rows.Next() {
		var item StreamItem
		if err := rows.Scan(&item.ID, &item.FeedID, &item.FeedTitle, &item.FeedURL, &item.SiteURL, &item.FolderName,
			&item.Title, &item.URL, &item.Summary, &item.PublishedAt, &item.CreatedAt, &item.IsRead, &item.IsSaved, &item.Enclosure); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// SetArticleStatesForUser changes the read and saved state of several articles; nil keeps
// a value. Articles outside the user's subscriptions are ignored.
func (s *Store) SetArticleStatesForUser(ctx context.Context, userID int64, ids []int64, isRead, isSaved *bool) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO user_article_states (user_id, article_id, is_read, is_saved)
		SELECT uf.user_id, a.id, COALESCE($3::boolean, FALSE), COALESCE($4::boolean, FALSE)
		FROM articles a JOIN user_feeds uf ON uf.feed_source_id = a.feed_source_id AND uf.user_id = $1
		WHERE a.id = ANY($2::bigint[]) `+articleStateConflictSQL, userID, ids, isRead, isSaved)
	return err
}

// NewestArticleTimes returns when the most recently published article of each of the
// user's subscriptions arrived.
func (s *Store) NewestArticleTimes(ctx context.Context, userID int64) (map[int64]time.Time, error) {
	rows, err := s.pool.Query(ctx, `SELECT uf.id, newest.created_at FROM user_feeds uf
		CROSS JOIN LATERAL (SELECT a.created_at FROM articles a WHERE a.feed_source_id = uf.feed_source_id
			ORDER BY a.published_at DESC, a.id DESC LIMIT 1) newest
		WHERE uf.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[int64]time.Time{}
	for rows.Next() {
		var feedID int64
		var created time.Time
		if err := rows.Scan(&feedID, &created); err != nil {
			return nil, err
		}
		result[feedID] = created
	}
	return result, rows.Err()
}
