package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/pulse-reader/app/internal/feeds"
	"github.com/pulse-reader/app/internal/store"
)

func (f scheduleFixture) refresh(t *testing.T, sourceID int64, items ...feeds.Item) {
	t.Helper()
	lease, claimed, err := f.store.ClaimSource(f.ctx, sourceID, nil)
	if err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	if _, err := f.store.CommitSourceRefresh(f.ctx, lease, feeds.Document{Title: "Source", Items: items}); err != nil {
		t.Fatal(err)
	}
}

func item(guid, title string) feeds.Item {
	return feeds.Item{GUID: guid, Title: title, URL: "https://example.com/" + guid, Summary: "<p>Text " + guid + "</p>", PublishedAt: time.Now(), HasPublishedAt: true}
}

func TestUserRulesApplyToNewArticlesOfTheirOwnerOnly(t *testing.T) {
	f := newScheduleFixture(t, 15, 15)
	owner, other := f.user(t, "owner@example.com", nil), f.user(t, "other@example.com", nil)
	sourceID := f.source(t, "rules", nil, nil, owner, other)
	elsewhere := f.source(t, "elsewhere", nil, nil, owner)
	var elsewhereFeed int64
	if err := f.pool.QueryRow(f.ctx, `SELECT id FROM user_feeds WHERE user_id=$1 AND feed_source_id=$2`, owner, elsewhere).Scan(&elsewhereFeed); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []struct {
		term, action string
		feedID       *int64
	}{{" Football! ", store.RuleHide, nil}, {"weather", store.RuleRead, nil}, {"golang release", store.RuleSave, nil}, {"plain", store.RuleHide, &elsewhereFeed}} {
		if _, err := f.store.CreateRule(f.ctx, owner, rule.term, rule.action, rule.feedID); err != nil {
			t.Fatal(err)
		}
	}
	f.refresh(t, sourceID, item("1", "Football tonight"), item("2", "Weather report"), item("3", "A Golang release"), item("4", "Plain news"), item("5", "Footballer interview"))

	list := func(userID int64, filter string) map[string]store.Article {
		t.Helper()
		articles, err := f.store.ListArticlesForUser(f.ctx, userID, filter, nil, nil, "", nil, 50, 0, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		result := map[string]store.Article{}
		for _, article := range articles {
			result[article.Title] = article
		}
		return result
	}
	mine := list(owner, "all")
	if _, visible := mine["Football tonight"]; visible || len(mine) != 4 {
		t.Errorf("owner sees %d articles (hidden one visible: %v), want 4 without it", len(mine), visible)
	}
	if !mine["Weather report"].IsRead || mine["Plain news"].IsRead || !mine["A Golang release"].IsSaved {
		t.Errorf("owner states = %+v", mine)
	}
	// Marking a hidden article unread shows it again, so lists and counters agree.
	var hiddenID int64
	if err := f.pool.QueryRow(f.ctx, `SELECT article_id FROM user_article_states WHERE user_id=$1 AND is_hidden`, owner).Scan(&hiddenID); err != nil {
		t.Fatal(err)
	}
	unread := false
	if _, err := f.store.UpdateArticleForUser(f.ctx, owner, hiddenID, &unread, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, visible := list(owner, "unread")["Football tonight"]; !visible {
		t.Error("a hidden article marked unread stays hidden")
	}
	if theirs := list(other, "unread"); len(theirs) != 5 {
		t.Errorf("another subscriber sees %d unread articles, want 5", len(theirs))
	}
	subscriptions, err := f.store.ListFeedsForUser(f.ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, feed := range subscriptions {
		if feed.Title == "Source" && feed.UnreadCount != len(list(owner, "unread")) {
			t.Errorf("unread counter = %d, unread list = %d", feed.UnreadCount, len(list(owner, "unread")))
		}
	}
}

func TestUserRuleOwnershipDuplicatesAndLimit(t *testing.T) {
	f := newScheduleFixture(t, 15, 15)
	owner, other := f.user(t, "owner@example.com", nil), f.user(t, "other@example.com", nil)
	f.source(t, "foreign", nil, nil, other)
	var foreign int64
	if err := f.pool.QueryRow(f.ctx, `SELECT id FROM user_feeds WHERE user_id=$1`, other).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateRule(f.ctx, owner, "word", store.RuleHide, &foreign); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("rule for a foreign subscription = %v", err)
	}
	if _, err := f.store.CreateRule(f.ctx, owner, "!!!", store.RuleHide, nil); !errors.Is(err, store.ErrInvalidStopWord) {
		t.Errorf("rule without letters = %v", err)
	}
	rule, err := f.store.CreateRule(f.ctx, owner, "word", store.RuleHide, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateRule(f.ctx, owner, "WORD", store.RuleHide, nil); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("duplicate rule = %v", err)
	}
	if err := f.store.DeleteRule(f.ctx, other, rule.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleting a foreign rule = %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO user_rules (user_id,term,action) SELECT $1,'term '||n,'read' FROM generate_series(2,$2::int) n`, owner, store.MaxRulesPerUser); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateRule(f.ctx, owner, "one more", store.RuleHide, nil); !errors.Is(err, store.ErrRuleLimitReached) {
		t.Errorf("rule beyond the limit = %v", err)
	}
}

func TestFailingSourceBacksOffUntilItSucceeds(t *testing.T) {
	f := newScheduleFixture(t, 15, 60)
	reader := f.user(t, "reader@example.com", nil)
	sourceID := f.source(t, "failing", nil, nil, reader)
	due := func() bool {
		t.Helper()
		targets, err := f.store.DueSources(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(targets) == 1
	}
	checkedAgo := func(minutes int) {
		t.Helper()
		if _, err := f.pool.Exec(f.ctx, `UPDATE feed_sources SET last_checked_at=NOW()-make_interval(mins => $2::int) WHERE id=$1`, sourceID, minutes); err != nil {
			t.Fatal(err)
		}
	}
	// Wait after the n-th failure in minutes: 60, 120, 240, … up to one day.
	for failure, wait := range []int{60, 120, 240, 480, 960, 1440, 1440} {
		lease, claimed, err := f.store.ClaimSource(f.ctx, sourceID, nil)
		if err != nil || !claimed {
			t.Fatalf("claim %d = %v, %v", failure, claimed, err)
		}
		if err := f.store.ReleaseSourceLease(f.ctx, lease, "the source returned HTTP 500"); err != nil {
			t.Fatal(err)
		}
		checkedAgo(wait - 1)
		if due() {
			t.Fatalf("after failure %d the source is due before %d minutes", failure+1, wait)
		}
		checkedAgo(wait + 1)
		if !due() {
			t.Fatalf("after failure %d the source is not due after %d minutes", failure+1, wait)
		}
	}
	// A manual refresh does not wait for the backoff.
	checkedAgo(16)
	lease, claimed, err := f.store.ClaimSource(f.ctx, sourceID, &reader)
	if err != nil || !claimed {
		t.Fatalf("manual claim = %v, %v", claimed, err)
	}
	subscriptions, err := f.store.ListFeedsForUser(f.ctx, reader)
	if err != nil || subscriptions[0].FailureCount != 7 {
		t.Fatalf("failure count = %+v, %v", subscriptions, err)
	}
	if err := f.store.CommitSourceNotModified(f.ctx, lease); err != nil {
		t.Fatal(err)
	}
	subscriptions, err = f.store.ListFeedsForUser(f.ctx, reader)
	if err != nil || subscriptions[0].FailureCount != 0 || subscriptions[0].LastSuccessAt == nil {
		t.Fatalf("after success = %+v, %v", subscriptions, err)
	}
}
