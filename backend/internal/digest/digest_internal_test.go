package digest

import (
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/pulse-reader/app/internal/store"
)

func TestNextUsesTheUsersClock(t *testing.T) {
	berlin := store.DigestSettings{Frequency: store.DigestDaily, Hour: 7, TimeZone: "Europe/Berlin"}
	weekly := berlin
	weekly.Frequency = store.DigestWeekly
	for _, test := range []struct {
		settings store.DigestSettings
		now, max string
	}{
		{berlin, "2026-12-26T05:59:00Z", "2026-12-26T06:00:00Z"},
		{berlin, "2026-12-26T06:00:00Z", "2026-12-27T06:00:00Z"},
		{berlin, "2027-03-27T12:00:00Z", "2027-03-28T05:00:00Z"}, // clocks go forward that night
		{weekly, "2026-12-26T05:00:00Z", "2026-12-28T06:00:00Z"},
		{weekly, "2026-12-28T06:00:00Z", "2027-01-04T06:00:00Z"},
	} {
		now, _ := time.Parse(time.RFC3339, test.now)
		if got := Next(test.settings, now).UTC().Format(time.RFC3339); got != test.max {
			t.Errorf("Next(%s, %s) = %s, want %s", test.settings.Frequency, test.now, got, test.max)
		}
	}
	for _, name := range []string{"", "Local", "../etc/passwd", "Mars/Base", strings.Repeat("a", 65)} {
		if _, ok := LoadZone(name); ok {
			t.Errorf("time zone %q was accepted", name)
		}
	}
}

func TestMessageKeepsFeedTextInItsPlace(t *testing.T) {
	articles := []store.DigestArticle{
		{Title: "Первая\r\nBcc: victim@example.com\r\n.\r\nQUIT", FeedTitle: "Feed\nX", URL: "https://example.com/1"},
		{Title: "Second", FeedTitle: "Feed", URL: "javascript:alert(1)"},
	}
	subject, body := compose("ru", articles, 5, "https://pulse.example/")
	mailer := &Mailer{from: mail.Address{Name: "Pulse", Address: "pulse@example.com"}}
	message, err := mail.ReadMessage(strings.NewReader(string(mailer.message("reader@example.com", subject, body, time.Now()))))
	if err != nil {
		t.Fatal(err)
	}
	if decoded, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject")); err != nil || decoded != "Новые статьи в Pulse: 5" {
		t.Fatalf("subject = %q, %v", decoded, err)
	}
	if message.Header.Get("Bcc") != "" || len(message.Header) != 9 {
		t.Fatalf("headers = %v", message.Header)
	}
	text, err := io.ReadAll(quotedprintable.NewReader(message.Body))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.ReplaceAll(string(text), "\r\n", "\n")
	want := "Новые статьи в Pulse: 5\n\nПервая Bcc: victim@example.com . QUIT\nFeed X\nhttps://example.com/1\n\nSecond\nFeed\n\nЕщё непрочитанных статей в Pulse: 3\n\nОткрыть Pulse: https://pulse.example/\n\n"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("body = %q", got)
	}
}

func TestMailerFromEnv(t *testing.T) {
	load := func(values map[string]string) (*Mailer, error) {
		return MailerFromEnv(func(key string) string { return values[key] })
	}
	if mailer, err := load(nil); mailer != nil || err != nil {
		t.Fatalf("without a host: %v, %v", mailer, err)
	}
	mailer, err := load(map[string]string{"SMTP_HOST": "mail.example", "SMTP_FROM": "Pulse <pulse@example.com>", "SMTP_USERNAME": "u", "SMTP_PASSWORD": "p"})
	if err != nil || mailer.security != tlsStartTLS || mailer.port != "587" || mailer.domain() != "example.com" {
		t.Fatalf("mailer = %+v, %v", mailer, err)
	}
	for name, change := range map[string][2]string{
		"no sender": {"SMTP_FROM", ""}, "bad port": {"SMTP_PORT", "x"}, "bad security": {"SMTP_TLS", "ssl"}, "password in clear": {"SMTP_TLS", "none"},
		"no password": {"SMTP_PASSWORD", ""}, "bad address": {"PUBLIC_URL", "pulse.example"},
	} {
		values := map[string]string{"SMTP_HOST": "mail.example", "SMTP_FROM": "pulse@example.com", "SMTP_USERNAME": "u", "SMTP_PASSWORD": "p"}
		values[change[0]] = change[1]
		if _, err := load(values); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
