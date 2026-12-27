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

	"github.com/zf201/nullstack/cli/internal/deploy"
	"github.com/zf201/nullstack/cli/internal/remote"
)

// answer is what the address of the app says to a visitor.
type answer struct {
	status   int
	body     string
	location string
}

// lateFor is how long a web server may take to notice an .htaccess: LiteSpeed looks at the
// files only every few seconds.
var lateFor = 8 * time.Second

// getLate is get, again until the answer is good or the web server has had its time.
func (s *Setup) getLate(ctx context.Context, path string, good func(answer) bool) (a answer, err error) {
	for deadline := time.Now().Add(lateFor); ; {
		if a, err = s.get(ctx, path); err != nil || good(a) || time.Now().After(deadline) {
			return a, err
		}
		select {
		case <-ctx.Done():
			return a, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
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
	return answer{res.StatusCode, string(body), oneLine(res.Header.Get("Location"))}, err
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
	// The error can repeat what the server has sent.
	return fmt.Errorf("%s does not answer: %s", where, oneLine(err.Error()))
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

// try makes a folder in the web folder that is only for asking the web server, and shows
// that the address leads to it. end takes it away again. If null does not come to that, the
// server does it itself after a while.
func (s *Setup) try(ctx context.Context) (name string, end func() error, err error) {
	name = "null-" + token()
	end = func() error {
		// Also after Ctrl+C.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, err := s.Account.call(ctx, "try_end", name)
		if isA[*remote.Lost](err) || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w. The server takes the try in the web folder back itself, within a minute", err)
		}
		return err
	}
	if _, err := s.Account.call(ctx, "try_begin", name); err != nil {
		return "", nil, errors.Join(err, end())
	}
	plain, err := s.get(ctx, "/.well-known/"+name+"/plain.txt")
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case err != nil:
		err = s.unreachable(err)
	case strings.TrimSpace(plain.body) != name:
		err = s.wrongFolder(plain)
	}
	if err != nil {
		return "", nil, errors.Join(err, end())
	}
	return name, end, nil
}

// proveAddress only finds out whether the address leads to the web folder. The server
// remembers it, so that a later run has nothing to do.
func (s *Setup) proveAddress(ctx context.Context) (string, error) {
	_, end, err := s.try(ctx)
	if err != nil {
		return "", err
	}
	if err := end(); err != nil {
		return "", err
	}
	_, err = s.Account.call(ctx, "proven", s.Target.Address)
	return s.Target.Address + " shows this folder, and has a valid certificate", err
}

// connect finds out how the web server can read .htaccess and the neighbours cannot, and
// then puts the app in the place of what visitors see. Everything is tried in a folder of
// its own first, so a server on which it does not work keeps its site as it is.
func (s *Setup) connect(ctx context.Context) (text string, err error) {
	// Visitors do not see the app yet, so this can come first: later the try could end while
	// it waits. If they see the app already, connect restarts it.
	if s.mustRestart() && len(s.seen["part"]) == 0 {
		if err := s.Account.Restart(ctx); err != nil {
			return "", fmt.Errorf("the restart did not work, so the web server was not changed. The server says:\n%w", err)
		}
	}
	name, end, err := s.try(ctx)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, end()) }()

	var last answer
	for _, way := range s.ways {
		_, err := s.Account.call(ctx, "try_way", name, way.file, way.group, way.folder, strings.ReplaceAll(tryContent, "@TOKEN@", name))
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if failed, ok := errors.AsType[*remote.Failed](err); ok && failed.Code == 3 {
			continue // this account may not set the group or the mode
		}
		if err != nil {
			return "", err
		}
		follows := func(a answer) bool { return a.status == http.StatusOK && strings.TrimSpace(a.body) == name }
		if last, err = s.getLate(ctx, "/.well-known/"+name+"/ask", follows); ctx.Err() != nil {
			return "", ctx.Err()
		} else if err != nil {
			return "", s.unreachable(err)
		}
		if !follows(last) {
			if way.folder != "-" {
				if _, err := s.Account.call(ctx, "try_back", name); err != nil {
					return "", err
				}
			}
			continue
		}
		passes := func(a answer) bool {
			return a.status == http.StatusBadGateway || a.status == http.StatusServiceUnavailable
		}
		passed, err := s.getLate(ctx, "/.well-known/"+name+"/app", passes)
		if ctx.Err() != nil {
			return "", ctx.Err()
		} else if err != nil {
			return "", s.unreachable(err)
		}
		if !passes(passed) {
			return "", fmt.Errorf("the web server does not pass requests on to a program (it answers %d): ask the host for mod_proxy and mod_proxy_http in .htaccess", passed.status)
		}
		return s.replaceSite(ctx, name, way)
	}
	switch last.status {
	case 0:
		return "", errors.New("this account may not set the rights that would protect .htaccess: " + closedAdvice)
	case http.StatusForbidden:
		return "", errors.New("the web server cannot read .htaccess unless " + closedAdvice)
	case http.StatusInternalServerError:
		return "", errors.New("the web server refuses what null needs in .htaccess: ask the host for mod_rewrite, mod_proxy and mod_headers, and for AllowOverride All")
	}
	// It answers the same if it knows no .htaccess and if it ignores one that it cannot read.
	return "", fmt.Errorf("the web server does not follow .htaccess (it answers %d). Ask the host whether it is Apache or reads .htaccess like Apache.\nIf it is, it may not read the file with the rights that null tried. Do not open them for everybody: %s", last.status, closedAdvice)
}

