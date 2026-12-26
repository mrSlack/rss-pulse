package store_test

import (
	"testing"

	"github.com/pulse-reader/app/internal/feeds"
)

func TestEnclosuresAreStoredUpdatedAndSurviveQuarantine(t *testing.T) {
	f := newScheduleFixture(t, 15, 15)
	reader := f.user(t, "reader@example.com", nil)
	sourceID := f.source(t, "podcast", nil, nil, reader)
	if _, err := f.pool.Exec(f.ctx, `DELETE FROM feed_stop_words`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.AddStopWord(f.ctx, "blockedword"); err != nil {
		t.Fatal(err)
	}
	episode := func(guid, title, file string) feeds.Item {
		result := item(guid, title)
		if file != "" {
			result.Enclosure = feeds.Enclosure{URL: "https://cdn.example/" + file, Type: "audio/mpeg"}
		}
		return result
	}
	enclosures := func() map[string]string {
		t.Helper()
		articles, err := f.store.ListArticlesForUser(f.ctx, reader, "all", nil, nil, "", nil, 50, 0, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		result := map[string]string{}
		for _, article := range articles {
			result[article.Title] = ""
			if article.Enclosure != nil {
				result[article.Title] = article.Enclosure.Type + " " + article.Enclosure.URL
			}
		}
		return result
	}
	expired := func() {
		t.Helper()
		if _, err := f.pool.Exec(f.ctx, `UPDATE feed_sources SET last_checked_at=NULL,last_success_at=NULL`); err != nil {
			t.Fatal(err)
		}
	}
	f.refresh(t, sourceID, episode("1", "Episode", ""), episode("2", "Text", ""), episode("3", "Blockedword episode", "3.mp3"))
	expired()
	f.refresh(t, sourceID, episode("1", "Episode", "1.mp3"), episode("2", "Text", ""))
	var quarantineID int64
	if err := f.pool.QueryRow(f.ctx, `SELECT id FROM blocked_feed_articles`).Scan(&quarantineID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ModerateBlockedFeedArticle(f.ctx, quarantineID, true, f.adminID); err != nil {
		t.Fatal(err)
	}
	got := enclosures()
	want := map[string]string{"Episode": "audio/mpeg https://cdn.example/1.mp3", "Text": "", "Blockedword episode": "audio/mpeg https://cdn.example/3.mp3"}
	for title, value := range want {
		if got[title] != value {
			t.Errorf("%s: enclosure %q, want %q", title, got[title], value)
		}
	}
}
