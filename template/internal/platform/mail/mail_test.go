package mail

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"
)

const from = "App <app@example.com>"

var hello = Message{To: "ana@example.com", Subject: "Hello", Text: "Hi"}

// newSender returns the sender for a URL with the server's address, trusting the
// server's certificate.
func newSender(t *testing.T, s *smtpServer, scheme string) *smtpSender {
	t.Helper()
	sender, err := NewSMTP(scheme+"://user:p%40ss@"+s.addr, from)
	if err != nil {
		t.Fatal(err)
	}
	smtp := sender.(*smtpSender)
	smtp.roots = s.roots
	return smtp
}

// receive sends m and returns the only message the server got.
func receive(t *testing.T, m Message) (*mail.Message, receivedMail) {
	t.Helper()
	server := startSMTP(t, behaviour{})
	if err := newSender(t, server, "smtp").Send(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	got := server.mails()
	if len(got) != 1 {
		t.Fatalf("the server got %d messages, want 1", len(got))
	}
	parsed, err := mail.ReadMessage(strings.NewReader(got[0].headerBody))
	if err != nil {
		t.Fatalf("%v in %q", err, got[0].headerBody)
	}
	return parsed, got[0]
}

func decodedHeader(t *testing.T, m *mail.Message, name string) string {
	t.Helper()
	if n := len(m.Header[name]); n != 1 {
		t.Fatalf("%d %s headers, want 1", n, name)
	}
	text, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get(name))
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestSMTPDelivers(t *testing.T) {
	subject := "Nova stranka: Špela Žagar Čuk " + strings.Repeat("šđčćž ", 30) + "end"
	m, raw := receive(t, Message{To: "Žan <zan@example.com>", Subject: subject, Text: "Živjo,\n.\nč", HTML: "<p>Živjo</p>"})

	if raw.from != "FROM:<app@example.com>" || raw.to != "TO:<zan@example.com>" || raw.login != "user:p@ss" {
		t.Errorf("envelope = %q, %q, login %q", raw.from, raw.to, raw.login)
	}
	if got := decodedHeader(t, m, "Subject"); got != subject {
		t.Errorf("Subject = %q, want %q", got, subject)
	}
	if got := decodedHeader(t, m, "To"); got != "Žan <zan@example.com>" {
		t.Errorf("To = %q", got)
	}
	if got := decodedHeader(t, m, "From"); got != `"App" <app@example.com>` {
		t.Errorf("From = %q", got)
	}
	if m.Header.Get("Date") == "" || !strings.HasSuffix(m.Header.Get("Message-Id"), "@example.com>") {
		t.Errorf("header = %v, want Date, and Message-ID with the domain of the sender", m.Header)
	}

	if m.Header.Get("Auto-Submitted") != "auto-generated" {
		t.Errorf("header = %v, want no automatic answers", m.Header)
	}

	kind, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatalf("Content-Type = %q, %v", kind, err)
	}
	parts := multipart.NewReader(m.Body, params["boundary"])
	for _, want := range []struct{ kind, content string }{
		{"text/plain; charset=UTF-8", "Živjo,\r\n.\r\nč"},
		{"text/html; charset=UTF-8", "<p>Živjo</p>"},
	} {
		part, err := parts.NextPart() // decodes quoted-printable
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(part)
		if err != nil || string(content) != want.content || part.Header.Get("Content-Type") != want.kind {
			t.Errorf("part = %q %q, %v; want %q %q", part.Header.Get("Content-Type"), content, err, want.kind, want.content)
		}
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Errorf("after two parts: %v, want the end", err)
	}
}

func TestSMTPDeliversTextAlone(t *testing.T) {
	m, _ := receive(t, Message{To: "ana@example.com", Subject: "Hello", Text: "Živjo"})
	content, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if kind := m.Header.Get("Content-Type"); err != nil || kind != "text/plain; charset=UTF-8" || strings.TrimSpace(string(content)) != "Živjo" {
		t.Errorf("message = %q %q, %v; want only the text", kind, content, err)
	}
}

func TestSubjectLineBreaks(t *testing.T) {
	const want = "New customer: Ana Bcc: x@example.com"
	for _, lineBreak := range []string{"\r\n", "\n", "\r"} {
		attack := Message{To: "ana@example.com", Subject: "New customer: Ana" + lineBreak + "Bcc: x@example.com", Text: "Hi"}
		m, _ := receive(t, attack)
		if m.Header.Get("Bcc") != "" {
			t.Errorf("%q added a header: %v", lineBreak, m.Header)
		}
		if got := decodedHeader(t, m, "Subject"); got != want {
			t.Errorf("Subject = %q, want %q", got, want)
		}

		var console bytes.Buffer
		if err := NewConsole(&console).Send(t.Context(), attack); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(console.String(), "Subject: "+want+"\n") {
			t.Errorf("console = %q, want the subject on one line", console.String())
		}
	}
}

func TestBadRecipient(t *testing.T) {
	server := startSMTP(t, behaviour{})
	for _, to := range []string{"", "ana", "ana@example.com, x@example.com", "ana@example.com\r\nBcc: x@example.com"} {
		if err := newSender(t, server, "smtp").Send(t.Context(), Message{To: to, Subject: "Hello", Text: "Hi"}); err == nil {
			t.Errorf("sent to %q", to)
		}
	}
	if got := server.mails(); len(got) != 0 {
		t.Errorf("the server got %+v", got)
	}
}

