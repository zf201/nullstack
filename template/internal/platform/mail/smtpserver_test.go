package mail

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"example.com/app/internal/settings"
)

// smtpServer is a mail server on a loopback port that keeps what it receives.
type smtpServer struct {
	behaviour
	addr        string
	certificate tls.Certificate
	roots       *x509.CertPool // what a client must trust to accept the certificate

	mu       sync.Mutex
	received []receivedMail
	commands []string
}

// behaviour is how a server differs from a normal one with STARTTLS.
type behaviour struct {
	noStartTLS bool
	tlsAtOnce  bool
	silentAt   string // the command that is never answered; "connect" for the greeting
	hangUpAt   string // the command at which the connection ends
}

type receivedMail struct {
	encrypted  bool
	login      string // user:password
	from, to   string
	headerBody string
}

// needsSMTP skips a test in an app that sends its mail another way.
func needsSMTP(t *testing.T) {
	t.Helper()
	if !settings.UsesSMTP {
		t.Skip("settings.UsesSMTP is false")
	}
}

func startSMTP(t *testing.T, b behaviour) *smtpServer {
	t.Helper()
	needsSMTP(t)
	web := httptest.NewTLSServer(nil) // only for its certificate, which names 127.0.0.1
	s := &smtpServer{behaviour: b, certificate: web.TLS.Certificates[0], roots: x509.NewCertPool()}
	s.roots.AddCert(web.Certificate())
	web.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.addr = listener.Addr().String()
	var open sync.WaitGroup
	open.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
			open.Go(func() {
				defer conn.Close()
				s.talk(conn)
			})
		}
	})
	t.Cleanup(func() {
		listener.Close()
		open.Wait()
	})
	return s
}

func (s *smtpServer) talk(conn net.Conn) {
	encrypted := false
	encrypt := func() {
		conn = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{s.certificate}})
		encrypted = true
	}
	if s.tlsAtOnce {
		encrypt()
	}
	in := bufio.NewReader(conn)
	say := func(line string) { io.WriteString(conn, line+"\r\n") }

	if s.silentAt == "connect" {
		io.Copy(io.Discard, conn)
		return
	}
	say("220 test")
	var mail receivedMail
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		verb, argument, _ := strings.Cut(line, " ")
		s.mu.Lock()
		s.commands = append(s.commands, verb)
		s.mu.Unlock()
		switch verb {
		case s.silentAt:
			io.Copy(io.Discard, conn)
			return
		case s.hangUpAt:
			return
		}
		switch verb {
		case "EHLO":
			say("250-test")
			if !encrypted && !s.noStartTLS {
				say("250-STARTTLS")
			}
			say("250 AUTH LOGIN PLAIN")
		case "STARTTLS":
			say("220 go")
			encrypt()
			in = bufio.NewReader(conn)
		case "AUTH":
			_, encoded, _ := strings.Cut(argument, " ")
			decoded, _ := base64.StdEncoding.DecodeString(encoded)
			mail.login = strings.ReplaceAll(strings.TrimPrefix(string(decoded), "\x00"), "\x00", ":")
			say("235 welcome")
		case "MAIL":
			mail.from = argument
			say("250 ok")
		case "RCPT":
			mail.to = argument
			say("250 ok")
		case "DATA":
			say("354 go")
			var content strings.Builder
			for {
				line, err := in.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				content.WriteString(strings.TrimPrefix(line, "."))
			}
			mail.encrypted, mail.headerBody = encrypted, content.String()
			s.mu.Lock()
			s.received = append(s.received, mail)
			s.mu.Unlock()
			say("250 accepted")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (s *smtpServer) mails() []receivedMail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.received
}

func (s *smtpServer) saw(command string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.commands, command)
}
