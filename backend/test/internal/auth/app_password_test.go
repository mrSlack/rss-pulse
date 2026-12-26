package auth_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/pulse-reader/app/internal/auth"
)

func TestAppPasswordsAreRandomAndEasyToType(t *testing.T) {
	first, err := auth.NewAppPassword()
	if err != nil {
		t.Fatal(err)
	}
	second, _ := auth.NewAppPassword()
	if first == second || !regexp.MustCompile(`^[a-km-np-z2-9]{5}(-[a-km-np-z2-9]{5}){3}$`).MatchString(first) {
		t.Fatalf("app passwords %q and %q", first, second)
	}
	typed := strings.ToUpper(strings.ReplaceAll(first, "-", " "))
	if auth.HashAppPassword(typed) != auth.HashAppPassword(first) || auth.HashAppPassword(first) == auth.HashAppPassword(second) {
		t.Fatal("the hash depends on case or separators, or not on the password")
	}
}
