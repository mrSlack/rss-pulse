package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/pulse-reader/app/internal/feeds"
	"github.com/pulse-reader/app/internal/store"
)

const (
	// imageSlots bounds the images held in memory at once, each up to
	// feeds.MaxImageBytes, from the download until the reader has received them.
	imageSlots = 32
	// imageWait and imageTimeout together stay below the server's write timeout.
	imageWait    = 5 * time.Second
	imageTimeout = 12 * time.Second
)

// ImageLoader downloads an image; see feeds.LoadImage.
type ImageLoader func(ctx context.Context, rawURL string) (feeds.Image, error)

// WithImageProxy makes readers load article images through Pulse, so that publishers do
// not see their addresses. Without this option browsers load images directly.
func WithImageProxy(load ImageLoader) Option {
	return func(h *Handler) { h.loadImage = load }
}

type articleImage struct {
	Src string `json:"src"`
	Alt string `json:"alt"`
}

type articleResponse struct {
	store.Article
	Images []articleImage `json:"images"`
}

func (h *Handler) articleResponse(article store.Article) articleResponse {
	response := articleResponse{Article: article, Images: []articleImage{}}
	for _, image := range feeds.ArticleImages(article.Summary, article.URL) {
		source := image.URL
		if h.loadImage != nil {
			source = "/api/articles/" + strconv.FormatInt(article.ID, 10) + "/images/" + imageKey(image.URL)
		}
		response.Images = append(response.Images, articleImage{Src: source, Alt: image.Alt})
	}
	return response
}

// imageKey names an image within its article. It changes with the address, so a browser
// may cache the file.
func imageKey(address string) string {
	sum := sha256.Sum256([]byte(address))
	return hex.EncodeToString(sum[:12])
}

// articleImage serves an image of an article the user can read. The address comes from
// the stored article, never from the request, so nothing else can be fetched through it.
func (h *Handler) articleImage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "article.id_invalid", "The article ID is invalid.")
		return
	}
	user, _ := currentUser(r)
	article, err := h.store.GetArticleForUser(r.Context(), user.ID, id)
	if err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, apiError{http.StatusNotFound, "article.not_found", "The article was not found."}}},
			apiError{http.StatusInternalServerError, "article.load_failed", "Articles could not be loaded."})
		return
	}
	address := ""
	for _, image := range feeds.ArticleImages(article.Summary, article.URL) {
		if imageKey(image.URL) == chi.URLParam(r, "key") {
			address = image.URL
		}
	}
	if address == "" || h.loadImage == nil {
		writeError(w, http.StatusNotFound, "article.image_not_found", "The article does not have this image.")
		return
	}

	wait := time.NewTimer(imageWait)
	defer wait.Stop()
	select {
	case h.images <- struct{}{}:
		defer func() { <-h.images }()
	case <-r.Context().Done():
		return
	case <-wait.C:
		writeError(w, http.StatusServiceUnavailable, "article.image_busy", "Too many images are being loaded. Try again shortly.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), imageTimeout)
	defer cancel()
	image, err := h.loadImage(ctx, address)
	if err != nil {
		if r.Context().Err() == nil {
			host := ""
			if parsed, parseErr := url.Parse(address); parseErr == nil {
				host = parsed.Hostname()
			}
			h.logger.Debug("article image not loaded", slog.Int64("article_id", id), slog.String("host", host), slog.String("error", err.Error()))
		}
		writeError(w, http.StatusBadGateway, "article.image_failed", "The image could not be loaded from its source.")
		return
	}
	header := w.Header()
	header.Set("Content-Type", image.ContentType)
	header.Set("Content-Length", strconv.Itoa(len(image.Body)))
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(image.Body)
}
