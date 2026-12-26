package auth

import (
	"crypto/rand"
	"fmt"
	"strings"
)

// appPasswordAlphabet has 32 characters and leaves out l and o, which are easily
// mistaken for digits when the password is typed on a phone.
const appPasswordAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"

// NewAppPassword returns a random password of 100 bits, such as abcde-fghij-kmnpq-rstuv.
func NewAppPassword() (string, error) {
	random := make([]byte, 20)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate app password: %w", err)
	}
	var password strings.Builder
	for index, value := range random {
		if index > 0 && index%5 == 0 {
			password.WriteByte('-')
		}
		password.WriteByte(appPasswordAlphabet[value&31])
	}
	return password.String(), nil
}

// HashAppPassword hashes an app password for lookup. Case, spaces and dashes do not
// matter, so it can be typed without them.
func HashAppPassword(password string) string {
	return HashSessionToken(strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(password)))
}
