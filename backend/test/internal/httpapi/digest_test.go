package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pulse-reader/app/internal/digest"
	"github.com/pulse-reader/app/internal/httpapi"
	"github.com/pulse-reader/app/internal/store"
	"github.com/pulse-reader/app/internal/syncer"
)

// mailServer is a minimal SMTP server that keeps the messages it accepts.
type mailServer struct {
	listener net.Listener
	mu       sync.Mutex
	messages []string
	refuse   bool
}

func startMailServer(t *testing.T) *mailServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &mailServer{listener: listener}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(connection)
		}
	}()
	return server
}

func (s *mailServer) serve(connection net.Conn) {
	defer connection.Close()
	reader := bufio.NewReader(connection)
	reply := func(line string) { _, _ = io.WriteString(connection, line+"\r\n") }
	reply("220 test")
	envelope := ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		switch command := strings.ToUpper(strings.TrimSpace(line)); {
		case strings.HasPrefix(command, "RCPT"):
			s.mu.Lock()
			refuse := s.refuse
			s.mu.Unlock()
			if refuse {
				reply("550 no such user " + strings.TrimSpace(line))
				continue
			}
			envelope = strings.TrimSpace(line) + "\n"
			reply("250 ok")
		case command == "DATA":
			reply("354 go")
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				envelope += line
			}
			s.mu.Lock()
			s.messages = append(s.messages, envelope)
			s.mu.Unlock()
			reply("250 ok")
		case command == "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

func (s *mailServer) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.messages...)
}

