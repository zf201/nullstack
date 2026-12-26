package setup

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"strings"
	"time"
)

// answer is what the address of the app says to a visitor.
type answer struct {
	status   int
	body     string
	location string
}

func (s *Setup) get(ctx context.Context, path string) (a answer, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// The query keeps caches out of it.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Target.Address+path+"?null="+token(), nil)
	if err != nil {
		return a, err
	}
	res, err := s.HTTP.Do(req)
	if err != nil {
		return a, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return answer{res.StatusCode, string(body), res.Header.Get("Location")}, err
}

func token() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// unreachable explains why the address does not answer at all.
func (s *Setup) unreachable(err error) error {
	where := s.Target.Address
	switch {
	case isA[*net.DNSError](err):
		return fmt.Errorf("%s has no address in the DNS yet: point the domain to the server, and run null setup again", where)
	case isA[*tls.CertificateVerificationError](err), isA[x509.UnknownAuthorityError](err), isA[x509.HostnameError](err):
		return fmt.Errorf("%s has no valid certificate: switch on HTTPS for the domain in the control panel of the host, and run null setup again", where)
	}
	return fmt.Errorf("%s does not answer: %w", where, err)
}

func isA[E error](err error) bool {
	_, ok := errors.AsType[E](err)
	return ok
}

// tryContent is an .htaccess that needs all that the real one needs. /ask shows that it is
// read, and /app that requests are passed on: nothing listens at port 1, so the answer is
// the page for that error.
const tryContent = `DirectoryIndex disabled
RewriteEngine On
RewriteRule ^ask$ /.well-known/@TOKEN@/plain.txt [L]
RewriteRule ^app$ http://127.0.0.1:1/ [P,L]
RequestHeader unset X-Forwarded-For
RequestHeader set X-Proxy-Secret "none"
ErrorDocument 500 "@TOKEN@"
ErrorDocument 502 "@TOKEN@"
ErrorDocument 503 "@TOKEN@"
`

// connect finds out how the web server can read .htaccess and the neighbours cannot, and
// then puts the app in the place of what visitors see. Everything is tried in a folder of
// its own first, so a server on which it does not work keeps its site as it is.
func (s *Setup) connect(ctx context.Context) (string, error) {
	name := "null-" + token()
	if _, err := s.Account.call(ctx, "try_begin", name); err != nil {
		return "", err
	}
	was := "" // the mode of the web folder, if a try has changed it
	defer func() {
		// Also after Ctrl+C.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_, _ = s.Account.call(ctx, "try_end", name, was)
	}()
	plain, err := s.get(ctx, "/.well-known/"+name+"/plain.txt")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", s.unreachable(err)
	}
	if strings.TrimSpace(plain.body) != name {
		return "", s.wrongFolder(plain)
	}

	var last answer
	for _, way := range s.ways {
		f, err := s.Account.call(ctx, "try_way", name, way.file, way.group, way.folder, strings.ReplaceAll(tryContent, "@TOKEN@", name))
		if f.one("was") != "" {
			was = f.one("was")
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			continue // this account may not set the group, for example
		}
		if last, err = s.get(ctx, "/.well-known/"+name+"/ask"); err != nil {
			return "", s.unreachable(err)
		}
		if last.status != http.StatusOK || strings.TrimSpace(last.body) != name {
			if way.folder != "-" && was != "" {
				if _, err := s.Account.call(ctx, "try_end", name, was); err != nil {
					return "", err
				}
				was = ""
			}
			continue
		}
		passed, err := s.get(ctx, "/.well-known/"+name+"/app")
		if err != nil {
			return "", s.unreachable(err)
		}
		if passed.status != http.StatusBadGateway && passed.status != http.StatusServiceUnavailable {
			return "", fmt.Errorf("the web server does not pass requests on to a program (it answers %d): ask the host for mod_proxy and mod_proxy_http in .htaccess", passed.status)
		}
		return s.replaceSite(ctx, way, &was)
	}
	switch last.status {
	case http.StatusForbidden:
		return "", errors.New("the web server cannot read .htaccess unless " + closedAdvice)
	case http.StatusInternalServerError:
		return "", errors.New("the web server refuses what null needs in .htaccess: ask the host for mod_rewrite, mod_proxy and mod_headers, and for AllowOverride All")
	}
	return "", fmt.Errorf("the web server does not follow .htaccess (it answers %d): ask the host whether it is Apache or reads .htaccess like Apache", last.status)
}

