package feeds

import (
	"bytes"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"mime"
	"net/url"
	"path"
	"strings"
	"time"

	"golang.org/x/text/encoding/htmlindex"
)

// MaxFutureDate is how far ahead of the server clock a publication date may be.
const MaxFutureDate = 15 * time.Minute

type Item struct {
	GUID           string
	Title          string
	URL            string
	Summary        string
	PublishedAt    time.Time
	HasPublishedAt bool
	Enclosure      Enclosure
}

// Enclosure is the audio or video file attached to an item; URL is empty when there is none.
type Enclosure struct {
	URL  string
	Type string
}

type Document struct {
	Title   string
	SiteURL string
	Items   []Item
}

type rawFeed struct {
	XMLName  xml.Name
	Title    []element   `xml:"title"`
	Links    []element   `xml:"link"`
	Channel  rssChannel  `xml:"channel"`
	Entries  []atomEntry `xml:"entry"`
	RDFItems []rssItem   `xml:"item"`
}

type rssChannel struct {
	XMLName xml.Name
	Title   []element `xml:"title"`
	Links   []element `xml:"link"`
	Items   []rssItem `xml:"item"`
}

type rssItem struct {
	XMLName xml.Name
	// About is the RSS 1.0 (RDF) item identifier, used as GUID fallback before the link.
	About          string    `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# about,attr"`
	GUID           []element `xml:"guid"`
	Title          []element `xml:"title"`
	Links          []element `xml:"link"`
	Description    []element `xml:"description"`
	ContentEncoded string    `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	Published      []element `xml:"pubDate"`
	Updated        []element `xml:"updated"`
	DCDate         string    `xml:"http://purl.org/dc/elements/1.1/ date"`
	Enclosures     []element `xml:"enclosure"`
}

type atomEntry struct {
	XMLName   xml.Name
	ID        []element  `xml:"id"`
	Title     []element  `xml:"title"`
	Summary   []atomText `xml:"summary"`
	Content   []atomText `xml:"content"`
	Published []element  `xml:"published"`
	Updated   []element  `xml:"updated"`
	Links     []element  `xml:"link"`
}

// element is a child element with its namespace. encoding/xml matches a field tag
// without a namespace against every namespace, and a repeated element overwrites a
// single field, so <media:title> or <atom:link> after the feed's own <title> or <link>
// would replace it. Collecting all of them lets ownText pick the right one.
type element struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
	Href    string `xml:"href,attr"`
	Rel     string `xml:"rel,attr"`
	URL     string `xml:"url,attr"`
	Type    string `xml:"type,attr"`
}

// ownText returns the first non-empty text among the elements in the parent's own
// namespace or, when there is none, among the extension elements (such as media:title).
func ownText(parent xml.Name, elements []element) string {
	fallback := ""
	for _, candidate := range elements {
		if strings.TrimSpace(candidate.Text) == "" {
			continue
		}
		if candidate.XMLName.Space == parent.Space {
			return candidate.Text
		}
		if fallback == "" {
			fallback = candidate.Text
		}
	}
	return fallback
}

// alternateHref returns the target of the first Atom link to the page itself.
func alternateHref(links []element) string {
	for _, link := range links {
		if link.Href != "" && (link.Rel == "alternate" || link.Rel == "") {
			return link.Href
		}
	}
	return ""
}

// rssLink returns the text of the RSS link element, or an Atom alternate link.
func rssLink(parent xml.Name, links []element) string {
	return firstNonEmpty(ownText(parent, links), alternateHref(links))
}

// mediaExtensions types enclosures whose feed omits the type or sends a generic one.
var mediaExtensions = map[string]string{
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".opus": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac", ".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm",
}

// mediaEnclosure returns the first audio or video file among RSS enclosures or Atom
// links with rel="enclosure".
func mediaEnclosure(candidates []element, base *url.URL) Enclosure {
	for _, candidate := range candidates {
		raw := candidate.URL
		if candidate.XMLName.Local == "link" {
			if candidate.Rel != "enclosure" {
				continue
			}
			raw = candidate.Href
		}
		address, err := url.Parse(resolve(base, strings.TrimSpace(raw)))
		if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.Host == "" || address.User != nil || len(address.String()) > 4000 {
			continue
		}
		mediaType, _, err := mime.ParseMediaType(candidate.Type)
		if err != nil || (!strings.HasPrefix(mediaType, "audio/") && !strings.HasPrefix(mediaType, "video/")) {
			mediaType = mediaExtensions[strings.ToLower(path.Ext(address.Path))]
		}
		if mediaType != "" {
			return Enclosure{URL: address.String(), Type: limitRunes(mediaType, 100)}
		}
	}
	return Enclosure{}
}

// ownContent is ownText for Atom text constructs. Extensions such as <media:content>
// share the element name but carry no article text, so they are never used.
func ownContent(parent xml.Name, texts []atomText) string {
	for _, candidate := range texts {
		if candidate.XMLName.Space != parent.Space {
			continue
		}
		if text := candidate.String(); strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// atomText is an Atom text construct. type="text" and type="html" carry escaped
// character data that is decoded once; type="xhtml" carries inline XHTML markup,
// which is kept as markup.
type atomText struct {
	XMLName xml.Name
	Type    string `xml:"type,attr"`
	Text    string `xml:",chardata"`
	Inner   string `xml:",innerxml"`
}

func (t atomText) String() string {
	if strings.EqualFold(strings.TrimSpace(t.Type), "xhtml") {
		return unwrapXHTMLDiv(strings.TrimSpace(t.Inner))
	}
	return t.Text
}

// unwrapXHTMLDiv removes the single wrapping <div> that RFC 4287 requires around
// XHTML content, but only when it is a plain unprefixed div whose attributes are
// namespace declarations and that encloses the entire value.
func unwrapXHTMLDiv(inner string) string {
	decoder := xml.NewDecoder(strings.NewReader(inner))
	decoder.Entity = xml.HTMLEntity
	token, err := decoder.Token()
	if err != nil {
		return inner
	}
	start, ok := token.(xml.StartElement)
	if !ok || start.Name.Local != "div" || !strings.HasPrefix(inner, "<div") {
		return inner
	}
	for _, attribute := range start.Attr {
		if attribute.Name.Space != "xmlns" && !(attribute.Name.Space == "" && attribute.Name.Local == "xmlns") {
			return inner
		}
	}
	contentStart := decoder.InputOffset()
	for depth := 1; depth > 0; {
		token, err := decoder.Token()
		if err != nil {
			return inner
		}
		switch token.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
	}
	if decoder.InputOffset() != int64(len(inner)) || !strings.HasSuffix(inner, "</div>") {
		return inner
	}
	contentEnd := int64(len(inner) - len("</div>"))
	if contentEnd < contentStart {
		return ""
	}
	return strings.TrimSpace(inner[contentStart:contentEnd])
}

func Parse(data []byte, base *url.URL) (Document, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = true
	// Many feeds use HTML entities such as &nbsp; without declaring them.
	decoder.Entity = xml.HTMLEntity
	decoder.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		encoding, err := htmlindex.Get(label)
		if err != nil {
			return nil, err
		}
		return encoding.NewDecoder().Reader(input), nil
	}
	var raw rawFeed
	if err := decoder.Decode(&raw); err != nil {
		return Document{}, errors.New("the response is not a valid RSS or Atom feed")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Document{}, errors.New("the RSS feed contains trailing or malformed data")
	}

	channelTitle := strings.TrimSpace(ownText(raw.Channel.XMLName, raw.Channel.Title))
	feedTitle := strings.TrimSpace(ownText(raw.XMLName, raw.Title))
	title := firstNonEmpty(channelTitle, feedTitle)
	siteLink := strings.TrimSpace(firstNonEmpty(rssLink(raw.Channel.XMLName, raw.Channel.Links), alternateHref(raw.Links)))
	document := Document{Title: title, SiteURL: resolve(base, siteLink)}

	switch strings.ToLower(raw.XMLName.Local) {
	case "rss", "rdf":
		if channelTitle == "" {
			return Document{}, errors.New("the RSS feed is missing a channel title")
		}
		items := raw.Channel.Items
		if strings.EqualFold(raw.XMLName.Local, "rdf") {
			items = raw.RDFItems
		}
		for _, item := range items {
			name := item.XMLName
			document.Items = appendItem(document.Items,
				firstNonEmpty(ownText(name, item.GUID), item.About),
				ownText(name, item.Title),
				rssLink(name, item.Links),
				firstNonEmpty(item.ContentEncoded, ownText(name, item.Description)),
				firstNonEmpty(ownText(name, item.Published), ownText(name, item.Updated), item.DCDate), item.Enclosures, base)
		}
	case "feed":
		if feedTitle == "" {
			return Document{}, errors.New("the Atom feed is missing a title")
		}
		for _, entry := range raw.Entries {
			name := entry.XMLName
			document.Items = appendItem(document.Items, ownText(name, entry.ID), ownText(name, entry.Title), alternateHref(entry.Links),
				firstNonEmpty(ownContent(name, entry.Summary), ownContent(name, entry.Content)),
				firstNonEmpty(ownText(name, entry.Published), ownText(name, entry.Updated)), entry.Links, base)
		}
	default:
		return Document{}, errors.New("the source does not contain an RSS or Atom feed")
	}
	if len(document.Items) > 200 {
		document.Items = document.Items[:200]
	}
	return document, nil
}

func appendItem(items []Item, guid, title, itemURL, summary, published string, enclosures []element, base *url.URL) []Item {
	title = strings.TrimSpace(title)
	if title == "" {
		return items
	}
	resolvedURL := resolve(base, strings.TrimSpace(itemURL))
	guid = strings.TrimSpace(guid)
	if guid == "" {
		guid = resolvedURL
	}
	if guid == "" {
		guid = title + "|" + strings.TrimSpace(published)
	}
	publishedAt, hasPublishedAt := parseDate(published)
	// A date in the future would keep the article at the top of every list, so it
	// counts as unknown; a feed with a slightly wrong clock is tolerated.
	now := time.Now().UTC()
	if publishedAt.After(now.Add(MaxFutureDate)) {
		hasPublishedAt = false
	}
	if !hasPublishedAt {
		publishedAt = now
	}
	return append(items, Item{
		GUID:           limitRunes(guid, 1500),
		Title:          limitRunes(html.UnescapeString(title), 500),
		URL:            resolvedURL,
		Summary:        limitRunes(strings.TrimSpace(summary), 20000),
		PublishedAt:    publishedAt,
		HasPublishedAt: hasPublishedAt,
		Enclosure:      mediaEnclosure(enclosures, base),
	})
}

func resolve(base *url.URL, raw string) string {
	if raw == "" || base == nil {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	resolved := base.ResolveReference(parsed)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return ""
	}
	return resolved.String()
}

// rfc822Zones maps the zone names allowed by RFC 822 to numeric offsets. Go's
// time package only knows the offset of a named zone when it is the local zone,
// so these names are rewritten before parsing.
var rfc822Zones = map[string]string{
	"UT": "+0000", "UTC": "+0000", "GMT": "+0000", "Z": "+0000",
	"EST": "-0500", "EDT": "-0400",
	"CST": "-0600", "CDT": "-0500",
	"MST": "-0700", "MDT": "-0600",
	"PST": "-0800", "PDT": "-0700",
}

// dateLayouts covers RFC 3339/ISO 8601 and RFC 822/1123 dates as they appear in
// real feeds: one- or two-digit days, optional weekday and seconds, two- or
// four-digit years, and numeric offsets with or without a colon. Layouts
// without a zone are interpreted as UTC.
var dateLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05",
	"2006-01-02",
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 -07:00",
	"Mon, 2 Jan 2006 15:04 -0700",
	"Mon, 2 Jan 06 15:04:05 -0700",
	"Mon, 2 Jan 06 15:04 -0700",
	"2 Jan 2006 15:04:05 -0700",
	"2 Jan 2006 15:04 -0700",
	"2 Jan 06 15:04:05 -0700",
	"2 Jan 06 15:04 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	"2 Jan 2006 15:04:05 MST",
	"2 Jan 06 15:04 MST",
	"Monday, 02-Jan-06 15:04:05 MST",
}

func parseDate(value string) (time.Time, bool) {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return time.Time{}, false
	}
	if offset, ok := rfc822Zones[strings.ToUpper(fields[len(fields)-1])]; ok && len(fields) > 1 {
		fields[len(fields)-1] = offset
	}
	value = strings.Join(fields, " ")
	for _, layout := range dateLayouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func limitRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}
