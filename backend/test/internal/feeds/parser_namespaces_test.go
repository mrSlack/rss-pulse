package feeds_test

import (
	"net/url"
	"testing"
	"time"

	"github.com/pulse-reader/app/internal/feeds"
)

func parseOne(t *testing.T, data string) (feeds.Document, feeds.Item) {
	t.Helper()
	base, _ := url.Parse("https://example.com/feed.xml")
	document, err := feeds.Parse([]byte(data), base)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(document.Items) != 1 {
		t.Fatalf("got %d items, want 1", len(document.Items))
	}
	return document, document.Items[0]
}

func TestParseIgnoresExtensionElementsWithTheSameName(t *testing.T) {
	document, item := parseOne(t, `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
		<channel><title>Source</title><itunes:title/><link>https://example.com/blog</link><atom:link href="https://example.com/feed.xml" rel="self"/>
		<item><guid>1</guid><title>Real title</title><link>https://example.com/1</link><atom:link href="https://example.com/other"/>
		<media:title>Photo</media:title><description>Real text</description><media:description>Photo text</media:description></item></channel></rss>`)
	if document.Title != "Source" || document.SiteURL != "https://example.com/blog" {
		t.Errorf("document = %q %q", document.Title, document.SiteURL)
	}
	if item.Title != "Real title" || item.URL != "https://example.com/1" || item.Summary != "Real text" {
		t.Errorf("item = %+v, want the feed's own title, link and description", item)
	}
}

func TestParseAtomIgnoresMediaContent(t *testing.T) {
	_, item := parseOne(t, `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/"><title>Source</title>
		<entry><id>1</id><title>Real title</title><media:title>Photo</media:title><link href="/1"/><content type="html">Real text</content><media:content url="https://example.com/a.jpg"/></entry></feed>`)
	if item.Title != "Real title" || item.Summary != "Real text" {
		t.Errorf("item = %+v", item)
	}
}

func TestParseFallsBackToExtensionElements(t *testing.T) {
	_, item := parseOne(t, `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/" xmlns:atom="http://www.w3.org/2005/Atom"><channel><title>Source</title>
		<item><guid>1</guid><media:title>Photo</media:title><atom:link href="https://example.com/1"/></item></channel></rss>`)
	if item.Title != "Photo" || item.URL != "https://example.com/1" {
		t.Errorf("item = %+v", item)
	}
}

func TestParseAcceptsUndeclaredHTMLEntities(t *testing.T) {
	_, item := parseOne(t, `<rss version="2.0"><channel><title>Source</title><item><guid>1</guid><title>A&mdash;B&nbsp;C</title></item></channel></rss>`)
	if item.Title != "A—B\xc2\xa0C" {
		t.Errorf("title = %q", item.Title)
	}
}

func TestParseReadsDublinCoreDate(t *testing.T) {
	_, item := parseOne(t, `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/">
		<channel><title>Source</title></channel><item rdf:about="https://example.com/1"><title>One</title><link>https://example.com/1</link><dc:date>2026-10-24T09:00:00Z</dc:date></item></rdf:RDF>`)
	if !item.HasPublishedAt || !item.PublishedAt.Equal(time.Date(2026, 10, 24, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("date = %v %v", item.PublishedAt, item.HasPublishedAt)
	}
}

func TestParseTreatsFutureDateAsUnknown(t *testing.T) {
	_, item := parseOne(t, `<rss version="2.0"><channel><title>Source</title><item><guid>1</guid><title>One</title><pubDate>Mon, 01 Jan 2125 00:00:00 GMT</pubDate></item></channel></rss>`)
	if item.HasPublishedAt || item.PublishedAt.After(time.Now().Add(time.Minute)) {
		t.Errorf("date = %v %v, want the current time and no publication date", item.PublishedAt, item.HasPublishedAt)
	}
}
