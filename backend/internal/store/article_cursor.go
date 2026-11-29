package store

import (
	"encoding/base64"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidCursor reports a malformed article paging cursor.
var ErrInvalidCursor = errors.New("invalid article cursor")

// maxEncodedCursorLength bounds the opaque cursor before decoding. A valid
// cursor encodes two signed 64-bit integers and a separator (at most 41 bytes).
const maxEncodedCursorLength = 64

// ArticleCursor identifies the position of an article in the article list
// order (published_at DESC, id DESC). A page requested with a cursor contains
// only articles strictly after that position.
type ArticleCursor struct {
	PublishedAt time.Time
	ID          int64
}

// EncodeArticleCursor returns an opaque, URL-safe cursor. PostgreSQL stores
// timestamps with microsecond precision, so microseconds are lossless.
func EncodeArticleCursor(cursor ArticleCursor) string {
	raw := strconv.FormatInt(cursor.PublishedAt.UnixMicro(), 10) + ":" + strconv.FormatInt(cursor.ID, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeArticleCursor parses a cursor produced by EncodeArticleCursor. Any
// input that is not the canonical encoding of a positive article ID is
// rejected with ErrInvalidCursor.
func DecodeArticleCursor(encoded string) (ArticleCursor, error) {
	if encoded == "" || len(encoded) > maxEncodedCursorLength {
		return ArticleCursor{}, ErrInvalidCursor
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return ArticleCursor{}, ErrInvalidCursor
	}
	rawTime, rawID, found := strings.Cut(string(decoded), ":")
	if !found {
		return ArticleCursor{}, ErrInvalidCursor
	}
	micros, err := strconv.ParseInt(rawTime, 10, 64)
	if err != nil {
		return ArticleCursor{}, ErrInvalidCursor
	}
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id < 1 {
		return ArticleCursor{}, ErrInvalidCursor
	}
	cursor := ArticleCursor{PublishedAt: time.UnixMicro(micros).UTC(), ID: id}
	// Requiring the canonical form rejects signs, leading zeros, padding and
	// other spellings that would otherwise decode to the same position.
	if EncodeArticleCursor(cursor) != encoded {
		return ArticleCursor{}, ErrInvalidCursor
	}
	return cursor, nil
}

// RankCursor identifies the position of an article in the Latest order
// (rank_key DESC, id DESC).
type RankCursor struct {
	Key float64
	ID  int64
}

// EncodeRankCursor returns an opaque, URL-safe cursor. The key is encoded as
// the hex of its IEEE 754 bits, so it round-trips exactly.
func EncodeRankCursor(cursor RankCursor) string {
	raw := "r:" + strconv.FormatUint(math.Float64bits(cursor.Key), 16) + ":" + strconv.FormatInt(cursor.ID, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeRankCursor parses a cursor produced by EncodeRankCursor. Anything but
// its canonical encoding, including a date cursor, is rejected with
// ErrInvalidCursor.
func DecodeRankCursor(encoded string) (RankCursor, error) {
	if encoded == "" || len(encoded) > maxEncodedCursorLength {
		return RankCursor{}, ErrInvalidCursor
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return RankCursor{}, ErrInvalidCursor
	}
	rest, found := strings.CutPrefix(string(decoded), "r:")
	if !found {
		return RankCursor{}, ErrInvalidCursor
	}
	rawBits, rawID, found := strings.Cut(rest, ":")
	if !found {
		return RankCursor{}, ErrInvalidCursor
	}
	bits, err := strconv.ParseUint(rawBits, 16, 64)
	if err != nil {
		return RankCursor{}, ErrInvalidCursor
	}
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id < 1 {
		return RankCursor{}, ErrInvalidCursor
	}
	key := math.Float64frombits(bits)
	if math.IsNaN(key) || math.IsInf(key, 0) {
		return RankCursor{}, ErrInvalidCursor
	}
	cursor := RankCursor{Key: key, ID: id}
	if EncodeRankCursor(cursor) != encoded {
		return RankCursor{}, ErrInvalidCursor
	}
	return cursor, nil
}
