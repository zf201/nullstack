package setup

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zf201/nullstack/cli/internal/project"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
	"github.com/zf201/nullstack/cli/internal/server/servertest"
)

// TestMain keeps the tests away from the ssh config of whoever runs them, and limits how
// many servers run at once.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "null-setup-test-")
	if err != nil {
		panic(err)
	}
	people = dir
	// Shorter waits: for null to say something, and for PHP to start the app.
	script = strings.NewReplacer("TRY_SECONDS=45", "TRY_SECONDS=6", "{1..20}", "{1..8}").Replace(script)
	lateFor = 3 * time.Second
	// One config for all tests: %p is the port, and each server has its own.
	remote.ConfigFile = filepath.Join(dir, "config")
	config := "IdentityFile " + dir + "/%p\nIdentitiesOnly yes\nIdentityAgent none\n"
	if err := os.WriteFile(remote.ConfigFile, []byte(config), 0o600); err != nil {
		panic(err)
	}
	flag.Parse()
	if n, err := strconv.Atoi(flag.Lookup("test.parallel").Value.String()); err != nil || n > 3 {
		flag.Set("test.parallel", "3")
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// people holds the key with which a person logs in to each server.
var people string

// rig is an account and what null knows of it.
type rig struct {
	*servertest.Server
	t      *testing.T
	base   string
	root   string
	conn   *remote.Connection
	keys   remote.Keys
	target remote.Target
}

const passphrase = "correct horse"

// oddBase has every character that means something to a shell, PHP, cron or ssh.
const oddBase = servertest.Home + `/it's "my" 100% $HOME & ; #čž,app`

func newRig(t *testing.T, base string) *rig {
	t.Helper()
	t.Parallel()
	s := servertest.Start(t)
	r := &rig{Server: s, t: t, base: base, root: t.TempDir(), keys: remote.Keys{Folder: t.TempDir()}}
	port, _ := strconv.Atoi(s.SSHPort)
	r.target = remote.Target{Address: s.URL, Host: "127.0.0.1", User: servertest.User, Port: port, Folder: base, WebFolder: servertest.WebFolder, Arch: "arm64"}
	// The person's normal access, with a config of its own.
	key := s.NewKey("ana")
	public, err := os.ReadFile(key + ".pub")
	must(t, err)
	r.Shell(`umask 077; printf '%s\n' "$1" > .ssh/authorized_keys`, strings.TrimSpace(string(public)))
	known, err := os.ReadFile(s.KnownHosts)
	must(t, err)
	_, hostKey, _ := strings.Cut(string(known), " ")
	must(t, os.WriteFile(r.keys.KnownHosts(), []byte("nullstack "+hostKey), 0o600))
	private, err := os.ReadFile(key)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(people, s.SSHPort), private, 0o600))
	r.conn = remote.Normal(r.target, r.keys.KnownHosts())
	must(t, r.conn.Open(t.Context(), false, time.Minute))
	t.Cleanup(r.conn.Close)
	// Only a person can give the deploy key a passphrase, so here it is made without null.
	for mode, secret := range map[server.Mode]string{server.Read: "", server.Deploy: passphrase} {
		out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", secret, "-C", "null-"+string(mode), "-f", r.keys.File(mode)).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	return r
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// look returns a call of setup that has looked.
func (r *rig) look() *Setup {
	r.t.Helper()
	s := &Setup{Root: r.root, Module: "example.com/shop", Name: "shop", Target: r.target, Keys: r.keys,
		Settings: project.Settings{UsesSMTP: true, CacheStore: "postgres", MailFrom: "app@shop.test"},
		Account:  &Account{Conn: r.conn, Folder: r.base, Web: r.target.WebFolder},
		HTTP:     r.client()}
	must(r.t, s.Look(r.t.Context()))
	return s
}

func (r *rig) client() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// apply does the first n steps, or all if n is negative.
func apply(ctx context.Context, s *Setup, n int) error {
	steps, err := s.Steps()
	if err != nil {
		return err
	}
	for i, step := range steps {
		if i == n {
			break
		}
		if _, err := step.Run(ctx); err != nil {
			return fmt.Errorf("%s: %w", step.Name, err)
		}
	}
	return nil
}

func (r *rig) setup() *Setup {
	r.t.Helper()
	s := r.look()
	if problems := r.problems(s); problems != "" {
		r.t.Fatal(problems)
	}
	if err := apply(r.t.Context(), s, -1); err != nil {
		r.t.Fatalf("%v\nlogs:\n%s", err, r.Shell(`tail -n 20 "$1"/logs/*; ls -la "$1"; ps -ef; grep PORT "$1/.env"`, r.base))
	}
	return s
}

func (r *rig) problems(s *Setup) (text string) {
	for _, note := range s.Notes() {
		if note.Kind == Problem {
			text += note.What + ": " + note.Text + "\n"
		}
	}
	return text
}

// wantProblem looks and expects to be refused.
func (r *rig) wantProblem(text string) {
	r.t.Helper()
	if got := r.problems(r.look()); !strings.Contains(got, text) {
		r.t.Errorf("problems = %q, want %q", got, text)
	}
}

// wantDone expects that nothing is left to do.
func (r *rig) wantDone() {
	r.t.Helper()
	steps, err := r.look().Steps()
	must(r.t, err)
	for _, step := range steps {
		r.t.Errorf("another run would do: %s %q", step.Name, step.Changes)
	}
}

// reset makes the account empty again.
func (r *rig) reset() {
	r.t.Helper()
	r.Shell(`pkill -f '[r]un.sh'; pkill -f '[a]pp serve'; rm -rf "$1" public_html/* public_html/.[!.]*; chmod 755 public_html; grep -v restrict .ssh/authorized_keys > k; cat k > .ssh/authorized_keys; rm k; rm -f crontab`, r.base)
	must(r.t, os.RemoveAll(filepath.Join(r.root, remote.TargetFile)))
}

// crontab puts a stand-in into the server, which keeps its lines in a file.
func (r *rig) crontab() {
	r.Root(`cat > /usr/local/bin/crontab <<'END'
#!/bin/bash
[ ! -e /home/site/cron-refused ] || { echo "you are not allowed to use this program" >&2; exit 1; }
if [ "$1" = -l ]; then cat /home/site/crontab 2>/dev/null || { echo "no crontab for site" >&2; exit 1; }
else cat "$1" > /home/site/crontab; fi
END
chmod 755 /usr/local/bin/crontab`)
}

func (r *rig) get(path string) (int, string) {
	r.t.Helper()
	a, err := (&Setup{Target: r.target, HTTP: r.client()}).get(r.t.Context(), path)
	must(r.t, err)
	return a.status, a.body
}

func TestSetupStopsAnywhere(t *testing.T) {
	r := newRig(t, oddBase)
	r.crontab()
	others := "MAILTO=\"\"\n0 5 * * * backup-of-mine 100\\%\n"
	r.Write(servertest.Home+"/crontab", others, "600")
	steps, err := r.look().Steps()
	must(t, err)
	if len(steps) != 7 {
		t.Fatalf("%d steps, want 7: %v", len(steps), steps)
	}
	for n := range len(steps) + 1 {
		r.reset()
		r.Write(servertest.Home+"/crontab", others, "600")
		must(t, apply(t.Context(), r.look(), n)) // and there it was cut off
		secrets := r.Shell(`cat "$1/.env" 2>/dev/null || true`, r.base)
		r.setup()
		r.wantDone()
		if after := r.Shell(`cat "$1/.env"`, r.base); !strings.HasPrefix(after, secrets) {
			t.Errorf("after step %d, .env was made again", n)
		}
		if status, body := r.get("/"); status != 503 || !strings.Contains(body, "Starting") {
			t.Errorf("after step %d, the address answers %d\n%s", n, status, body)
		}
	}
	cron := r.Shell(`cat crontab`)
	if !strings.HasPrefix(cron, others+"# BEGIN nullstack ") || strings.Count(cron, "\n") != 6 || !strings.Contains(cron, `100\%`) {
		t.Errorf("crontab:\n%s", cron)
	}

	// An app, a new version of the scripts, a new secret.
	r.GoLive(r.base, "20261226-120000-abcdef1", "")
	r.Shell(`echo '# old' >> "$1/run.sh"; sed -i '/^PROXY_SECRET/d; /^PORT/d' "$1/.env"; chmod 644 "$1/.env"; sed -i 's/^DirectoryIndex.*//' public_html/.htaccess`, r.base)
	s := r.setup()
	if len(s.todo)+len(s.address) > 0 {
		t.Errorf("left to do: %v %v", s.todo, s.address)
	}
	r.wantDone()
	if status, body := r.get("/"); status != 200 || !strings.Contains(body, "20261226-120000-abcdef1") {
		t.Errorf("the app answers %d\n%s", status, body)
	}
	if got := r.Shell(`stat -c %a "$1/.env"; ls -A "$1/before-setup" | grep -c '^\.htaccess-'`, r.base); got != "600\n1\n" {
		t.Errorf("mode of .env and copies = %q", got)
	}

	// cron is refused or damaged: its lines stay as they are.
	r.Shell(`touch cron-refused`)
	if notes := fmt.Sprint(r.look().Notes()); !strings.Contains(notes, "may not use cron") {
		t.Errorf("notes = %s", notes)
	}
	r.Shell(`rm cron-refused; sed -i '/^# END/d' crontab`)
	r.wantProblem("crontab do not fit together")
}

// TestRefusals: what the account has already, and what must not happen to it.
func TestRefusals(t *testing.T) {
	r := newRig(t, servertest.Home+"/apps/shop")
	try := func(name, before, problem string) {
		r.reset()
		r.Shell(before)
		state := r.Shell(`find . -printf '%p %m %T@\n' | sort`)
		if got := r.problems(r.look()); !strings.Contains(got, problem) {
			t.Errorf("%s: problems = %q, want %q", name, got, problem)
		}
		if after := r.Shell(`find . -printf '%p %m %T@\n' | sort`); after != state {
			t.Errorf("%s: a look changed something", name)
		}
	}
	try("a folder of somebody else", `mkdir -p apps/shop; echo x > apps/shop/notes.txt`, "is not from null")
	try("a file in its place", `mkdir -p apps; echo x > apps/shop`, "is not from null")
	try("a broken part", `echo '# BEGIN nullstack' > public_html/.htaccess`, "do not fit together")
	try("two parts", `printf '# BEGIN nullstack\n# END nullstack\n# BEGIN nullstack\n# END nullstack\n' > public_html/.htaccess`, "do not fit together")
	try("a link", `echo > other; ln -s ../other public_html/.htaccess`, "is a link")
	r.Shell(`rm other`)
	page, err := server.StartPHP(servertest.Home + "/apps/other")
	must(t, err)
	r.reset()
	r.Write(servertest.WebFolder+"/start.php", page, "644")
	r.wantProblem("belongs to another app")

	r.reset()
	r.target.WebFolder = servertest.Home + "/nowhere"
	r.wantProblem("is not on the server")
	r.target.WebFolder = servertest.WebFolder
	base := r.base
	r.base = servertest.WebFolder + "/shop"
	r.wantProblem("must not be inside each other")
	r.base = base

	// Another program has the port.
	r.setup()
	r.Shell(`sed -i 's/^PORT=.*/PORT=443/' "$1/.env"`, r.base)
	r.Shell(`sed -i 's/^PORT=.*/PORT=18181/' "$1/.env"; perl -MIO::Socket -e '$s = IO::Socket::INET->new(LocalAddr => "127.0.0.1", LocalPort => 18181, Listen => 1, ReuseAddr => 1) or die; fork and exit; close STDOUT; close STDERR; sleep 20'`, r.base)
	r.wantProblem("another program has the port 18181")

	// Somebody changes .htaccess while the person reads the list.
	r.reset()
	s := r.look()
	r.Shell(`echo '# new' > public_html/.htaccess`)
	if err := apply(t.Context(), s, -1); err == nil || !strings.Contains(err.Error(), "has changed since") {
		t.Errorf("err = %v", err)
	}
	if got := r.Shell(`cat public_html/.htaccess; ls -A public_html`); got != "# new\n.htaccess\n" {
		t.Errorf("the web folder has %q", got)
	}
}

// TestNeighbours: other customers must not be able to read the secret, whoever the web
// server runs as.
func TestNeighbours(t *testing.T) {
	r := newRig(t, servertest.Home+"/apps/shop")
	r.Root(`useradd --create-home neighbour; useradd --create-home -g site colleague; useradd -r -g www-data other-service`)
	webServerIs := func(user string) {
		r.Root(`printf 'User %s\nGroup %s\n' '` + user + `' '` + user + `' > /etc/apache2/conf-enabled/who.conf; apache2ctl graceful; sleep 1`)
	}
	reads := func(user string) bool {
		out := r.Root(`runuser -u ` + user + ` -- cat /home/site/public_html/.htaccess 2>/dev/null | grep -c Proxy-Secret || true`)
		return strings.TrimSpace(out) != "0"
	}
	for _, c := range []struct {
		name, user, before string
		modes              string // of the web folder and of .htaccess; empty if it must be refused
	}{
		{"as the account", "site", ``, "755 600"},
		{"in the group of a closed folder", "www-data", `chgrp www-data public_html; chmod 750 public_html`, "750 644"},
		{"new files get its group", "www-data", `chgrp www-data public_html; chmod 2755 public_html`, "2755 640"},
		{"in the group of an open folder", "www-data", `chgrp www-data public_html; chmod 755 public_html`, "750 644"},
		{"like any other user", "www-data", ``, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			r.reset()
			r.Root(`gpasswd -d site www-data 2>/dev/null; cd /home/site; chgrp site public_html; ` + c.before)
			webServerIs(c.user)
			r.Write(servertest.WebFolder+"/.htaccess", "# mine\n", "644")
			r.Write(servertest.WebFolder+"/index.html", "old", "644")
			before := r.Shell(`stat -c '%a %n' public_html public_html/* public_html/.htaccess; cat public_html/.htaccess`)
			err := apply(t.Context(), r.look(), -1)
			if c.modes == "" {
				if err == nil || !strings.Contains(err.Error(), "Ask the host") {
					t.Errorf("err = %v, want advice", err)
				}
				if after := r.Shell(`stat -c '%a %n' public_html public_html/* public_html/.htaccess; cat public_html/.htaccess`); after != before {
					t.Errorf("the site was changed:\n%s", after)
				}
				return
			}
			must(t, err)
			if got := strings.Fields(r.Shell(`stat -c %a public_html public_html/.htaccess`)); strings.Join(got, " ") != c.modes {
				t.Errorf("modes = %q, want %s", got, c.modes)
			}
			if reads("neighbour") {
				t.Error("a neighbour can read the secret")
			}
			if !reads("site") {
				t.Error("this test does not see the secret at all")
			}
			r.wantDone()

			// Somebody opens it: the next run closes it again.
			r.Shell(`chmod 755 public_html; chmod 644 public_html/.htaccess`)
			if !r.look().seen.yes("exposed") {
				t.Error("an open .htaccess is not noticed")
			}
			r.setup()
			if reads("neighbour") {
				t.Error("a neighbour can read the secret after another run")
			}
		})
	}
	r.t = t

	// The group of the account has another customer in it, so it is no protection.
	r.reset()
	r.Root(`cd /home/site; chgrp site public_html; chmod 750 public_html`)
	webServerIs("site")
	r.setup()
	if reads("colleague") {
		t.Error("somebody in the group of the account can read the secret")
	}
}

