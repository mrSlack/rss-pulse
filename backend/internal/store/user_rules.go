package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pulse-reader/app/internal/feeds"
)

// Rule is a personal rule: new articles containing Term get Action. FeedID limits it to
// one subscription; nil means all of the user's subscriptions.
type Rule struct {
	ID     int64  `json:"id"`
	Term   string `json:"term"`
	Action string `json:"action"`
	FeedID *int64 `json:"feedId"`
}

const (
	RuleHide = "hide"
	RuleRead = "read"
	RuleSave = "save"

	// MaxRulesPerUser bounds the work added to every refresh.
	MaxRulesPerUser = 50
)

var ErrRuleLimitReached = errors.New("the user has reached the rule limit")

func (s *Store) ListRules(ctx context.Context, userID int64) ([]Rule, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,term,action,feed_id FROM user_rules WHERE user_id=$1 ORDER BY term,id`, userID)
	if err != nil {
		return nil, err
	}
	rules, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rule, error) {
		var rule Rule
		err := row.Scan(&rule.ID, &rule.Term, &rule.Action, &rule.FeedID)
		return rule, err
	})
	if rules == nil {
		rules = []Rule{}
	}
	return rules, err
}

// CreateRule stores a rule for articles that arrive from now on. The term is normalized
// like the administrator's stop words. ErrNotFound means the subscription is not the user's.
func (s *Store) CreateRule(ctx context.Context, userID int64, rawTerm, action string, feedID *int64) (Rule, error) {
	term, err := normalizeStopWordInput(rawTerm)
	if err != nil {
		return Rule{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Rule{}, err
	}
	defer tx.Rollback(ctx)
	// Lock the user so concurrent requests cannot both pass the count.
	if _, err := tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, userID); err != nil {
		return Rule{}, err
	}
	var count int
	var feedOwned bool
	if err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM user_rules WHERE user_id=$1),
		$2::bigint IS NULL OR EXISTS(SELECT 1 FROM user_feeds WHERE id=$2 AND user_id=$1)`, userID, feedID).Scan(&count, &feedOwned); err != nil {
		return Rule{}, err
	}
	if !feedOwned {
		return Rule{}, ErrNotFound
	}
	if count >= MaxRulesPerUser {
		return Rule{}, ErrRuleLimitReached
	}
	rule := Rule{Term: term, Action: action, FeedID: feedID}
	err = tx.QueryRow(ctx, `INSERT INTO user_rules (user_id,feed_id,term,action) VALUES ($1,$2,$3,$4) RETURNING id`, userID, feedID, term, action).Scan(&rule.ID)
	var databaseError *pgconn.PgError
	if errors.As(err, &databaseError) && databaseError.Code == "23505" {
		return Rule{}, ErrDuplicate
	}
	if err != nil {
		return Rule{}, err
	}
	return rule, tx.Commit(ctx)
}

// DeleteRule removes a rule; articles it already changed keep their state.
func (s *Store) DeleteRule(ctx context.Context, userID, ruleID int64) error {
	command, err := s.pool.Exec(ctx, `DELETE FROM user_rules WHERE id=$1 AND user_id=$2`, ruleID, userID)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

type subscriberRule struct {
	userID       int64
	term, action string
}

// applyUserRules sets the state of newly stored articles for every subscriber whose
// rules match. It runs in the transaction that stores them, so a reader never sees an
// article its rules hide.
func applyUserRules(ctx context.Context, tx pgx.Tx, sourceID int64, inserted []*ingestArticle) error {
	if len(inserted) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT r.user_id,r.term,r.action FROM user_rules r
		JOIN user_feeds uf ON uf.user_id=r.user_id AND uf.feed_source_id=$1
		WHERE r.feed_id IS NULL OR r.feed_id=uf.id`, sourceID)
	if err != nil {
		return err
	}
	rules, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (subscriberRule, error) {
		var rule subscriberRule
		err := row.Scan(&rule.userID, &rule.term, &rule.action)
		return rule, err
	})
	if err != nil || len(rules) == 0 {
		return err
	}
	type target struct {
		userID int64
		guid   string
	}
	type state struct{ read, saved, hidden bool }
	states := map[target]state{}
	for _, article := range inserted {
		match := feeds.StopWordMatcher(article.title + " " + article.summary)
		for _, rule := range rules {
			if !match(rule.term) {
				continue
			}
			key := target{rule.userID, article.guid}
			current := states[key]
			switch rule.action {
			case RuleHide:
				current.hidden, current.read = true, true
			case RuleRead:
				current.read = true
			case RuleSave:
				current.saved = true
			}
			states[key] = current
		}
	}
	if len(states) == 0 {
		return nil
	}
	var users []int64
	var guids []string
	var read, saved, hidden []bool
	for key, value := range states {
		users, guids = append(users, key.userID), append(guids, key.guid)
		read, saved, hidden = append(read, value.read), append(saved, value.saved), append(hidden, value.hidden)
	}
	_, err = tx.Exec(ctx, `INSERT INTO user_article_states (user_id,article_id,is_read,is_saved,is_hidden)
		SELECT item.user_id,a.id,item.is_read,item.is_saved,item.is_hidden
		FROM unnest($2::bigint[],$3::text[],$4::boolean[],$5::boolean[],$6::boolean[]) AS item(user_id,guid,is_read,is_saved,is_hidden)
		JOIN articles a ON a.feed_source_id=$1 AND a.guid=item.guid
		ON CONFLICT (user_id,article_id) DO NOTHING`, sourceID, users, guids, read, saved, hidden)
	return err
}
