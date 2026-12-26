package feeds

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPreviewDescribesFeedsAndFindsFeedLinks(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/feed.xml", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(conditionalTestFeed)) })
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/feed.xml", http.StatusFound) })
	mux.HandleFunc("/gone", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusGone) })
	mux.HandleFunc("/blog/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title> My
			blog </title><link rel="stylesheet" href="a.css">
			<link rel="alternate" type="application/rss+xml" title="Posts &amp; news" href="feed.xml">
			<link rel="ALTERNATE" type="application/atom+xml; charset=utf-8" href="/atom.xml">
			<link rel="alternate" type="application/rss+xml" href="feed.xml">
			<link rel="alternate" type="application/rss+xml" href="javascript:alert(1)">
			<link rel="alternate" hreflang="de" href="/de"></head><body>Text</body></html>`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	f := loopbackFetcher(server)

	feed, err := f.preview(context.Background(), server.URL+"/moved")
	if err != nil || !feed.IsFeed || feed.Title != "Conditional" || feed.URL != server.URL+"/feed.xml" || len(feed.Articles) != 1 || feed.Articles[0] != "First" {
		t.Fatalf("feed preview = %+v, %v", feed, err)
	}
	page, err := f.preview(context.Background(), server.URL+"/blog/")
	if err != nil || page.IsFeed || page.Title != "My blog" {
		t.Fatalf("page preview = %+v, %v", page, err)
	}
	want := []FeedCandidate{{URL: server.URL + "/blog/feed.xml", Title: "Posts & news"}, {URL: server.URL + "/atom.xml"}}
	if len(page.Candidates) != 2 || page.Candidates[0] != want[0] || page.Candidates[1] != want[1] {
		t.Fatalf("candidates = %+v, want %+v", page.Candidates, want)
	}
	if _, err := f.preview(context.Background(), server.URL+"/gone"); err == nil {
		t.Fatal("preview of an HTTP error succeeded")
	}
}

func TestPreviewRefusesPrivateAddresses(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	if _, err := LoadPreview(context.Background(), server.URL); err == nil {
		t.Fatal("LoadPreview reached a loopback address")
	}
	previous, _ := http.NewRequest(http.MethodGet, "https://example.com/feed", nil)
	private, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1/feed", nil)
	if err := newPreviewHTTPClient().CheckRedirect(private, []*http.Request{previous}); err == nil {
		t.Fatal("a redirect to a loopback address was accepted")
	}
}
