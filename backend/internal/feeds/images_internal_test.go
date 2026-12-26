package feeds

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoadImageServesOnlyRasterImages(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	bodies := map[string][]byte{
		"/ok.png":    png,
		"/ok.avif":   []byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00"),
		"/page.png":  []byte("<!DOCTYPE html><script>alert(1)</script>"),
		"/image.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"/big.png":   append(bytes.Clone(png), make([]byte, MaxImageBytes)...),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			t.Errorf("request headers = %v", r.Header)
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(bodies[r.URL.Path])
	}))
	defer server.Close()
	for path, want := range map[string]string{"/ok.png": "image/png", "/ok.avif": "image/avif", "/page.png": "", "/image.svg": "", "/big.png": "", "/empty": ""} {
		image, err := loopbackFetcher(server).image(context.Background(), server.URL+path)
		if image.ContentType != want || (err == nil) != (want != "") {
			t.Errorf("%s: type %q, error %v", path, image.ContentType, err)
		}
	}
}

func TestLoadImageRefusesLocalAddresses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a local address was requested") }))
	defer server.Close()
	if _, err := LoadImage(context.Background(), server.URL+"/x.png"); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("error = %v, want ErrUnsafeURL", err)
	}
	redirect, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	origin, _ := http.NewRequest(http.MethodGet, "http://example.com/x.png", nil)
	if err := imageFetcher.client.CheckRedirect(redirect, []*http.Request{origin}); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("redirect error = %v, want ErrUnsafeURL", err)
	}
}