// late answers like a web server that notices a new .htaccess only after a while.
type late struct {
	http.RoundTripper
	since map[string]time.Time
}

func (l late) RoundTrip(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	if _, known := l.since[path]; !known {
		l.since[path] = time.Now()
	}
	if time.Since(l.since[path]) < 1500*time.Millisecond && !strings.HasSuffix(path, "/plain.txt") {
		return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("as before")), Request: req}, nil
	}
	return l.RoundTripper.RoundTrip(req)
}

func TestWebServerThatIsLate(t *testing.T) {
	r := newRig(t, servertest.Home+"/apps/shop")
	r.reset()
	s := r.look()
	client := *s.HTTP
	client.Transport = late{client.Transport, map[string]time.Time{}}
	s.HTTP = &client
	if err := apply(t.Context(), s, -1); err != nil {
		t.Fatal(err)
	}
	if got := r.Shell(`cat public_html/.htaccess`); !strings.Contains(got, "BEGIN nullstack") {
		t.Errorf(".htaccess is %q", got)
	}
}

func TestWebServerThatCannot(t *testing.T) {
	r := newRig(t, servertest.Home+"/apps/shop")
	refuse := func(name, change, undo, want string) {
		t.Helper()
		r.reset()
		r.Write(servertest.WebFolder+"/.htaccess", "# mine\n", "644")
		r.Root(change + `; apache2ctl graceful; sleep 1`)
		defer r.Root(undo + `; apache2ctl graceful; sleep 1`)
		if err := apply(t.Context(), r.look(), -1); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", name, err, want)
		}
		if got := r.Shell(`cat public_html/.htaccess; find public_html | sort`); !strings.HasPrefix(got, "# mine\npublic_html\npublic_html/.htaccess\n") || strings.Contains(got, "null") {
			t.Errorf("%s: the site is\n%s", name, got)
		}
	}
	refuse("no proxy", `a2dismod -q -f proxy_http proxy`, `a2enmod -q proxy proxy_http`, "does not pass requests on")
	refuse("no .htaccess", `sed -i 's/AllowOverride All/AllowOverride None/' /etc/apache2/sites-enabled/site.conf`,
		`sed -i 's/AllowOverride None/AllowOverride All/' /etc/apache2/sites-enabled/site.conf`, "does not follow .htaccess")
	refuse("another folder", `mkdir -p /srv/x; chmod 755 /srv/x; sed -i 's#DocumentRoot .*#DocumentRoot /srv/x#' /etc/apache2/sites-enabled/site.conf`,
		`sed -i 's#DocumentRoot .*#DocumentRoot /home/site/public_html#' /etc/apache2/sites-enabled/site.conf`, "does not show the files in")

	// Their own lines, which come after those of null, break it: the old state comes back.
	r.reset()
	r.Write(servertest.WebFolder+"/.htaccess", "RewriteEngine Off\n", "644")
	r.Write(servertest.WebFolder+"/start.php", "mine", "640")
	r.Root(`chgrp www-data /home/site/public_html`)
	err := apply(t.Context(), r.look(), -1)
	if err == nil || !strings.Contains(err.Error(), "the old state is back") {
		t.Errorf("err = %v", err)
	}
	r.Root(`chgrp site /home/site/public_html`)
	if got := r.Shell(`cat public_html/.htaccess public_html/start.php; stat -c %a public_html/.htaccess public_html/start.php public_html`); got != "RewriteEngine Off\nmine644\n640\n755\n" {
		t.Errorf(".htaccess is now %q", got)
	}

	// Without PHP everything works, but a person has to know.
	r.reset()
	r.Root(`a2dismod -q -f "$(ls /etc/apache2/mods-enabled | sed -n 's/^\(php[0-9.]*\)\.load/\1/p')"; apache2ctl graceful; sleep 1`)
	for _, s := range []*Setup{r.setup(), r.look()} {
		if !strings.Contains(fmt.Sprint(s.address), "does not run PHP") {
			t.Errorf("left to do: %v", s.address)
		}
	}

	// Keys that can set BASH_ENV would be keys for everything.
	r.reset()
	r.Root(`echo 'AcceptEnv *' >> /etc/ssh/sshd_config.d/test.conf; kill -HUP "$(cat /run/sshd.pid)"; sleep 1`)
	if err := apply(t.Context(), r.look(), -1); err == nil || !strings.Contains(err.Error(), "set BASH_ENV") {
		t.Errorf("err = %v", err)
	}
	if got := r.Shell(`grep -c restrict .ssh/authorized_keys; wc -l < .ssh/authorized_keys; ls -A public_html`); got != "0\n1\n" {
		t.Errorf("keys with and without a limit, and the web folder: %q", got)
	}
}

