package digest

import (
	"bufio"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSanitizeAddress(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr error
	}{
		{"plain", "user@example.com", "user@example.com", nil},
		{"named", "Alice <alice@example.com>", "alice@example.com", nil},
		{"trims whitespace", "  user@example.com\t", "user@example.com", nil},
		{"empty", "", "", errBadAddress},
		{"newline injection", "user@example.com\r\nBcc: attacker@evil.com", "", errBadHeader},
		{"lf only", "user@example.com\nBcc: x", "", errBadHeader},
		{"cr only", "user@example.com\rBcc: x", "", errBadHeader},
		{"not an address", "definitely not an email", "", errBadAddress},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := sanitizeAddress(c.in)
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("want err %v, got %v", c.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestSanitizeHeader(t *testing.T) {
	if _, err := sanitizeHeader("Ember digest — 5 new articles"); err != nil {
		t.Errorf("clean subject rejected: %v", err)
	}
	if _, err := sanitizeHeader("Evil\r\nBcc: attacker@evil.com"); !errors.Is(err, errBadHeader) {
		t.Errorf("CRLF subject should be rejected, got %v", err)
	}
	if _, err := sanitizeHeader("Evil\nBcc: x"); !errors.Is(err, errBadHeader) {
		t.Errorf("LF in subject should be rejected, got %v", err)
	}
}

func TestSendTestMessage_RejectsInjection(t *testing.T) {
	cfg := SMTPConfig{Host: "smtp.example.com", Port: 587, From: "ember@example.com", StartTLS: true}
	cases := map[string]struct {
		to      string
		appName string
	}{
		"crlf in to":       {"user@example.com\r\nBcc: a@b.com", "Ember"},
		"crlf in app name": {"user@example.com", "Evil\r\nBcc: a@b.com"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := SendTestMessage(cfg, c.to, c.appName)
			if err == nil {
				t.Fatal("expected sanitize error, got nil (would have attempted SMTP)")
			}
			// Must reject before any SMTP dial — sanitizer errors only.
			if !errors.Is(err, errBadHeader) && !errors.Is(err, errBadAddress) {
				t.Errorf("expected sanitizer error, got %v", err)
			}
			if strings.Contains(err.Error(), "dial") || strings.Contains(err.Error(), "connection") {
				t.Errorf("sanitize should reject before network: %v", err)
			}
		})
	}
}

func TestBuildMIME_HeadersAreClean(t *testing.T) {
	// Smoke check: when fed sanitized inputs, the MIME output has no stray
	// CRLF in the headers (CRLFs are only allowed as line terminators).
	msg, err := buildMIME("ember@example.com", "user@example.com", "Subject line", "plain", "<p>html</p>")
	if err != nil {
		t.Fatalf("buildMIME: %v", err)
	}
	headerBlock, _, ok := strings.Cut(string(msg), "\r\n\r\n")
	if !ok {
		t.Fatalf("MIME missing header terminator:\n%s", msg)
	}
	for line := range strings.SplitSeq(headerBlock, "\r\n") {
		// No bare LF or extra CR in any individual header line.
		if strings.ContainsAny(line, "\r\n") {
			t.Errorf("header line contains bare CR/LF: %q", line)
		}
	}
}

// fakeSMTPNoSTARTTLS accepts a connection, greets, answers EHLO without
// advertising STARTTLS, and then just drains. Used to prove send() refuses to
// proceed in plaintext when StartTLS is required (M-7). Returns the listener
// address; the listener closes when the test ends.
func fakeSMTPNoSTARTTLS(t *testing.T) (host string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				br := bufio.NewReader(c)
				_, _ = c.Write([]byte("220 fake ESMTP\r\n"))
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					switch {
					case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"):
						// Advertise a capability, but deliberately NOT STARTTLS.
						_, _ = c.Write([]byte("250-fake greets you\r\n250 SIZE 10240000\r\n"))
					case strings.HasPrefix(line, "QUIT"):
						_, _ = c.Write([]byte("221 bye\r\n"))
						return
					default:
						_, _ = c.Write([]byte("250 ok\r\n"))
					}
				}
			}(conn)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port
}

