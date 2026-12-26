package digest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	tlsStartTLS = "starttls"
	tlsImplicit = "tls"
	tlsNone     = "none"

	sendTimeout = 30 * time.Second
)

// Mailer sends plain-text messages through one SMTP server.
type Mailer struct {
	host, port, security string
	username, password   string
	from                 mail.Address
	// PublicURL is the address of Pulse named in messages; empty leaves it out.
	PublicURL string
	// rootCAs replaces the system's certificate authorities in tests.
	rootCAs *x509.CertPool
}

// MailerFromEnv reads the SMTP_* variables and PUBLIC_URL. Without SMTP_HOST it returns
// nil: the digest is not available. Invalid values return an error so startup can fail.
func MailerFromEnv(getenv func(string) string) (*Mailer, error) {
	value := func(key string) string { return strings.TrimSpace(getenv(key)) }
	m := &Mailer{host: value("SMTP_HOST"), port: value("SMTP_PORT"), security: strings.ToLower(value("SMTP_TLS")), username: value("SMTP_USERNAME"), password: getenv("SMTP_PASSWORD")}
	if m.host == "" {
		return nil, nil
	}
	if m.security == "" {
		m.security = tlsStartTLS
	}
	defaultPort, known := map[string]string{tlsStartTLS: "587", tlsImplicit: "465", tlsNone: "25"}[m.security]
	if !known {
		return nil, errors.New("SMTP_TLS must be starttls, tls, or none")
	}
	if m.port == "" {
		m.port = defaultPort
	}
	if port, err := strconv.Atoi(m.port); err != nil || port < 1 || port > 65535 {
		return nil, errors.New("SMTP_PORT must be a port number")
	}
	if (m.username == "") != (m.password == "") {
		return nil, errors.New("SMTP_USERNAME and SMTP_PASSWORD must be set together")
	}
	if m.username != "" && m.security == tlsNone {
		return nil, errors.New("SMTP_TLS=none cannot be combined with SMTP_USERNAME: the password would be sent unencrypted")
	}
	from, err := mail.ParseAddress(value("SMTP_FROM"))
	if err != nil {
		return nil, errors.New("SMTP_FROM must be an e-mail address, for example Pulse <pulse@example.com>")
	}
	m.from = *from
	if raw := value("PUBLIC_URL"); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, errors.New("PUBLIC_URL must be a complete http or https address")
		}
		m.PublicURL = parsed.String()
	}
	return m, nil
}

// Send delivers one message to the SMTP server. An error means the server did not
// accept the message.
func (m *Mailer) Send(ctx context.Context, to, subject, body string) error {
	recipient, err := mail.ParseAddress(to)
	if err != nil {
		return errors.New("the recipient address is invalid")
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(m.host, m.port))
	if err != nil {
		return err
	}
	defer connection.Close()
	deadline, _ := ctx.Deadline()
	if err := connection.SetDeadline(deadline); err != nil {
		return err
	}
	// Ends a hanging conversation when the API shuts down.
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	config := &tls.Config{ServerName: m.host, RootCAs: m.rootCAs, MinVersion: tls.VersionTLS12}
	if m.security == tlsImplicit {
		connection = tls.Client(connection, config)
	}
	client, err := smtp.NewClient(connection, m.host)
	if err != nil {
		return err
	}
	if err := client.Hello(m.domain()); err != nil {
		return err
	}
	if m.security == tlsStartTLS {
		// Fails when the server does not offer STARTTLS; nothing is sent unencrypted.
		if err := client.StartTLS(config); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if m.username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.username, m.password, m.host)); err != nil {
			return err
		}
	}
	if err := client.Mail(m.from.Address); err != nil {
		return err
	}
	if err := client.Rcpt(recipient.Address); err != nil {
		return err
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := writer.Write(m.message(recipient.Address, subject, body, time.Now())); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	_ = client.Quit() // the message has been accepted
	return nil
}

func (m *Mailer) domain() string {
	return m.from.Address[strings.LastIndex(m.from.Address, "@")+1:]
}

func (m *Mailer) message(to, subject, body string, now time.Time) []byte {
	var message bytes.Buffer
	for _, header := range [][2]string{
		{"From", m.from.String()},
		{"To", (&mail.Address{Address: to}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", oneLine(subject, 200))},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + rand.Text() + "@" + m.domain() + ">"},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		message.WriteString(header[0] + ": " + header[1] + "\r\n")
	}
	message.WriteString("\r\n")
	encoder := quotedprintable.NewWriter(&message)
	_, _ = encoder.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n")))
	_ = encoder.Close()
	return message.Bytes()
}
