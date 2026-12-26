package feeds_test

import (
	"net/url"
	"testing"

	"github.com/pulse-reader/app/internal/feeds"
)

func TestParseEnclosures(t *testing.T) {
	base, _ := url.Parse("https://pod.example/feed.xml")
	rss := func(enclosure string) string {
		return `<rss version="2.0"><channel><title>Pod</title><item><guid>1</guid><title>Episode</title>` + enclosure + `</item></channel></rss>`
	}
	for name, test := range map[string]struct {
		feed string
		want feeds.Enclosure
	}{
		"audio":          {rss(`<enclosure url="https://cdn.example/1.mp3?a=1&amp;b=2" length="10" type="audio/mpeg"/>`), feeds.Enclosure{URL: "https://cdn.example/1.mp3?a=1&b=2", Type: "audio/mpeg"}},
		"relative":       {rss(`<enclosure url="/1.mp3" type="Audio/MPEG; x=y"/>`), feeds.Enclosure{URL: "https://pod.example/1.mp3", Type: "audio/mpeg"}},
		"type missing":   {rss(`<enclosure url="https://cdn.example/1.M4A"/>`), feeds.Enclosure{URL: "https://cdn.example/1.M4A", Type: "audio/mp4"}},
		"after an image": {rss(`<enclosure url="https://cdn.example/1.jpg" type="image/jpeg"/><enclosure url="https://cdn.example/1.mp4" type="video/mp4"/>`), feeds.Enclosure{URL: "https://cdn.example/1.mp4", Type: "video/mp4"}},
		"image only":     {rss(`<enclosure url="https://cdn.example/1.jpg" type="image/jpeg"/>`), feeds.Enclosure{}},
		"unsafe scheme":  {rss(`<enclosure url="javascript:alert(1)" type="audio/mpeg"/>`), feeds.Enclosure{}},
		"credentials":    {rss(`<enclosure url="https://user:pw@cdn.example/1.mp3" type="audio/mpeg"/>`), feeds.Enclosure{}},
		"atom":           {`<feed xmlns="http://www.w3.org/2005/Atom"><title>Pod</title><entry><id>1</id><title>Episode</title><link href="https://pod.example/1"/><link rel="enclosure" type="audio/ogg" href="https://cdn.example/1.ogg"/></entry></feed>`, feeds.Enclosure{URL: "https://cdn.example/1.ogg", Type: "audio/ogg"}},
		"atom page link": {`<feed xmlns="http://www.w3.org/2005/Atom"><title>Pod</title><entry><id>1</id><title>Episode</title><link href="https://pod.example/1.mp3"/></entry></feed>`, feeds.Enclosure{}},
	} {
		document, err := feeds.Parse([]byte(test.feed), base)
		if err != nil || len(document.Items) != 1 {
			t.Fatalf("%s: %v, %d items", name, err, len(document.Items))
		}
		if got := document.Items[0].Enclosure; got != test.want {
			t.Errorf("%s: enclosure = %+v, want %+v", name, got, test.want)
		}
	}
}
