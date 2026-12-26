package feeds

import (
	"errors"
	"html"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var ErrInvalidStopWord = errors.New("stop word must contain between 1 and 80 letters or digits")

// NormalizeStopWord makes words and phrases comparable across markup and spacing.
func NormalizeStopWord(value string) (string, error) {
	normalized := normalizeWords(value)
	if normalized == "" || len([]rune(normalized)) > 80 {
		return "", ErrInvalidStopWord
	}
	return normalized, nil
}

// FindStopWordMatch returns the first configured word or phrase found in text.
func FindStopWordMatch(text string, terms []string) string {
	matches := StopWordMatcher(text)
	for _, term := range terms {
		if matches(term) {
			return term
		}
	}
	return ""
}

// StopWordMatcher normalizes text once and returns a function reporting whether a
// normalized word or phrase occurs in it.
func StopWordMatcher(text string) func(term string) bool {
	// Normalized text and terms are words separated by single spaces, so a whole-word
	// match is a substring match with a space on both sides. The spaces are ASCII, so a
	// byte match in UTF-8 always starts and ends on rune boundaries.
	padded := " " + normalizeWords(text) + " "
	return func(term string) bool {
		return term != "" && strings.Contains(padded, " "+term+" ")
	}
}

func normalizeWords(value string) string {
	value = norm.NFKC.String(html.UnescapeString(value))
	var result strings.Builder
	space := true
	inTag := false
	for _, r := range strings.ToLower(value) {
		if r == '<' {
			inTag = true
			if !space {
				result.WriteByte(' ')
				space = true
			}
			continue
		}
		if inTag {
			if r == '>' {
				inTag = false
			}
			continue
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			result.WriteRune(r)
			space = false
		} else if !space {
			result.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(result.String())
}
