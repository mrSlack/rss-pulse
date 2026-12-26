package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	DigestOff    = "off"
	DigestDaily  = "daily"
	DigestWeekly = "weekly"

	// digestSettle leaves the newest articles to the next digest: a refresh that is still
	// being committed could otherwise add articles to a period already reported.
	digestSettle     = 5 * time.Minute
	digestRetryDelay = 30 * time.Minute
	digestMaxRetries = 3
)

// DigestSettings are a user's choices for the e-mail digest.
type DigestSettings struct {
	Frequency string `json:"frequency"`
	Hour      int    `json:"hour"`
	TimeZone  string `json:"timeZone"`
	Language  string `json:"language"`
}

// DueDigest is a digest claimed for sending. It reports articles that arrived after
// Since and up to Until.
type DueDigest struct {
	DigestSettings
	UserID       int64
	Email        string
	Since, Until time.Time
}

type DigestArticle struct {
	Title, FeedTitle, URL string
}

// GetDigestSettings returns DigestOff for a user who receives no digest.
func (s *Store) GetDigestSettings(ctx context.Context, userID int64) (DigestSettings, error) {
	settings := DigestSettings{Frequency: DigestOff, Hour: 7, TimeZone: "UTC", Language: "en"}
	err := s.pool.QueryRow(ctx, `SELECT frequency,hour,time_zone,language FROM digest_settings WHERE user_id=$1`, userID).
		Scan(&settings.Frequency, &settings.Hour, &settings.TimeZone, &settings.Language)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return settings, err
}

// SaveDigestSettings turns the digest on, changes it, or (DigestOff) turns it off. The
// first digest covers articles that arrive from now on.
func (s *Store) SaveDigestSettings(ctx context.Context, userID int64, settings DigestSettings, now, next time.Time) error {
	if settings.Frequency == DigestOff {
		_, err := s.pool.Exec(ctx, `DELETE FROM digest_settings WHERE user_id=$1`, userID)
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO digest_settings (user_id,frequency,hour,time_zone,language,next_at,covered_until)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (user_id) DO UPDATE SET frequency=EXCLUDED.frequency, hour=EXCLUDED.hour, time_zone=EXCLUDED.time_zone,
			language=EXCLUDED.language, next_at=EXCLUDED.next_at, failures=0`,
		userID, settings.Frequency, settings.Hour, settings.TimeZone, settings.Language, next, now)
	return err
}

// ClaimDueDigest takes one digest that is due and moves its next time, as computed by
// next, so that neither another API instance nor a restart sends it again.
func (s *Store) ClaimDueDigest(ctx context.Context, now time.Time, next func(DigestSettings) time.Time) (DueDigest, bool, error) {
	for {
		digest := DueDigest{Until: now.Add(-digestSettle)}
		var dueAt time.Time
		err := s.pool.QueryRow(ctx, `SELECT d.user_id,u.email,d.frequency,d.hour,d.time_zone,d.language,d.covered_until,d.next_at
			FROM digest_settings d JOIN users u ON u.id=d.user_id
			WHERE d.next_at <= $1 AND u.disabled_at IS NULL ORDER BY d.next_at,d.user_id LIMIT 1`, now).
			Scan(&digest.UserID, &digest.Email, &digest.Frequency, &digest.Hour, &digest.TimeZone, &digest.Language, &digest.Since, &dueAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return DueDigest{}, false, nil
		}
		if err != nil {
			return DueDigest{}, false, err
		}
		claimed, err := s.pool.Exec(ctx, `UPDATE digest_settings SET next_at=$3 WHERE user_id=$1 AND next_at=$2`, digest.UserID, dueAt, next(digest.DigestSettings))
		if err != nil {
			return DueDigest{}, false, err
		}
		if claimed.RowsAffected() == 1 {
			return digest, true, nil
		}
	}
}

// DigestArticles returns the newest unread articles of the digest's period and how many
// there are in total. Articles hidden by the user's rules are left out.
func (s *Store) DigestArticles(ctx context.Context, digest DueDigest, limit int) ([]DigestArticle, int, error) {
	q := newArticleQuery(digest.UserID, ArticleFilter{Filter: "unread"})
	q.conditions = append(q.conditions, "a.created_at > "+q.add(digest.Since), "a.created_at <= "+q.add(digest.Until))
	rows, err := s.pool.Query(ctx, `SELECT a.title, COALESCE(uf.title_override, fs.title), a.url, COUNT(*) OVER()
		FROM articles a JOIN user_feeds uf ON uf.feed_source_id = a.feed_source_id
		JOIN feed_sources fs ON fs.id = a.feed_source_id
		LEFT JOIN user_article_states state ON state.user_id = uf.user_id AND state.article_id = a.id
		WHERE `+strings.Join(q.conditions, " AND ")+`
		ORDER BY a.published_at DESC, a.id DESC LIMIT `+q.add(limit), q.args...)
	if err != nil {
		return nil, 0, err
	}
	total := 0
	articles, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DigestArticle, error) {
		var article DigestArticle
		err := row.Scan(&article.Title, &article.FeedTitle, &article.URL, &total)
		return article, err
	})
	return articles, total, err
}

// CompleteDigest records that the digest's period has been reported.
func (s *Store) CompleteDigest(ctx context.Context, digest DueDigest) error {
	_, err := s.pool.Exec(ctx, `UPDATE digest_settings SET covered_until=GREATEST(covered_until,$2), failures=0 WHERE user_id=$1`, digest.UserID, digest.Until)
	return err
}

// RetryDigest schedules a digest that could not be sent again, up to three times. After
// that its articles are part of the next regular digest.
func (s *Store) RetryDigest(ctx context.Context, digest DueDigest, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE digest_settings SET
		next_at = CASE WHEN failures < $3 THEN LEAST(next_at,$2) ELSE next_at END,
		failures = CASE WHEN failures < $3 THEN failures+1 ELSE 0 END WHERE user_id=$1`, digest.UserID, now.Add(digestRetryDelay), digestMaxRetries)
	return err
}