// readDotEnv is how the app reads .env: template/internal/platform/config/dotenv.go.
func readDotEnv(content string) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, v, _ := strings.Cut(line, "=")
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		values[strings.TrimSpace(name)] = v
	}
	return values
}

func TestSettingsOnTheServer(t *testing.T) {
	r := newRig(t, oddBase)
	a := r.setup().Account
	for i, value := range []string{`plain`, `with space`, `  spaces around  `, `"quoted"`, `'quoted'`, `"`, `it's`, `$HOME $(id) ` + "`id`", `back\slash\n\\`, `100%s %40`,
		`# not a comment`, `a=b=c`, `čšž €`, `\"`, `"a"b"`, "\u00a0nbsp\u00a0", `!*?[a-z]{1,2}~`, `&`, strings.Repeat("long", 5000)} {
		name := fmt.Sprintf("SECRET_%d", i)
		if _, err := a.Set(t.Context(), name, "before"); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Set(t.Context(), name, value); err != nil {
			t.Fatal(err)
		}
		content := r.Shell(`cat "$1/.env"`, r.base)
		if got := readDotEnv(content)[name]; got != value {
			t.Errorf("the app reads %q, want %q", got, value)
		}
		if n := strings.Count(content, name+"="); n != 1 {
			t.Errorf("%s is there %d times", name, n)
		}
	}
	for _, value := range []string{"", "two\nlines", "a\rb", "a\x00b", "a\tb"} {
		if _, err := a.Set(t.Context(), "SECRET_1", value); err == nil || value != "" && strings.Contains(err.Error(), value) {
			t.Errorf("Set %q = %v", value, err)
		}
	}
	for _, name := range []string{"", "a b", "A=B", "x\n", "$(id)", "-n"} {
		if _, err := a.Set(t.Context(), name, "x"); err == nil {
			t.Errorf("Set takes the name %q", name)
		}
	}

	// What a person wrote by hand stays.
	r.Write(r.base+"/.env", "# mine\r\n\n  TWICE = 1\nEMPTY=\n PORT=\"12345\"\nTWICE='2'\n#TWICE=3\nLAST=x", "600")
	if _, err := a.Set(t.Context(), "TWICE", "4"); err != nil {
		t.Fatal(err)
	}
	if got := r.Shell(`cat "$1/.env"`, r.base); got != "# mine\r\n\nTWICE=4\nEMPTY=\n PORT=\"12345\"\n#TWICE=3\nLAST=x\n" {
		t.Errorf(".env = %q", got)
	}
	if _, err := a.Remove(t.Context(), "TWICE"); err != nil {
		t.Fatal(err)
	}
	present, live, err := a.List(t.Context())
	if want := (Settings{"EMPTY": false, "PORT": true, "LAST": true}); err != nil || live != "" || fmt.Sprint(present) != fmt.Sprint(want) {
		t.Errorf("List = %v, %q, %v; want %v", present, live, err, want)
	}

	// What psql says is not passed on.
	r.Root(`cat > /usr/local/bin/psql <<'END'
#!/bin/bash
echo 'psql: error: connection to server at "10.0.0.9", port 5432 failed: FATAL:  password authentication failed for user "ana"' >&2; exit 2
END
chmod 755 /usr/local/bin/psql`)
	if _, err := a.Set(t.Context(), "DATABASE_URL", "postgres://ana:wrong@10.0.0.9/shop"); err != nil {
		t.Fatal(err)
	}
	notes, err := a.Database(t.Context())
	if err != nil || !strings.Contains(fmt.Sprint(notes), "does not accept the password") || strings.Contains(fmt.Sprint(notes), "10.0.0.9") {
		t.Errorf("Database = %v, %v", notes, err)
	}

	// Two at once: both are saved.
	done := make(chan error)
	for i := range 6 {
		go func() {
			_, err := a.Set(t.Context(), fmt.Sprintf("AT_ONCE_%d", i), "x")
			done <- err
		}()
	}
	for range 6 {
		must(t, <-done)
	}
	if got := r.Shell(`grep -c AT_ONCE "$1/.env"; ls -A "$1" | grep -c htaccess-null || true`, r.base); got != "6\n0\n" {
		t.Errorf("saved at once: %q", got)
	}

	// The database, with a password full of odd characters.
	r.Root(`printf '#!/bin/bash\necho "$PGUSER|$PGPASSWORD|$PGHOST|$PGPORT|$PGDATABASE|$PGSSLMODE" > /home/site/asked\necho "$@" >> /home/site/asked\necho "160004 LATIN2 C"\n' > /usr/local/bin/psql
printf '#!/bin/bash\necho "pg_dump (PostgreSQL) 13.23"\n' > /usr/local/bin/pg_dump; chmod 755 /usr/local/bin/*`)
	if _, err := a.Set(t.Context(), "DATABASE_URL", `postgres://ana:p%40%2F\n$x'%22%25@db.example.com:5433/my%20shop?sslmode=disable`); err != nil {
		t.Fatal(err)
	}
	todo, err := r.look().Todo(t.Context())
	must(t, err)
	for _, want := range []string{"pg_dump on the server is version 13.23", "LATIN2", "sorts by bytes"} {
		if !strings.Contains(fmt.Sprint(todo), want) {
			t.Errorf("no %q in %v", want, todo)
		}
	}
	if got := r.Shell(`cat asked`); !strings.HasPrefix(got, `ana|p@/\n$x'"%|db.example.com|5433|my shop|disable`+"\n") || strings.Contains(got[strings.Index(got, "\n"):], "ana") {
		t.Errorf("psql got %q", got)
	}
}