func TestSend_StartTLSRequiredButNotOffered(t *testing.T) {
	host, port := fakeSMTPNoSTARTTLS(t)
	s := &Sender{SMTP: SMTPConfig{
		Host: host, Port: port, From: "ember@example.com", StartTLS: true,
	}}
	err := s.send("from@example.com", "user@example.com", []byte("test"))
	if err == nil {
		t.Fatal("expected error when STARTTLS required but server doesn't offer it, got nil (plaintext downgrade!)")
	}
	if !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("expected STARTTLS error, got %v", err)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	cases := map[string]bool{
		"localhost":        true,
		"LocalHost":        true,
		"127.0.0.1":        true,
		"127.0.0.53":       true,
		"::1":              true,
		"  localhost":      true,
		"smtp.example.com": false,
		"10.0.0.5":         false,
		"192.168.1.1":      false,
		"":                 false,
	}
	for host, want := range cases {
		if got := isLoopbackHost(host); got != want {
			t.Errorf("isLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestSend_PlainRejectsNonLoopbackHost(t *testing.T) {
	// StartTLS off + a remote host must be refused before any dial, so the
	// SMTP password + body never go out in the clear over the network.
	s := &Sender{SMTP: SMTPConfig{
		Host: "smtp.example.com", Port: 25, From: "ember@example.com",
		Username: "u", Password: "p", StartTLS: false,
	}}
	err := s.send("from@example.com", "user@example.com", []byte("test"))
	if err == nil {
		t.Fatal("expected plain-SMTP-to-remote-host to be rejected, got nil")
	}
	if !strings.Contains(err.Error(), "loopback") {
		t.Errorf("expected loopback guard error, got %v", err)
	}
}

// silentSMTP accepts connections and never says anything — a stalled relay.
func silentSMTP(t *testing.T) (host string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { close(done); _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { <-done; _ = c.Close() }()
		}
	}()
	return "127.0.0.1", ln.Addr().(*net.TCPAddr).Port
}

// A relay that accepts the TCP connection but never greets must not hang
// the digest goroutine or the admin "test SMTP" request: the session has
// a deadline on both the plain and the STARTTLS path.
func TestSend_StalledRelayTimesOut(t *testing.T) {
	orig := smtpSessionTimeout
	smtpSessionTimeout = 200 * time.Millisecond
	t.Cleanup(func() { smtpSessionTimeout = orig })

	host, port := silentSMTP(t)
	for _, startTLS := range []bool{false, true} {
		s := &Sender{SMTP: SMTPConfig{Host: host, Port: port, From: "ember@example.com", StartTLS: startTLS}}
		errc := make(chan error, 1)
		go func() { errc <- s.send("from@example.com", "user@example.com", []byte("test")) }()
		select {
		case err := <-errc:
			var ne net.Error
			if !errors.As(err, &ne) || !ne.Timeout() {
				t.Errorf("StartTLS=%v: err = %v, want a timeout", startTLS, err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("StartTLS=%v: send still blocked on a silent relay after 3s", startTLS)
		}
	}
}

// Plain delivery to a loopback relay still completes a full session.
func TestSend_PlainLoopbackDelivers(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan []string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		var cmds []string
		br := bufio.NewReader(c)
		_, _ = c.Write([]byte("220 fake ESMTP\r\n"))
		inData := false
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				got <- cmds
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if inData {
				if line == "." {
					inData = false
					_, _ = c.Write([]byte("250 queued\r\n"))
				}
				continue
			}
			cmds = append(cmds, line)
			switch {
			case strings.HasPrefix(line, "EHLO"):
				_, _ = c.Write([]byte("250-fake\r\n250 SIZE 10240000\r\n"))
			case line == "DATA":
				inData = true
				_, _ = c.Write([]byte("354 go\r\n"))
			case line == "QUIT":
				_, _ = c.Write([]byte("221 bye\r\n"))
				got <- cmds
				return
			default:
				_, _ = c.Write([]byte("250 ok\r\n"))
			}
		}
	}()
	s := &Sender{SMTP: SMTPConfig{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, From: "ember@example.com"}}
	if err := s.send("from@example.com", "user@example.com", []byte("Subject: x\r\n\r\nhi\r\n")); err != nil {
		t.Fatalf("plain send: %v", err)
	}
	cmds := strings.Join(<-got, "\n")
	for _, want := range []string{"MAIL FROM:<from@example.com>", "RCPT TO:<user@example.com>", "DATA", "QUIT"} {
		if !strings.Contains(cmds, want) {
			t.Errorf("session missing %q; got:\n%s", want, cmds)
		}
	}
}
