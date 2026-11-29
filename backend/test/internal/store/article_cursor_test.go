package store_test

import (
	"encoding/base64"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/pulse-reader/app/internal/store"
)

func TestArticleCursorRoundTripKeepsMicrosecondsAndID(t *testing.T) {
	cursor := store.ArticleCursor{PublishedAt: time.Date(2026, 10, 31, 23, 59, 58, 123456000, time.UTC), ID: 4242}
	encoded := store.EncodeArticleCursor(cursor)
	decoded, err := store.DecodeArticleCursor(encoded)
	if err != nil {
		t.Fatalf("DecodeArticleCursor(%q) error = %v", encoded, err)
	}
	if !decoded.PublishedAt.Equal(cursor.PublishedAt) || decoded.ID != cursor.ID {
		t.Fatalf("decoded cursor = %+v, want %+v", decoded, cursor)
	}
	before := store.ArticleCursor{PublishedAt: time.Date(1965, 1, 2, 3, 4, 5, 6000, time.UTC), ID: 1}
	decoded, err = store.DecodeArticleCursor(store.EncodeArticleCursor(before))
	if err != nil || !decoded.PublishedAt.Equal(before.PublishedAt) || decoded.ID != 1 {
		t.Fatalf("pre-epoch cursor round trip = (%+v, %v), want %+v", decoded, err, before)
	}
}

func TestArticleCursorRejectsMalformedInput(t *testing.T) {
	raw := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	valid := store.EncodeArticleCursor(store.ArticleCursor{PublishedAt: time.Unix(1700000000, 0), ID: 7})
	cases := map[string]string{
		"empty":            "",
		"not base64":       "%%%",
		"padded base64":    valid + "=",
		"standard base64":  base64.StdEncoding.EncodeToString([]byte("1700000000000000:77")),
		"missing id":       raw("1700000000000000"),
		"missing time":     raw(":7"),
		"zero id":          raw("1700000000000000:0"),
		"negative id":      raw("1700000000000000:-7"),
		"plus sign":        raw("+1700000000000000:7"),
		"leading zero id":  raw("1700000000000000:07"),
		"extra field":      raw("1700000000000000:7:1"),
		"non numeric":      raw("yesterday:7"),
		"whitespace":       raw("1700000000000000: 7"),
		"overflowing id":   raw("1700000000000000:99999999999999999999"),
		"overflowing time": raw("99999999999999999999:7"),
		"too long":         raw("1700000000000000:7" + string(make([]byte, 80))),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := store.DecodeArticleCursor(input); !errors.Is(err, store.ErrInvalidCursor) {
				t.Fatalf("DecodeArticleCursor(%q) error = %v, want ErrInvalidCursor", input, err)
			}
		})
	}
}

func TestRankCursorRoundTrip(t *testing.T) {
	for _, key := range []float64{-0.5, 0, math.Copysign(0, -1), 12.345678901234567, 1e300} {
		cursor := store.RankCursor{Key: key, ID: math.MaxInt64}
		encoded := store.EncodeRankCursor(cursor)
		decoded, err := store.DecodeRankCursor(encoded)
		if err != nil || decoded.ID != cursor.ID || math.Float64bits(decoded.Key) != math.Float64bits(cursor.Key) {
			t.Fatalf("round trip of %+v = (%+v, %v)", cursor, decoded, err)
		}
	}
}

func TestRankCursorRejectsNonCanonical(t *testing.T) {
	raw := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	valid := store.EncodeRankCursor(store.RankCursor{Key: 1.5, ID: 7})
	cases := map[string]string{
		"empty":         "",
		"not base64":    "%%%",
		"padded":        valid + "=",
		"missing id":    raw("r:3ff8000000000000"),
		"missing key":   raw("r::7"),
		"no prefix":     raw("3ff8000000000000:7"),
		"uppercase hex": raw("r:3FF8000000000000:7"),
		"leading zero":  raw("r:03ff8000000000000:7"),
		"zero id":       raw("r:3ff8000000000000:0"),
		"extra field":   raw("r:3ff8000000000000:7:1"),
		"date cursor":   store.EncodeArticleCursor(store.ArticleCursor{PublishedAt: time.Unix(1700000000, 0), ID: 7}),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := store.DecodeRankCursor(input); !errors.Is(err, store.ErrInvalidCursor) {
				t.Fatalf("DecodeRankCursor(%q) error = %v, want ErrInvalidCursor", input, err)
			}
		})
	}
}

func TestRankCursorRejectsNaNAndInf(t *testing.T) {
	for _, key := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		encoded := store.EncodeRankCursor(store.RankCursor{Key: key, ID: 7})
		if _, err := store.DecodeRankCursor(encoded); !errors.Is(err, store.ErrInvalidCursor) {
			t.Fatalf("DecodeRankCursor(%v) error = %v, want ErrInvalidCursor", key, err)
		}
	}
}

func TestDateCursorRejectsRankCursor(t *testing.T) {
	encoded := store.EncodeRankCursor(store.RankCursor{Key: 1.5, ID: 7})
	if _, err := store.DecodeArticleCursor(encoded); !errors.Is(err, store.ErrInvalidCursor) {
		t.Fatalf("DecodeArticleCursor(rank cursor) error = %v, want ErrInvalidCursor", err)
	}
}
