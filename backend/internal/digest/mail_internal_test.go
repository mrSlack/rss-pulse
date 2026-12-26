package digest

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
)

// serveEncryptedMail accepts one message over TLS from a client that signs in, and
// reports the conversation after encryption started.
func serveEncryptedMail(listener net.Listener, config *tls.Config, implicit bool, result chan<- string) {
	connection, err := listener.Accept()
	if err != nil {
		result <- err.Error()
		return
	}
	defer connection.Close()
	if implicit {
		connection = tls.Server(connection, config)
	}
	reader := bufio.NewReader(connection)
	reply := func(line string) { _, _ = io.WriteString(connection, line+"\r\n") }
	reply("220 test")
	encrypted, conversation := implicit, ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			result <- conversation + "closed"
			return
		}
		if encrypted {
			conversation += line
		}
		switch command, _, _ := strings.Cut(strings.TrimSpace(line), " "); command {
		case "EHLO":
			if encrypted {
				reply("250-test\r\n250 AUTH PLAIN")
			} else {
				reply("250-test\r\n250 STARTTLS")
			}
		case "STARTTLS":
			reply("220 go")
			connection = tls.Server(connection, config)
			reader = bufio.NewReader(connection)
			encrypted = true
		case "AUTH":
			reply("235 ok")
		case "DATA":
			reply("354 go")
			for line != ".\r\n" {
				if line, err = reader.ReadString('\n'); err != nil {
					result <- err.Error()
					return
				}
				conversation += line
			}
			reply("250 ok")
		case "QUIT":
			reply("221 bye")
			result <- conversation
			return
		default:
			reply("250 ok")
		}
	}
}

func TestSendSignsInOverEncryptedConnections(t *testing.T) {
	certificates := httptest.NewTLSServer(nil)
	defer certificates.Close()
	trusted := x509.NewCertPool()
	trusted.AddCert(certificates.Certificate())
	config := &tls.Config{Certificates: certificates.TLS.Certificates}
	for _, security := range []string{tlsStartTLS, tlsImplicit} {
		for _, trust := range []bool{true, false} {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			result := make(chan string, 1)
			go serveEncryptedMail(listener, config, security == tlsImplicit, result)
			host, port, _ := net.SplitHostPort(listener.Addr().String())
			mailer := &Mailer{host: host, port: port, security: security, username: "user", password: "secret", from: mail.Address{Address: "pulse@example.com"}}
			if trust {
				mailer.rootCAs = trusted
			}
			err = mailer.Send(context.Background(), "reader@example.com", "Subject", "Hello")
			conversation := <-result
			_ = listener.Close()
			credentials := base64.StdEncoding.EncodeToString([]byte("\x00user\x00secret"))
			if trust && (err != nil || !strings.Contains(conversation, "AUTH PLAIN "+credentials) || !strings.Contains(conversation, "Hello")) {
				t.Errorf("%s: error %v, conversation %q", security, err, conversation)
			}
			if !trust && (err == nil || strings.Contains(conversation, "AUTH")) {
				t.Errorf("%s with an unknown certificate: error %v, conversation %q", security, err, conversation)
			}
		}
	}
}
