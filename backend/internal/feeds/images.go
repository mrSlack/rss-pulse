package feeds

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

const (
	maxArticleImages = 8
	// MaxImageBytes bounds one image that LoadImage holds in memory.
	MaxImageBytes = 8 << 20
)

// ArticleImage is an image an article's markup shows, with an absolute address.
type ArticleImage struct {
	URL string
	Alt string
}

// ArticleImages lists the distinct HTTP(S) images of an article's markup, at most
// eight. Images declared as one pixel wide or high only count visits and are left out.
func ArticleImages(markup, articleURL string) []ArticleImage {
	images := []ArticleImage{}
	base, err := url.Parse(articleURL)
	if err != nil || base.Hostname() == "" || !strings.Contains(markup, "<") {
		return images
	}
	pictureSource := ""
	tokenizer := html.NewTokenizer(strings.NewReader(markup))
	for len(images) < maxArticleImages {
		kind := tokenizer.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken && kind != html.EndTagToken {
			continue
		}
		token := tokenizer.Token()
		if token.Data == "picture" {
			pictureSource = ""
		}
		if kind == html.EndTagToken || (token.Data != "img" && token.Data != "source") {
			continue
		}
		attributes := map[string]string{}
		for _, attribute := range token.Attr {
			attributes[attribute.Key] = strings.TrimSpace(attribute.Val)
		}
		largest := lastSrcsetURL(firstNonEmpty(attributes["srcset"], attributes["data-srcset"]))
		if token.Data == "source" {
			// Alternatives of a <picture>; used only when its <img> names no file.
			pictureSource = firstNonEmpty(largest, pictureSource)
			continue
		}
		candidate := firstNonEmpty(attributes["src"], attributes["data-src"], attributes["data-original"], attributes["data-lazy-src"], largest, pictureSource)
		pictureSource = ""
		if candidate == "" || isPixel(attributes["width"]) || isPixel(attributes["height"]) {
			continue
		}
		target, err := base.Parse(candidate)
		if err != nil || target.User != nil || target.Hostname() == "" || (target.Scheme != "http" && target.Scheme != "https") {
			continue
		}
		address := target.String()
		if index := slices.IndexFunc(images, func(image ArticleImage) bool { return image.URL == address }); index >= 0 {
			images[index].Alt = firstNonEmpty(images[index].Alt, attributes["alt"])
			continue
		}
		images = append(images, ArticleImage{URL: address, Alt: attributes["alt"]})
	}
	return images
}

func isPixel(size string) bool {
	size = strings.TrimSuffix(size, "px")
	return size == "0" || size == "1"
}

// lastSrcsetURL returns the last candidate of a srcset, by convention the largest.
// Addresses may contain commas, so only a comma after a candidate separates them.
func lastSrcsetURL(srcset string) string {
	last := ""
	for {
		srcset = strings.TrimLeft(srcset, ", \t\r\n\f")
		if srcset == "" {
			return last
		}
		end := strings.IndexAny(srcset, " \t\r\n\f")
		if end < 0 {
			end = len(srcset)
		}
		address := srcset[:end]
		srcset = srcset[end:]
		last = strings.TrimRight(address, ",")
		if last != address {
			continue // no descriptor
		}
		_, srcset, _ = strings.Cut(srcset, ",")
	}
}

// Image is a downloaded raster image.
type Image struct {
	ContentType string
	Body        []byte
}

// imageFetcher follows redirects to other hosts, as image addresses commonly lead to a
// CDN. Every hop must resolve to public addresses only.
var imageFetcher = fetcher{client: newPreviewHTTPClient(), validate: validateURL}

// LoadImage downloads an image without sending cookies or a referrer.
func LoadImage(ctx context.Context, rawURL string) (Image, error) {
	return imageFetcher.image(ctx, rawURL)
}

func (f fetcher) image(ctx context.Context, rawURL string) (Image, error) {
	response, err := f.get(ctx, rawURL, "image/avif,image/webp,image/png,image/jpeg,image/gif,image/*;q=0.5", MaxImageBytes, Validators{})
	if err != nil {
		return Image{}, err
	}
	contentType := rasterType(response.body)
	if contentType == "" {
		return Image{}, errors.New("the address does not serve a supported image")
	}
	return Image{ContentType: contentType, Body: response.body}, nil
}

// rasterType recognizes an image by its content and returns "" for everything else. The
// type a server claims is not used. SVG is refused: it can contain scripts, and these
// files are served from the origin of Pulse.
func rasterType(body []byte) string {
	if len(body) >= 12 && string(body[4:8]) == "ftyp" && (string(body[8:12]) == "avif" || string(body[8:12]) == "avis") {
		return "image/avif"
	}
	switch detected := http.DetectContentType(body); detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/x-icon":
		return detected
	}
	return ""
}