func TestSMTPEncrypts(t *testing.T) {
	for name, c := range map[string]struct {
		scheme    string
		behaviour behaviour
	}{
		"STARTTLS":           {"smtp", behaviour{}},
		"TLS from the start": {"smtps", behaviour{tlsAtOnce: true}},
	} {
		t.Run(name, func(t *testing.T) {
			server := startSMTP(t, c.behaviour)
			sender := newSender(t, server, c.scheme)
			sender.plaintext = false // as for a server that is not on this machine
			if err := sender.Send(t.Context(), hello); err != nil {
				t.Fatal(err)
			}
			if got := server.mails(); len(got) != 1 || !got[0].encrypted || got[0].login != "user:p@ss" {
				t.Errorf("the server got %+v, want one encrypted message", got)
			}

			sender.roots = nil // the system's, which do not know the server
			if err := sender.Send(t.Context(), hello); err == nil {
				t.Error("sent to a server with an unknown certificate")
			}
			if got := server.mails(); len(got) != 1 {
				t.Errorf("the server got %d messages, want no second one", len(got))
			}
		})
	}
}

func TestSMTPRefusesToSendInTheClear(t *testing.T) {
	server := startSMTP(t, behaviour{noStartTLS: true})
	sender := newSender(t, server, "smtp")
	sender.plaintext = false
	if err := sender.Send(t.Context(), hello); err == nil {
		t.Error("sent without encryption")
	}
	if server.saw("AUTH") || server.saw("MAIL") {
		t.Error("the password or the message left unencrypted")
	}
}

func TestSMTPGivesUpOnASilentServer(t *testing.T) {
	for _, silentAt := range []string{"connect", "EHLO", "DATA"} {
		t.Run(silentAt, func(t *testing.T) {
			sender := newSender(t, startSMTP(t, behaviour{silentAt: silentAt}), "smtp")

			sender.timeout = 100 * time.Millisecond
			start := time.Now()
			if err := sender.Send(t.Context(), hello); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Send = %v, want the time limit", err)
			}

			// The jobs stop while a message is on its way.
			sender.timeout = time.Minute
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(100*time.Millisecond, cancel)
			if err := sender.Send(ctx, hello); !errors.Is(err, context.Canceled) {
				t.Errorf("Send = %v, want canceled", err)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("both took %v", took)
			}
		})
	}
}

// An error would make the job send the message again.
func TestAcceptedMessageIsSent(t *testing.T) {
	for _, command := range []string{"RSET", "QUIT"} {
		server := startSMTP(t, behaviour{hangUpAt: command})
		if err := newSender(t, server, "smtp").Send(t.Context(), hello); err != nil {
			t.Errorf("the server left at %s: %v", command, err)
		}
		if got := server.mails(); len(got) != 1 {
			t.Errorf("the server got %d messages, want 1", len(got))
		}
	}
}

func TestSMTPURL(t *testing.T) {
	needsSMTP(t)
	for url, want := range map[string]smtpSender{
		"smtp://user:p%40ss@mail.example.com:2525": {host: "mail.example.com", port: 2525, user: "user", password: "p@ss"},
		"smtp://mail.example.com":                  {host: "mail.example.com", port: 587},
		"smtps://mail.example.com":                 {host: "mail.example.com", port: 465, tlsAtOnce: true},
		"smtps://127.0.0.1":                        {host: "127.0.0.1", port: 465, tlsAtOnce: true},
		"smtp://localhost:25":                      {host: "localhost", port: 25, plaintext: true},
		"smtp://127.0.0.1:25":                      {host: "127.0.0.1", port: 25, plaintext: true},
		"smtp://[::1]:25":                          {host: "::1", port: 25, plaintext: true},
		"smtp://localhost.example.com:25":          {host: "localhost.example.com", port: 25},
	} {
		sender, err := NewSMTP(url, from)
		if err != nil {
			t.Errorf("%s: %v", url, err)
			continue
		}
		got := *sender.(*smtpSender)
		got.from, got.timeout = "", 0
		if got != want {
			t.Errorf("%s = %+v, want %+v", url, got, want)
		}
	}
}

func TestMalformedSMTPURL(t *testing.T) {
	needsSMTP(t)
	for _, url := range []string{
		"", "secret", "mail.example.com:587", "http://user:secret@mail.example.com",
		"smtp://", "smtp://:587", "smtp://user:secret@", "smtp://user:secret@mail.example.com:port",
		"smtp://user:secret@mail.example.com:0", "smtp://user:secret@mail.example.com:70000",
		"smtp://user:sec%ret@mail.example.com", "smtp://user:123/secret@mail.example.com",
		"smtp://user:1?secret@mail.example.com", "smtp://user:1#secret@mail.example.com",
		"smtp://user@mail.example.com", "smtp://:secret@mail.example.com", "smtp:user:secret@mail.example.com",
	} {
		_, err := NewSMTP(url, from)
		if err == nil {
			t.Errorf("%q was accepted", url)
			continue
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "mail.example.com") {
			t.Errorf("%q: the error shows the value: %v", url, err)
		}
	}
	if _, err := NewSMTP("smtp://mail.example.com", "nobody"); err == nil {
		t.Error("a sender that is not an address was accepted")
	}
}

func TestConsole(t *testing.T) {
	var out bytes.Buffer
	err := NewConsole(&out).Send(t.Context(), Message{To: "ana@example.com", Subject: "Živjo", Text: "One\nTwo\n", HTML: "<p>One</p>"})
	if want := "\n--- mail ---\nTo: ana@example.com\nSubject: Živjo\n\nOne\nTwo\n--- end of mail ---\n\n"; err != nil || out.String() != want {
		t.Errorf("console = %q, %v; want %q", out.String(), err, want)
	}
}