func (s *Setup) wrongFolder(a answer) error {
	switch {
	case a.location != "":
		return fmt.Errorf("%s sends visitors on to %s: use the address at which the app will be", s.Target.Address, a.location)
	case a.status == http.StatusUnauthorized:
		return fmt.Errorf("%s asks visitors for a password: take that off, and run null setup again", s.Target.Address)
	}
	return fmt.Errorf("%s does not show the files in %s (it answers %d).\nIs this the folder of that domain, and does the domain already point to this server?\nFor another folder or address, run null setup again and answer no to the question whether deploy.json is right", s.Target.Address, s.Account.Web, a.status)
}

func (s *Setup) replaceSite(ctx context.Context, name string, w way) (string, error) {
	restart := ""
	if s.mustRestart() && len(s.seen["part"]) > 0 {
		restart = "restart"
	}
	f, err := s.Account.call(ctx, "connect", name, s.seen.one("htaccess"), w.file, w.group, w.folder, s.files.htaccess, s.files.page, restart)
	if err != nil {
		return "", err
	}
	s.written = f
	text := ".htaccess, mode " + w.file
	if w.folder != "-" {
		text += ", web folder " + w.folder
	}
	for _, copied := range f["copy"] {
		what := "start.php"
		if strings.HasPrefix(path.Base(copied), ".htaccess-") {
			what = ".htaccess"
		}
		text += "\na copy of the old " + what + ": " + copied
	}
	switch f.one("changed") {
	case "yes":
		text += "\nsomebody has changed .htaccess meanwhile; that change is still in it"
	case "lost":
		text += "\nsomebody has changed .htaccess meanwhile, and null could not keep that: look at the file"
	}
	return text, nil
}

// checkAddress looks at the result as a visitor. If the web server cannot work with the new
// .htaccess, the old state comes back.
func (s *Setup) checkAddress(ctx context.Context) (string, error) {
	good, broken, err := s.visit(ctx, 15*time.Second)
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil:
		return "", err
	case broken == "":
		return good, nil
	case s.written == nil:
		return "", errors.New(broken + ".\nThe error log in the control panel of the host says why")
	}
	f, err := s.Account.call(ctx, "disconnect", s.written.one("sum"), s.written.one("page_sum"), s.written.one("web_mode"), "last")
	if err != nil {
		return "", fmt.Errorf("%s, and the old state is not back: %w", broken, err)
	}
	if lacking := f["lacking"]; len(lacking) > 0 {
		return "", errors.New(broken + ", so the app is not connected any more. Not all is as before, because these copies are missing:\n" + strings.Join(lacking, "\n"))
	}
	return "", errors.New(broken + ", so the old state is back.\nThe error log in the control panel of the host says why")
}