func (s *mailServer) mailer(t *testing.T, security string) *digest.Mailer {
	t.Helper()
	host, port, _ := net.SplitHostPort(s.listener.Addr().String())
	values := map[string]string{"SMTP_HOST": host, "SMTP_PORT": port, "SMTP_TLS": security, "SMTP_FROM": "Pulse <pulse@example.com>"}
	mailer, err := digest.MailerFromEnv(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	return mailer
}

func TestDigestReportsNewUnreadArticlesOnce(t *testing.T) {
	pool, _, readerID := isolatedAPIDatabase(t)
	ctx := context.Background()
	repository := store.New(pool)
	handler := httpapi.New(repository, syncer.NewControl(), false, httpapi.WithDigest())
	reader := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	if response := authenticatedRequest(t, handler, http.MethodPut, "/api/digest", `{"frequency":"daily","hour":7,"timeZone":"Europe/Berlin","language":"de"}`, reader); response.Code != http.StatusOK {
		t.Fatalf("save = %d %s", response.Code, response.Body.String())
	}
	if _, err := repository.CreateRule(ctx, readerID, "article 3", store.RuleHide, nil); err != nil {
		t.Fatal(err)
	}
	greaderFixture(t, pool, repository, readerID, 4)
	if _, err := pool.Exec(ctx, `INSERT INTO user_article_states (user_id,article_id,is_read) SELECT $1,id,TRUE FROM articles WHERE title='Article 4'`, readerID); err != nil {
		t.Fatal(err)
	}

	server := startMailServer(t)
	var logs bytes.Buffer
	job := digest.Job{Repository: repository, Mailer: server.mailer(t, "none"), Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	job.RunOnce(ctx, time.Now())
	if messages := server.received(); len(messages) != 0 {
		t.Fatalf("sent before the chosen time: %v", messages)
	}

	// The next day. A refused message is tried again after half an hour, not at once.
	due := time.Now().Add(25 * time.Hour)
	server.refuse = true
	job.RunOnce(ctx, due)
	if !strings.Contains(logs.String(), "550") || strings.Contains(logs.String(), "reader@example.com") {
		t.Fatalf("log = %s", logs.String())
	}
	server.mu.Lock()
	server.refuse = false
	server.mu.Unlock()
	job.RunOnce(ctx, due.Add(time.Minute))
	if messages := server.received(); len(messages) != 0 {
		t.Fatalf("retried at once: %v", messages)
	}
	job.RunOnce(ctx, due.Add(31*time.Minute))
	messages := server.received()
	if len(messages) != 1 || !strings.Contains(messages[0], "<reader@example.com>") || !strings.Contains(messages[0], "Neue Artikel in Pulse: 2") ||
		!strings.Contains(messages[0], "Article 1") || !strings.Contains(messages[0], "Article 2") || strings.Contains(messages[0], "Article 3") || strings.Contains(messages[0], "Article 4") {
		t.Fatalf("messages = %v", messages)
	}
	// Nothing new: no message, also not on the following day.
	job.RunOnce(ctx, due.Add(32*time.Minute))
	job.RunOnce(ctx, due.Add(49*time.Hour))
	if messages := server.received(); len(messages) != 1 {
		t.Fatalf("%d messages, want 1", len(messages))
	}

	// Disabled accounts and accounts that turned the digest off get none.
	if _, err := pool.Exec(ctx, `UPDATE digest_settings SET covered_until='2020-01-01', next_at='2020-01-01'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET disabled_at=NOW() WHERE id=$1`, readerID); err != nil {
		t.Fatal(err)
	}
	job.RunOnce(ctx, due)
	if _, err := pool.Exec(ctx, `UPDATE users SET disabled_at=NULL WHERE id=$1`, readerID); err != nil {
		t.Fatal(err)
	}
	if response := authenticatedRequest(t, handler, http.MethodPut, "/api/digest", `{"frequency":"off","hour":7,"timeZone":"UTC","language":"en"}`, reader); response.Code != http.StatusOK {
		t.Fatalf("off = %d %s", response.Code, response.Body.String())
	}
	job.RunOnce(ctx, due)
	if messages := server.received(); len(messages) != 1 {
		t.Fatalf("%d messages, want 1", len(messages))
	}
}

func TestDigestIsClaimedByOneInstance(t *testing.T) {
	pool, _, readerID := isolatedAPIDatabase(t)
	ctx := context.Background()
	repository := store.New(pool)
	settings := store.DigestSettings{Frequency: store.DigestDaily, Hour: 7, TimeZone: "UTC", Language: "en"}
	now := time.Now()
	if err := repository.SaveDigestSettings(ctx, readerID, settings, now, now); err != nil {
		t.Fatal(err)
	}
	greaderFixture(t, pool, repository, readerID, 2)
	server := startMailServer(t)
	job := digest.Job{Repository: repository, Mailer: server.mailer(t, "none"), Logger: slog.New(slog.DiscardHandler)}
	var wait sync.WaitGroup
	for range 8 {
		wait.Go(func() { job.RunOnce(ctx, now.Add(10*time.Minute)) })
	}
	wait.Wait()
	if messages := server.received(); len(messages) != 1 {
		t.Fatalf("%d messages, want 1", len(messages))
	}
}

func TestMailIsNotSentWithoutEncryption(t *testing.T) {
	server := startMailServer(t)
	if err := server.mailer(t, "starttls").Send(context.Background(), "reader@example.com", "Subject", "Body"); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("error = %v", err)
	}
	if messages := server.received(); len(messages) != 0 {
		t.Fatalf("messages = %v", messages)
	}
}

func TestDigestSettingsAreValidated(t *testing.T) {
	pool, _, _ := isolatedAPIDatabase(t)
	repository := store.New(pool)
	handler := httpapi.New(repository, syncer.NewControl(), false, httpapi.WithDigest())
	reader := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	for body, code := range map[string]string{
		`{"frequency":"hourly","hour":7,"timeZone":"UTC","language":"en"}`:  "digest.frequency_invalid",
		`{"frequency":"daily","hour":24,"timeZone":"UTC","language":"en"}`:  "digest.hour_invalid",
		`{"frequency":"daily","hour":7,"timeZone":"Local","language":"en"}`: "digest.time_zone_invalid",
		`{"frequency":"daily","hour":7,"timeZone":"UTC","language":"fr"}`:   "digest.language_invalid",
	} {
		assertErrorCode(t, authenticatedRequest(t, handler, http.MethodPut, "/api/digest", body, reader), http.StatusBadRequest, code)
	}
	without := httpapi.New(repository, syncer.NewControl(), false)
	for _, handler := range []http.Handler{handler, without} {
		if response := authenticatedRequest(t, handler, http.MethodPut, "/api/digest", `{"frequency":"off","hour":7,"timeZone":"Mars/Base","language":"xx"}`, reader); response.Code != http.StatusOK {
			t.Fatalf("turning the digest off = %d %s", response.Code, response.Body.String())
		}
	}
	assertErrorCode(t, authenticatedRequest(t, without, http.MethodPut, "/api/digest", `{"frequency":"daily","hour":7,"timeZone":"UTC","language":"en"}`, reader), http.StatusConflict, "digest.unavailable")
	if response := authenticatedRequest(t, without, http.MethodGet, "/api/digest", "", reader); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"available":false,"frequency":"off"`) {
		t.Fatalf("settings = %d %s", response.Code, response.Body.String())
	}
}
