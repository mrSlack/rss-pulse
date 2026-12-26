// Package digest sends users who asked for it an e-mail with their new unread articles.
package digest

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/pulse-reader/app/internal/store"
)

const (
	maxArticles     = 20
	defaultInterval = time.Minute
)

type texts struct{ subject, more, open, footer string }

var languages = map[string]texts{
	"en": {"New articles in Pulse", "More unread articles in Pulse", "Open Pulse", "You receive this summary because you turned it on in Pulse. You can turn it off in your profile."},
	"de": {"Neue Artikel in Pulse", "Weitere ungelesene Artikel in Pulse", "Pulse öffnen", "Sie erhalten diese Übersicht, weil Sie sie in Pulse eingeschaltet haben. In Ihrem Profil können Sie sie ausschalten."},
	"ru": {"Новые статьи в Pulse", "Ещё непрочитанных статей в Pulse", "Открыть Pulse", "Вы получаете эту сводку, потому что включили её в Pulse. Отключить её можно в профиле."},
}

// SupportsLanguage reports whether digests can be written in a language.
func SupportsLanguage(code string) bool {
	_, ok := languages[code]
	return ok
}

// LoadZone returns a time zone by its IANA name.
func LoadZone(name string) (*time.Location, bool) {
	if name == "" || name == "Local" || len(name) > 64 {
		return nil, false
	}
	zone, err := time.LoadLocation(name)
	return zone, err == nil
}

// Next returns the first time after now at which a digest is due: every day, or every
// Monday, at the chosen hour in the user's time zone.
func Next(settings store.DigestSettings, now time.Time) time.Time {
	zone, ok := LoadZone(settings.TimeZone)
	if !ok {
		zone = time.UTC
	}
	local := now.In(zone)
	for day := 0; ; day++ {
		next := time.Date(local.Year(), local.Month(), local.Day()+day, settings.Hour, 0, 0, 0, zone)
		if next.After(now) && (settings.Frequency != store.DigestWeekly || next.Weekday() == time.Monday) {
			return next
		}
	}
}

type Repository interface {
	ClaimDueDigest(ctx context.Context, now time.Time, next func(store.DigestSettings) time.Time) (store.DueDigest, bool, error)
	DigestArticles(ctx context.Context, digest store.DueDigest, limit int) ([]store.DigestArticle, int, error)
	CompleteDigest(ctx context.Context, digest store.DueDigest) error
	RetryDigest(ctx context.Context, digest store.DueDigest, now time.Time) error
}

// Job sends the digests that are due.
type Job struct {
	Repository Repository
	Mailer     *Mailer
	Logger     *slog.Logger
}

// Start checks for due digests every minute. The returned channel is closed once the job
// has stopped after ctx is cancelled.
func (j Job) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(defaultInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				j.RunOnce(ctx, time.Now())
			}
		}
	}()
	return done
}

// RunOnce sends every digest that is due at now.
func (j Job) RunOnce(ctx context.Context, now time.Time) {
	for ctx.Err() == nil {
		digest, found, err := j.Repository.ClaimDueDigest(ctx, now, func(settings store.DigestSettings) time.Time { return Next(settings, now) })
		if err != nil {
			j.Logger.Error("digest: due digests could not be read", slog.String("error", err.Error()))
			return
		}
		if !found {
			return
		}
		if err := j.send(ctx, digest); err != nil {
			// Mail servers repeat the address in their replies; it does not belong in logs.
			reason := strings.ReplaceAll(err.Error(), digest.Email, "<recipient>")
			j.Logger.Warn("digest: not sent", slog.Int64("user_id", digest.UserID), slog.String("error", reason))
			// Also when the API is shutting down, so the digest is not lost.
			retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			if err := j.Repository.RetryDigest(retryCtx, digest, now); err != nil {
				j.Logger.Error("digest: retry could not be scheduled", slog.Int64("user_id", digest.UserID), slog.String("error", err.Error()))
			}
			cancel()
		}
	}
}

func (j Job) send(ctx context.Context, digest store.DueDigest) error {
	articles, total, err := j.Repository.DigestArticles(ctx, digest, maxArticles)
	if err != nil {
		return err
	}
	if total > 0 {
		subject, body := compose(digest.Language, articles, total, j.Mailer.PublicURL)
		if err := j.Mailer.Send(ctx, digest.Email, subject, body); err != nil {
			return err
		}
		j.Logger.Info("digest: sent", slog.Int64("user_id", digest.UserID), slog.Int("articles", total))
	}
	// The message is out: record it even when the API is shutting down.
	completeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := j.Repository.CompleteDigest(completeCtx, digest); err != nil {
		j.Logger.Error("digest: completion could not be recorded; the next one may repeat articles", slog.Int64("user_id", digest.UserID), slog.String("error", err.Error()))
	}
	return nil
}

// compose writes the message. Titles and addresses come from feeds, so they are reduced
// to one line each of plain text.
func compose(language string, articles []store.DigestArticle, total int, publicURL string) (subject, body string) {
	text, ok := languages[language]
	if !ok {
		text = languages["en"]
	}
	subject = text.subject + ": " + strconv.Itoa(total)
	var message strings.Builder
	message.WriteString(subject + "\n\n")
	for _, article := range articles {
		message.WriteString(oneLine(article.Title, 200) + "\n" + oneLine(article.FeedTitle, 100) + "\n")
		if strings.HasPrefix(article.URL, "http://") || strings.HasPrefix(article.URL, "https://") {
			message.WriteString(oneLine(article.URL, 2000) + "\n")
		}
		message.WriteString("\n")
	}
	if total > len(articles) {
		message.WriteString(text.more + ": " + strconv.Itoa(total-len(articles)) + "\n\n")
	}
	if publicURL != "" {
		message.WriteString(text.open + ": " + publicURL + "\n\n")
	}
	message.WriteString(text.footer + "\n")
	return subject, message.String()
}

// oneLine replaces line breaks and control characters by spaces and limits the length.
func oneLine(value string, limit int) string {
	value = strings.Join(strings.FieldsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return value
}
