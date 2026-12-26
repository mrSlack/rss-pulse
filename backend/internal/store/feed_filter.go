package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pulse-reader/app/internal/feeds"
)

type StopWord struct {
	ID        int64  `json:"id"`
	Term      string `json:"term"`
	CreatedAt string `json:"createdAt"`
}

type BlockedFeedArticle struct {
	ArticleGUID  string     `json:"articleGuid"`
	Summary      string     `json:"summary"`
	PublishedAt  *time.Time `json:"publishedAt"`
	Status       string     `json:"status"`
	DecidedAt    *time.Time `json:"decidedAt"`
	CanModerate  bool       `json:"canModerate"`
	ID           int64      `json:"id"`
	ArticleTitle string     `json:"articleTitle"`
	ArticleURL   string     `json:"articleUrl"`
	FeedTitle    string     `json:"feedTitle"`
	FeedURL      string     `json:"feedUrl"`
	AddedBy      string     `json:"addedBy"`
	MatchedTerm  string     `json:"matchedTerm"`
	FirstBlocked string     `json:"firstBlockedAt"`
	LastBlocked  string     `json:"lastBlockedAt"`
}

func (s *Store) ListStopWords(ctx context.Context) ([]StopWord, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,term,created_at::text FROM feed_stop_words ORDER BY term,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]StopWord, 0)
	for rows.Next() {
		var item StopWord
		if err := rows.Scan(&item.ID, &item.Term, &item.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) AddStopWord(ctx context.Context, rawTerm string) (StopWord, error) {
	term, err := normalizeStopWordInput(rawTerm)
	if err != nil {
		return StopWord{}, err
	}
	var item StopWord
	err = s.pool.QueryRow(ctx, `INSERT INTO feed_stop_words(term) VALUES ($1) RETURNING id,term,created_at::text`, term).
		Scan(&item.ID, &item.Term, &item.CreatedAt)
	if err != nil {
		var postgresError *pgconn.PgError
		if errors.As(err, &postgresError) && postgresError.Code == "23505" {
			return StopWord{}, ErrDuplicate
		}
	}
	return item, err
}

func (s *Store) DeleteStopWord(ctx context.Context, id int64) error {
	command, err := s.pool.Exec(ctx, `DELETE FROM feed_stop_words WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// BlockedArticleCursor is a position in the log order: pending records first, then by
// last_blocked_at and id, newest first.
type BlockedArticleCursor struct {
	Pending     bool
	LastBlocked time.Time
	ID          int64
}

// EncodeBlockedArticleCursor returns an opaque, URL-safe cursor.
func EncodeBlockedArticleCursor(cursor BlockedArticleCursor) string {
	group := "d"
	if cursor.Pending {
		group = "p"
	}
	return group + EncodeArticleCursor(ArticleCursor{PublishedAt: cursor.LastBlocked, ID: cursor.ID})
}

// DecodeBlockedArticleCursor parses a cursor produced by EncodeBlockedArticleCursor and
// returns ErrInvalidCursor for anything else.
func DecodeBlockedArticleCursor(encoded string) (BlockedArticleCursor, error) {
	if encoded == "" || (encoded[0] != 'p' && encoded[0] != 'd') {
		return BlockedArticleCursor{}, ErrInvalidCursor
	}
	position, err := DecodeArticleCursor(encoded[1:])
	if err != nil {
		return BlockedArticleCursor{}, err
	}
	return BlockedArticleCursor{Pending: encoded[0] == 'p', LastBlocked: position.PublishedAt, ID: position.ID}, nil
}

// ListBlockedFeedArticles returns the first records of the log.
func (s *Store) ListBlockedFeedArticles(ctx context.Context, limit int) ([]BlockedFeedArticle, error) {
	items, _, err := s.ListBlockedFeedArticlesPage(ctx, limit, nil)
	return items, err
}

// ListBlockedFeedArticlesPage returns up to limit records after the cursor (from the
// start when after is nil) and the cursor of the next page, or nil on the last one.
func (s *Store) ListBlockedFeedArticlesPage(ctx context.Context, limit int, after *BlockedArticleCursor) ([]BlockedFeedArticle, *BlockedArticleCursor, error) {
	if limit < 1 || limit > 200 {
		limit = 100
	}
	var afterPending *bool
	var afterTime *time.Time
	var afterID *int64
	if after != nil {
		afterPending, afterTime, afterID = &after.Pending, &after.LastBlocked, &after.ID
	}
	rows, err := s.pool.Query(ctx, `SELECT ba.id,ba.article_title,ba.article_url,ba.feed_title,ba.feed_url,
		COALESCE(u.email,''),ba.matched_term,ba.first_blocked_at::text,ba.last_blocked_at::text,ba.last_blocked_at,ba.article_guid,COALESCE(ba.summary,''),ba.published_at,ba.status,ba.decided_at,
		(ba.moderation_eligible AND ba.status IN ('pending','rejected') AND ba.summary IS NOT NULL AND ba.published_at IS NOT NULL AND ba.article_guid<>'')
		FROM blocked_feed_articles ba LEFT JOIN users u ON u.id=ba.added_by_user_id
		WHERE $2::boolean IS NULL OR (ba.status='pending',ba.last_blocked_at,ba.id) < ($2::boolean,$3::timestamptz,$4::bigint)
		ORDER BY (ba.status='pending') DESC,ba.last_blocked_at DESC,ba.id DESC LIMIT $1`, limit+1, afterPending, afterTime, afterID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	result := make([]BlockedFeedArticle, 0)
	var next *BlockedArticleCursor
	var last BlockedArticleCursor
	for rows.Next() {
		var item BlockedFeedArticle
		var lastBlocked time.Time
		if err := rows.Scan(&item.ID, &item.ArticleTitle, &item.ArticleURL, &item.FeedTitle, &item.FeedURL,
			&item.AddedBy, &item.MatchedTerm, &item.FirstBlocked, &item.LastBlocked, &lastBlocked,
			&item.ArticleGUID, &item.Summary, &item.PublishedAt, &item.Status, &item.DecidedAt, &item.CanModerate); err != nil {
			return nil, nil, err
		}
		if len(result) == limit {
			next = &last
			continue
		}
		result = append(result, item)
		last = BlockedArticleCursor{Pending: item.Status == "pending", LastBlocked: lastBlocked, ID: item.ID}
	}
	return result, next, rows.Err()
}

func filterAndLogBlockedItems(ctx context.Context, tx pgx.Tx, sourceID int64, currentTitle string, items []feeds.Item) ([]feeds.Item, int, error) {
	rows, err := tx.Query(ctx, `SELECT term FROM feed_stop_words ORDER BY term,id`)
	if err != nil {
		return nil, 0, err
	}
	terms := make([]string, 0)
	for rows.Next() {
		var term string
		if err := rows.Scan(&term); err != nil {
			rows.Close()
			return nil, 0, err
		}
		terms = append(terms, term)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()

	var feedTitle, feedURL string
	var addedByUserID *int64
	if err := tx.QueryRow(ctx, `SELECT title,url,added_by_user_id FROM feed_sources WHERE id=$1`, sourceID).
		Scan(&feedTitle, &feedURL, &addedByUserID); err != nil {
		return nil, 0, err
	}
	if strings.TrimSpace(currentTitle) != "" {
		feedTitle = strings.TrimSpace(currentTitle)
	}
	statuses, err := quarantineStatuses(ctx, tx, sourceID, items)
	if err != nil {
		return nil, 0, err
	}
	allowed := make([]feeds.Item, 0, len(items))
	quarantined := 0
	batch := &pgx.Batch{}
	for _, item := range items {
		status := statuses[item.GUID]
		matchedTerm := feeds.FindStopWordMatch(item.Title+" "+item.Summary, terms)
		if matchedTerm == "" && status == "" {
			allowed = append(allowed, item)
			continue
		}
		if status == "" {
			// The insert below creates a pending record; a repeated GUID later in the
			// same feed sees it, as it would in a sequential lookup.
			statuses[item.GUID] = "pending"
			quarantined++
		}
		batch.Queue(`INSERT INTO blocked_feed_articles
			(feed_source_id,article_guid,article_title,article_url,feed_title,feed_url,added_by_user_id,matched_term,summary,published_at,moderation_eligible,enclosure_url,enclosure_type)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,TRUE,$12,$13)
			ON CONFLICT (feed_source_id,article_guid) DO UPDATE SET article_title=EXCLUDED.article_title,
				article_url=EXCLUDED.article_url,feed_title=EXCLUDED.feed_title,feed_url=EXCLUDED.feed_url,
				added_by_user_id=COALESCE(blocked_feed_articles.added_by_user_id,EXCLUDED.added_by_user_id),
				matched_term=CASE WHEN EXCLUDED.matched_term<>'' THEN EXCLUDED.matched_term ELSE blocked_feed_articles.matched_term END,summary=EXCLUDED.summary,published_at=CASE WHEN $11 THEN EXCLUDED.published_at ELSE blocked_feed_articles.published_at END,
				enclosure_url=EXCLUDED.enclosure_url,enclosure_type=EXCLUDED.enclosure_type,last_blocked_at=NOW()`,
			sourceID, item.GUID, item.Title, item.URL, feedTitle, feedURL, addedByUserID, matchedTerm, item.Summary, item.PublishedAt, item.HasPublishedAt, item.Enclosure.URL, item.Enclosure.Type)
		if status == "allowed" {
			allowed = append(allowed, item)
		}
	}
	if batch.Len() > 0 {
		results := tx.SendBatch(ctx, batch)
		for range batch.Len() {
			if _, err := results.Exec(); err != nil {
				results.Close()
				return nil, 0, err
			}
		}
		if err := results.Close(); err != nil {
			return nil, 0, err
		}
	}
	return allowed, quarantined, nil
}

// quarantineStatuses returns the moderation status of every item GUID that already has
// a quarantine record for the source, in one query.
func quarantineStatuses(ctx context.Context, tx pgx.Tx, sourceID int64, items []feeds.Item) (map[string]string, error) {
	statuses := make(map[string]string)
	if len(items) == 0 {
		return statuses, nil
	}
	guids := make([]string, len(items))
	for i, item := range items {
		guids[i] = item.GUID
	}
	rows, err := tx.Query(ctx, `SELECT article_guid, status FROM blocked_feed_articles WHERE feed_source_id=$1 AND article_guid = ANY($2::text[])`, sourceID, guids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var guid, status string
		if err := rows.Scan(&guid, &status); err != nil {
			return nil, err
		}
		statuses[guid] = status
	}
	return statuses, rows.Err()
}

func normalizeStopWordInput(raw string) (string, error) {
	term, err := feeds.NormalizeStopWord(raw)
	if errors.Is(err, feeds.ErrInvalidStopWord) {
		return "", ErrInvalidStopWord
	}
	return term, err
}

// ModerateBlockedFeedArticle records a decision and promotion atomically. Source locking
// serializes decisions with refreshes, using the same lock order as refresh commits.
func (s *Store) ModerateBlockedFeedArticle(ctx context.Context, id int64, allow bool, moderatorID int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var sourceID int64
	err = tx.QueryRow(ctx, `SELECT feed_source_id FROM blocked_feed_articles WHERE id=$1`, id).Scan(&sourceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT id FROM feed_sources WHERE id=$1 FOR UPDATE`, sourceID); err != nil {
		return err
	}
	var item feeds.Item
	var summary *string
	var published *time.Time
	var status string
	var eligible bool
	err = tx.QueryRow(ctx, `SELECT article_guid,article_title,article_url,summary,published_at,status,moderation_eligible,enclosure_url,enclosure_type FROM blocked_feed_articles WHERE id=$1 FOR UPDATE`, id).Scan(&item.GUID, &item.Title, &item.URL, &summary, &published, &status, &eligible, &item.Enclosure.URL, &item.Enclosure.Type)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status == "allowed" {
		if allow {
			return tx.Commit(ctx)
		}
		return ErrQuarantineUnavailable
	}
	if !eligible || summary == nil || published == nil || item.GUID == "" {
		return ErrQuarantineUnavailable
	}
	status = "rejected"
	if allow {
		item.Summary = *summary
		item.PublishedAt = *published
		item.HasPublishedAt = true
		if _, err := upsertSourceItems(ctx, tx, sourceID, []feeds.Item{item}); err != nil {
			return err
		}
		status = "allowed"
	}
	if _, err = tx.Exec(ctx, `UPDATE blocked_feed_articles SET status=$2,decided_at=NOW(),decided_by_user_id=$3 WHERE id=$1`, id, status, moderatorID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