func TestRestart(t *testing.T) {
	r := newRig(t, servertest.Home+"/apps/shop")
	a := r.setup().Account
	if err := a.Restart(t.Context()); err == nil {
		t.Error("restarts without a version")
	}
	const v = "20261226-120000-abcdef1"
	r.GoLive(r.base, v, "")
	pid := r.Shell(`pgrep -xf './app serve'`)
	live, err := a.Set(t.Context(), "SMTP_URL", "smtp://x")
	if err != nil || live != v {
		t.Fatalf("Set = %q, %v", live, err)
	}
	due := func(want bool) {
		t.Helper()
		if got, err := a.Standing(t.Context()); err != nil || got.Due != want || got.WebDiffers || got.Live != v {
			t.Errorf("Standing = %+v, %v; want %v", got, err, want)
		}
	}
	due(true)
	must(t, a.Restart(t.Context()))
	due(false)
	if after := r.Shell(`pgrep -xf './app serve'`); after == pid || !regexp.MustCompile(`^\d+\n$`).MatchString(after) {
		t.Errorf("processes %q, before %q", after, pid)
	}
	r.wantDone()

	if out, err := exec.Command("ssh-keygen", "-q", "-p", "-P", passphrase, "-N", "", "-f", r.keys.File(server.Deploy)).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// One login with the deploy key is enough for all commands of a deploy.
	deploy := remote.WithKey(r.target, r.keys, server.Deploy)
	must(t, deploy.Open(t.Context(), false, time.Minute))
	defer deploy.Close()
	for asked, want := range map[string]string{"status": `"live": "` + v + `"`, "check " + v: "", "logs 1": "listening"} {
		var out strings.Builder
		if err := deploy.Run(t.Context(), nil, &out, asked); err != nil || !strings.Contains(out.String(), want) {
			t.Errorf("%s: %v\n%s", asked, err, out.String())
		}
	}

	// It cannot work with this, so the one that runs goes on.
	if _, err := a.Set(t.Context(), "SMTP_URL", "unusable"); err != nil {
		t.Fatal(err)
	}
	code := func() int {
		failed, _ := errors.AsType[*remote.Failed](err)
		if failed == nil {
			return 0
		}
		return failed.Code
	}
	if err = a.Restart(t.Context()); err == nil || !strings.Contains(err.Error(), "SMTP_URL is not an address") || code() != 1 {
		t.Errorf("Restart = %d, %v", code(), err)
	}
	due(true)
	for _, want := range []int{2, 3} {
		r.Shell(`mv apps/shop/remote.sh r; echo "exit $1" > apps/shop/remote.sh`, strconv.Itoa(want))
		if err = a.Restart(t.Context()); code() != want {
			t.Errorf("Restart = %d, %v; want %d", code(), err, want)
		}
		r.Shell(`mv r apps/shop/remote.sh`)
	}
	if status, _ := r.get("/"); status != 200 {
		t.Errorf("the app answers %d", status)
	}
}

