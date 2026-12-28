package mail

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	gomail "github.com/wneessen/go-mail"

	"example.com/app/internal/settings"
)

type smtpSender struct {
	from           string
	host           string
	port           int
	user, password string
	tlsAtOnce      bool // or else with STARTTLS
	plaintext      bool // no TLS at all
	timeout        time.Duration
	roots          *x509.CertPool // nil for the system's; tests have their own
}

// NewSMTP returns a sender that uses the mail server at address, such as
// smtp://user:password@mail.example.com:587, which must offer STARTTLS, or
// smtps://user:password@mail.example.com:465, which uses TLS from the start. A
// server on this machine is reached with smtp:// and without TLS.
func NewSMTP(address, from string) (Sender, error) {
	if _, err := mail.ParseAddress(from); err != nil {
		return nil, errors.New("the sender is not a valid email address")
	}
	s, ok := parseURL(address)
	if !ok {
		// Without the reason, which could quote the password.
		return nil, errors.New("must look like smtp://user:password@host:587 or smtps://user:password@host:465, " +
			"with special characters in the password percent-encoded")
	}
	s.from, s.timeout = from, settings.MailTimeout
	return s, nil
}

func parseURL(address string) (s *smtpSender, ok bool) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return nil, false
	}
	// A password with an unencoded "/", "?" or "#" ends up in these.
	if u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, false
	}

	s = &smtpSender{host: u.Hostname()}
	switch u.Scheme {
	case "smtp":
		s.port = 587
		// The connection never leaves the machine, and the certificate of a
		// local mail server hardly ever names localhost.
		s.plaintext = isLoopback(s.host)
	case "smtps":
		s.port = 465
		s.tlsAtOnce = true
	default:
		return nil, false
	}
	if u.Port() != "" {
		s.port, err = strconv.Atoi(u.Port())
		if err != nil || s.port < 1 || s.port > 65535 {
			return nil, false
		}
	}
	if u.User != nil {
		s.user = u.User.Username()
		s.password, _ = u.User.Password()
		if s.user == "" || s.password == "" {
			return nil, false
		}
	}
	return s, true
}

func isLoopback(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

func (s *smtpSender) Send(ctx context.Context, m Message) error {
	message, err := s.compose(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	client, err := s.client(ctx)
	if err != nil {
		return err
	}
	err = client.DialAndSendWithContext(ctx, message)
	switch {
	case err == nil || message.IsDelivered():
		// Once the server has accepted the message, trouble with closing the
		// connection must not make the caller send it again.
		return nil
	case ctx.Err() != nil:
		return fmt.Errorf("send mail: %w", ctx.Err())
	default:
		return fmt.Errorf("send mail: %w", err)
	}
}

func (s *smtpSender) compose(m Message) (*gomail.Msg, error) {
	message := gomail.NewMsg(gomail.WithNoDefaultUserAgent())
	if err := message.From(s.from); err != nil {
		return nil, err
	}
	if err := message.To(m.To); err != nil {
		return nil, err
	}
	// The library would take the name of this computer.
	_, domain, _ := strings.Cut(message.GetFrom()[0].Address, "@")
	message.SetMessageIDWithValue(rand.Text() + "@" + domain)
	message.Subject(oneLine(m.Subject))
	// Without these, people who are away would answer with their out-of-office mail.
	message.SetGenHeader("Auto-Submitted", "auto-generated")
	message.SetGenHeader("X-Auto-Response-Suppress", "OOF, AutoReply")
	message.SetBodyString(gomail.TypeTextPlain, m.Text)
	if m.HTML != "" {
		message.AddAlternativeString(gomail.TypeTextHTML, m.HTML)
	}
	return message, nil
}

// client returns a client for one message, whose connection ends with ctx.
func (s *smtpSender) client(ctx context.Context) (*gomail.Client, error) {
	config := &tls.Config{ServerName: s.host, RootCAs: s.roots, MinVersion: tls.VersionTLS12}
	policy := gomail.TLSMandatory // STARTTLS
	if s.tlsAtOnce || s.plaintext {
		policy = gomail.NoTLS
	}
	options := []gomail.Option{
		gomail.WithPort(s.port),
		gomail.WithTimeout(2 * s.timeout), // never reached, because ctx ends first
		gomail.WithTLSConfig(config),
		gomail.WithTLSPolicy(policy),
		gomail.WithDialContextFunc(func(dialCtx context.Context, network, address string) (net.Conn, error) {
			conn, err := new(net.Dialer).DialContext(dialCtx, network, address)
			if err != nil {
				return nil, err
			}
			// go-mail follows a context only until it is connected.
			context.AfterFunc(ctx, func() { conn.Close() })
			if s.tlsAtOnce {
				return tls.Client(conn, config), nil
			}
			return conn, nil
		}),
	}
	if s.user != "" {
		plain, login := gomail.SMTPAuthPlain, gomail.SMTPAuthLogin
		if s.plaintext {
			plain, login = gomail.SMTPAuthPlainNoEnc, gomail.SMTPAuthLoginNoEnc
		}
		options = append(options, gomail.WithUsername(s.user), gomail.WithPassword(s.password),
			gomail.WithOpportunisticSMTPAuth(plain, login,
				gomail.SMTPAuthSCRAMSHA256, gomail.SMTPAuthSCRAMSHA1, gomail.SMTPAuthCramMD5))
	}
	return gomail.NewClient(s.host, options...)
}
