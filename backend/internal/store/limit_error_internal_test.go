package store

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLimitErrorKeepsValidText(t *testing.T) {
	got := limitError(strings.Repeat("a", 499) + "я" + strings.Repeat("b", 50))
	if !utf8.ValidString(got) || len(got) != 499 {
		t.Errorf("limitError() has %d bytes, valid = %v; want 499 valid bytes", len(got), utf8.ValidString(got))
	}
	if got := limitError("a\x00b\xffc"); got != "ab?c" {
		t.Errorf("limitError() = %q", got)
	}
}

func TestNormalizeFeedURLRejectsCredentials(t *testing.T) {
	if _, err := NormalizeFeedURL("https://user:secret@example.com/feed"); !errors.Is(err, ErrInvalidFeedURL) {
		t.Errorf("error = %v, want ErrInvalidFeedURL", err)
	}
}