func TestDatabaseNotes(t *testing.T) {
	for _, c := range []struct {
		answer, dump string
		want         []string
	}{
		{"160004 UTF8 sl_SI.UTF-8", "16.2", nil},
		{"160004 UTF8 C.UTF-8", "17", nil},
		{"", "16.2", nil},
		{"unknown", "16.2", nil},
		{"silent", "16.2", []string{"does not answer"}},
		{"password", "16.2", []string{"does not accept the password"}},
		{"120001 UTF8 en_US.UTF-8", "13", []string{"needs 13"}},
		{"160004 UTF8 POSIX", "", []string{"sorts by bytes", "no pg_dump"}},
	} {
		notes := databaseNotes(c.answer, c.dump)
		if len(notes) != len(c.want) || !slices.EqualFunc(notes, c.want, func(n Note, want string) bool { return strings.Contains(n.Text, want) }) {
			t.Errorf("%q, pg_dump %q: %v, want %q", c.answer, c.dump, notes, c.want)
		}
	}
}

func TestShellcheck(t *testing.T) {
	if _, err := exec.LookPath("shellcheck"); err != nil {
		t.Skip("needs shellcheck; CI runs it in any case")
	}
	if out, err := exec.Command("shellcheck", "setup.sh").CombinedOutput(); err != nil {
		t.Errorf("shellcheck: %v\n%s", err, out)
	}
}
