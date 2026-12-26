package feeds_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pulse-reader/app/internal/feeds"
)

func TestArticleImages(t *testing.T) {
	markup := `<p>Text</p>
		<img src="/media/cover.jpg">
		<img data-src="https://cdn.example.com/inside.jpg">
		<img src="/media/cover.jpg" alt="Cover &amp; more">
		<img src="javascript:alert(1)"><img src="data:image/png;base64,AAAA"><img src="https://user:pass@example.com/x.png">
		<img srcset="https://cdn.example.com/w_1,c_fit/small.jpg 1x, https://cdn.example.com/w_2,c_fit/large.jpg 2x">
		<picture><source srcset="/a.avif"><img src="/a.jpg"></picture>
		<picture><source srcset="/b.avif 1x, /b2.avif 2x"><img alt="Lazy"></picture>
		<video><source src="/film.mp4"></video>
		<img src="https://stats.example/p.gif" width="1" height="1">`
	want := []feeds.ArticleImage{
		{URL: "https://example.com/media/cover.jpg", Alt: "Cover & more"},
		{URL: "https://cdn.example.com/inside.jpg"},
		{URL: "https://cdn.example.com/w_2,c_fit/large.jpg"},
		{URL: "https://example.com/a.jpg"},
		{URL: "https://example.com/b2.avif", Alt: "Lazy"},
	}
	if got := feeds.ArticleImages(markup, "https://example.com/news/one"); !reflect.DeepEqual(got, want) {
		t.Fatalf("images = %+v", got)
	}
	for _, address := range []string{"", "not a URL"} {
		if got := feeds.ArticleImages(`<img src="/image.jpg">`, address); len(got) != 0 {
			t.Fatalf("images for article address %q = %+v", address, got)
		}
	}
	many := strings.Repeat("<img src=x>", 3) + "<img src=1><img src=2><img src=3><img src=4><img src=5><img src=6><img src=7><img src=8><img src=9>"
	if got := feeds.ArticleImages(many, "https://example.com/"); len(got) != 8 {
		t.Fatalf("got %d images, want 8", len(got))
	}
}