func (s *Setup) wrongFolder(a answer) error {
	switch {
	case a.location != "":
		return fmt.Errorf("%s sends visitors on to %s: use the address at which the app will be", s.Target.Address, a.location)
	case a.status == http.StatusUnauthorized:
		return fmt.Errorf("%s asks visitors for a password: take that off, and run null setup again", s.Target.Address)
	}
	return fmt.Errorf("%s does not show the files in %s (it answers %d).\nIs this the folder of that domain, and does the domain already point to this server?", s.Target.Address, s.Account.Web, a.status)
}

func (s *Setup) replaceSite(ctx context.Context, w way, was *string) (string, error) {
	f, err := s.Account.call(ctx, "connect", s.seen.one("htaccess"), w.file, w.group, w.folder, s.files.htaccess, s.files.page)
	if err != nil {
		return "", err
	}
	*was = "" // the web folder keeps its new mode
	s.connected, s.written = true, f.one("sum")
	text := ".htaccess, mode " + w.file
	if w.folder != "-" {
		text += ", web folder " + w.folder
	}
	for _, copied := range f["copy"] {
		if strings.HasPrefix(path.Base(copied), ".htaccess-") {
			s.copied = copied
		}
		text += "\na copy of the old " + map[bool]string{true: ".htaccess", false: "start.php"}[s.copied == copied] + ": " + copied
	}
	return text, nil
}

// checkAddress looks at the result as a visitor. If the web server cannot work with the new
// .htaccess, the old one comes back.
func (s *Setup) checkAddress(ctx context.Context) (string, error) {
	place := "/"
	if s.seen.yes("running") {
		place = "/health"
	}
	var a answer
	var err error
	for deadline := time.Now().Add(15 * time.Second); ; {
		a, err = s.get(ctx, place)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err == nil && (a.status == http.StatusOK && strings.Contains(a.body, `"ok":true`) || place == "/" && a.status == http.StatusServiceUnavailable) || time.Now().After(deadline) {
			break
		}
		if err == nil && place == "/" {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	const starting = "<p>Starting"
	switch {
	case err != nil:
		return "", s.unreachable(err)
	case place == "/health" && a.status == http.StatusOK && strings.Contains(a.body, `"ok":true`):
		return s.Target.Address + " shows the app", nil
	case strings.Contains(a.body, "<?php"):
		s.todo = append(s.todo, Note{Warning, "PHP", "the web server does not run PHP for this domain. So visitors see the text of start.php when the app does not run", "switch PHP on for the domain in the control panel of the host"})
		return s.Target.Address + " leads to null", nil
	case a.status == http.StatusServiceUnavailable && strings.Contains(a.body, starting):
		return s.Target.Address + " is ready for the first deploy", s.checkPHP(ctx)
	}
	switch a.status {
	case http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError:
		if !s.connected {
			break
		}
		if _, err := s.Account.call(ctx, "disconnect", s.written, s.copied); err != nil {
			return "", fmt.Errorf("the web server answers %d with the new .htaccess, and %w", a.status, err)
		}
		return "", fmt.Errorf("the web server answers %d with the new .htaccess, so the old state is back.\nThe error log in the control panel of the host says why", a.status)
	}
	text := fmt.Sprintf("%s answers %d, and not with the app", s.Target.Address, a.status)
	if a.location != "" {
		text = s.Target.Address + " sends visitors on to " + a.location
	}
	s.todo = append(s.todo, Note{Warning, "Address", text, "look for the reason in your own lines in .htaccess, or in the control panel of the host"})
	return "answers, but not yet as it should", nil
}

// checkPHP finds out whether start.php can start the app. If the app has run before, the
// server cannot tell who started it.
func (s *Setup) checkPHP(ctx context.Context) error {
	if s.seen.yes("started") {
		return nil
	}
	f, err := s.Account.call(ctx, "started")
	if err == nil && !f.yes("started") {
		s.todo = append(s.todo, Note{Warning, "PHP", "start.php cannot start the app: PHP runs as another user here, or may not start programs. Then only cron does, within 30 minutes", "ask the host to allow exec in PHP, for your own user"})
	}
	return err
}