// visit asks the address once the web server is connected, again for a while if the answer
// is not good, because an app may just start. broken says that the web server cannot work
// with .htaccess. What else a person should know is in s.address after it.
func (s *Setup) visit(ctx context.Context, patience time.Duration) (good, broken string, err error) {
	s.address, s.refuses = nil, false
	const starting = "<p>Starting"
	place := "/"
	if s.Live() != "" {
		place = "/health"
	} else if _, err := s.Account.call(ctx, "unstart"); err != nil {
		return "", "", err
	}
	var a answer
	healthy := func() bool { return a.status == http.StatusOK && strings.Contains(a.body, `"ok":true`) }
	// Without PHP the text of start.php has these words too, but then the status is another.
	closed := func() bool {
		return a.status == http.StatusServiceUnavailable && strings.Contains(a.body, deploy.ClosedPage)
	}
	// Before the first deploy, start.php answers. Another answer may be from before the change.
	ready := func() bool {
		return a.status == http.StatusServiceUnavailable && strings.Contains(a.body, starting) || strings.Contains(a.body, "<?php")
	}
	for deadline := time.Now().Add(patience); ; {
		a, err = s.get(ctx, place)
		if err == nil && place == "/health" && healthy() {
			s.refuses, err = s.refused(ctx)
		}
		if err == nil && (place == "/" && ready() || healthy() && !s.refuses || closed()) || ctx.Err() != nil || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	warn := func(what, text, fix string) { s.address = append(s.address, Note{Warning, what, text, fix}) }
	switch {
	case ctx.Err() != nil:
		return "", "", ctx.Err()
	case err != nil:
		return "", "", s.unreachable(err)
	case s.refuses:
		warn("Address", "visitors get 403: the app that runs has another PROXY_SECRET than the web server", "null restart")
		return "answers, but refuses visitors", "", nil
	case place == "/health" && healthy():
		return s.Target.Address + " shows the app", "", nil
	case strings.Contains(a.body, "<?php"):
		warn("PHP", "the web server does not run PHP for this domain. So visitors see the text of start.php when the app does not run", "switch PHP on for the domain in the control panel of the host")
		return s.Target.Address + " leads to null", "", nil
	case closed():
		return s.Target.Address + " says that it is closed for now, because the app is stopped", "", nil
	case a.status == http.StatusServiceUnavailable && strings.Contains(a.body, starting):
		if place == "/health" {
			warn("Address", "the app does not answer, so visitors see \"Starting, one moment.\"", "null logs says why")
			return "answers, but the app does not", "", nil
		}
		return s.Target.Address + " is ready for the first deploy", "", s.checkPHP(ctx)
	}
	switch a.status {
	case http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError:
		return "", fmt.Sprintf("the web server answers %d with the .htaccess of null", a.status), nil
	}
	text := fmt.Sprintf("%s answers %d, and not with the app", s.Target.Address, a.status)
	if a.location != "" {
		text = s.Target.Address + " sends visitors on to " + a.location
	}
	warn("Address", text, "look for the reason in your own lines in .htaccess, or in the control panel of the host")
	return "answers, but not yet as it should", "", nil
}

// refused reports whether the app turns visitors away because the web server does not send
// the right secret; /health does not need one. A page of the app may answer 403 for a reason
// of its own, with another text.
func (s *Setup) refused(ctx context.Context) (bool, error) {
	a, err := s.get(ctx, "/")
	return err == nil && a.status == http.StatusForbidden && strings.Contains(a.body, deploy.Refusal), err
}

// checkPHP finds out whether start.php can start the app. visit has made sure that nobody
// else has started it before.
func (s *Setup) checkPHP(ctx context.Context) error {
	f, err := s.Account.call(ctx, "started")
	if err != nil || f.yes("started") {
		return err
	}
	s.address = append(s.address, Note{Warning, "PHP", "start.php cannot start the app: PHP runs as another user here, or may not start programs. Then only cron does, within 30 minutes", "ask the host to allow exec in PHP, for your own user"})
	return nil
}
