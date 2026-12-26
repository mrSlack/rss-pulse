package feeds

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	previewItems      = 5
	previewCandidates = 20
)

// Preview describes what an address serves, so that an administrator can decide about
// a feed request. URL is the address after redirects. A feed has a Title and Articles;
// a web page has the feeds it links to in Candidates.
type Preview struct {
	URL        string          `json:"url"`
	IsFeed     bool            `json:"isFeed"`
	Title      string          `json:"title"`
	Articles   []string        `json:"articles"`
	Candidates []FeedCandidate `json:"candidates"`
}

// FeedCandidate is a feed announced by a web page (<link rel="alternate">).
type FeedCandidate struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// previewFetcher follows redirects to other hosts, which refreshes of an approved
// source do not: its result is only shown, and the administrator approves the final
// address. Every hop must still resolve to public addresses only.
var previewFetcher = fetcher{client: newPreviewHTTPClient(), validate: validateURL}

func newPreviewHTTPClient() *http.Client {
	client := newSafeHTTPClient()
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if via[len(via)-1].URL.Scheme == "https" && request.URL.Scheme != "https" {
			return errors.New("redirect target cannot downgrade HTTPS")
		}
		_, err := validateURL(request.Context(), request.URL.String())
		return err
	}
	return client
}

// LoadPreview downloads an address once and describes it without storing anything.
func LoadPreview(ctx context.Context, rawURL string) (Preview, error) {
	return previewFetcher.preview(ctx, rawURL)
}

func (f fetcher) preview(ctx context.Context, rawURL string) (Preview, error) {
	response, err := f.download(ctx, rawURL, Validators{})
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{URL: response.url.String(), Articles: []string{}, Candidates: []FeedCandidate{}}
	document, err := Parse(response.body, response.url)
	if err == nil {
		preview.IsFeed = true
		preview.Title = document.Title
		for _, item := range document.Items[:min(previewItems, len(document.Items))] {
			preview.Articles = append(preview.Articles, item.Title)
		}
		return preview, nil
	}
	preview.Title, preview.Candidates = findFeedLinks(response.body, response.contentType, response.url)
	return preview, nil
}

// findFeedLinks reads the title and the announced RSS and Atom feeds of a web page.
func findFeedLinks(body []byte, contentType string, base *url.URL) (string, []FeedCandidate) {
	candidates := []FeedCandidate{}
	reader, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		return "", candidates
	}
	title := ""
	seen := map[string]bool{}
	tokenizer := html.NewTokenizer(reader)
	for len(candidates) < previewCandidates {
		kind := tokenizer.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		token := tokenizer.Token()
		if token.Data == "title" && title == "" && tokenizer.Next() == html.TextToken {
			title = strings.Join(strings.Fields(string(tokenizer.Text())), " ")
			continue
		}
		attributes := map[string]string{}
		for _, attribute := range token.Attr {
			attributes[attribute.Key] = strings.TrimSpace(attribute.Val)
		}
		switch token.Data {
		case "base":
			if parsed, err := base.Parse(attributes["href"]); err == nil && attributes["href"] != "" {
				base = parsed
			}
		case "link":
			if !isFeedLink(attributes["rel"], attributes["type"]) || attributes["href"] == "" {
				continue
			}
			target, err := base.Parse(attributes["href"])
			if err != nil || target.User != nil || target.Hostname() == "" || (target.Scheme != "http" && target.Scheme != "https") || seen[target.String()] {
				continue
			}
			seen[target.String()] = true
			candidates = append(candidates, FeedCandidate{URL: target.String(), Title: attributes["title"]})
		}
	}
	return title, candidates
}

func isFeedLink(rel, mediaType string) bool {
	mediaType, _, _ = strings.Cut(strings.ToLower(mediaType), ";")
	switch strings.TrimSpace(mediaType) {
	case "application/rss+xml", "application/atom+xml", "application/rdf+xml":
	default:
		return false
	}
	for _, value := range strings.Fields(strings.ToLower(rel)) {
		if value == "alternate" {
			return true
		}
	}
	return false
}

// PreviewTimeout bounds a preview including DNS and redirects.
const PreviewTimeout = 15 * time.Second
