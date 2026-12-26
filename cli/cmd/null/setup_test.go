package main

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/zf201/nullstack/cli/internal/ptytest"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
	"github.com/zf201/nullstack/cli/internal/server/servertest"
)

// stageServer keeps the tests away from the ssh of whoever runs them. ssh finds its config
// through the account, so another HOME would not do.
func stageServer() {
	remote.ConfigFile = os.DevNull
	if file := os.Getenv("SSH_CONFIG_OF_TEST"); file != "" {
		remote.ConfigFile = file
		server.RemoteSh = strings.Replace(server.RemoteSh, "\nWATCH_SECONDS=5", "\nWATCH_SECONDS=1", 1) // null setup installs it so
		visitor.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}     // the test server made its own
	}
}

// hosted is a project and an empty hosting account that a person can log in to.
type hosted struct {
	*servertest.Server
	t      *testing.T
	root   string // of the project
	home   string // of the person, on this computer
	config string // their ssh config
	temp   string // for null alone, so that a test sees what it leaves behind
}

const appFolder = servertest.Home + "/apps/shop"

func newHosted(t *testing.T) *hosted {
	t.Helper()
	h := &hosted{Server: servertest.Start(t), t: t, root: newProject(t, fakeDev), home: t.TempDir()}
	// t.TempDir is too long for the socket of ssh.
	temp, err := os.MkdirTemp("/tmp", "null-")
	if err != nil {
		t.Fatal(err)
	}
	h.temp = temp
	t.Cleanup(func() {
		if left, err := os.ReadDir(temp); err != nil || len(left) > 0 {
			t.Errorf("null has left behind: %v, %v", left, err)
		}
		os.RemoveAll(temp)
	})
	for _, file := range []string{".env.example", "internal/settings/settings.go"} {
		content, err := os.ReadFile(filepath.Join(templateFolder(t), file))
		if err != nil {
			t.Fatal(err)
		}
		write(t, h.root, file, string(content))
	}
	write(t, h.root, "go.mod", "module github.com/ana/shop\n\ngo 1.26.0\n")
	if out, err := exec.Command("git", "init", "-q", h.root).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	key := h.NewKey("ana")
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	h.Shell(`umask 077; printf '# mine\n%s\n' "$1" > .ssh/authorized_keys`, strings.TrimSpace(string(public)))
	h.config = filepath.Join(h.home, "ssh_config")
	write(t, h.home, "ssh_config", "Host hosting\n  HostName 127.0.0.1\n  Port "+h.SSHPort+"\n  User "+servertest.User+
		"\nHost *\n  IdentityFile "+key+"\n  IdentitiesOnly yes\n  IdentityAgent none\n")
	return h
}

// null prepares a call of null by this person.
func (h *hosted) null(args ...string) *exec.Cmd {
	cmd := null(h.t, h.root, args...)
	cmd.Env = append(cmd.Env, "SSH_CONFIG_OF_TEST="+h.config, "HOME="+h.home, "XDG_CONFIG_HOME=", "SSH_AUTH_SOCK=", "TMPDIR="+h.temp, "TERM=xterm", "CI=", "NO_COLOR=1", "GIT_CONFIG_GLOBAL=/dev/null")
	return cmd
}

func (h *hosted) terminal(args ...string) *ptytest.Session {
	h.t.Helper()
	return ptytest.Start(h.t, h.null(args...))
}

func (h *hosted) fingerprint() string {
	h.t.Helper()
	out, err := exec.Command("ssh-keygen", "-l", "-f", h.KnownHosts).Output()
	if err != nil {
		h.t.Fatal(err)
	}
	return strings.Fields(string(out))[1]
}

// answerQuestions answers those before the list of changes.
func (h *hosted) answerQuestions(s *ptytest.Session) {
	h.t.Helper()
	s.Answer("Address of the app", h.URL)
	s.Answer("Server for ssh [127.0.0.1]", "hosting")
	s.Answer("User on the server ["+servertest.User+"]", "")
	s.Answer("Port of ssh ["+h.SSHPort+"]", "")
	s.Expect(h.fingerprint())
	s.Answer("Is it the right key? Type yes:", "yes")
	s.Answer("Web folder of this domain ["+servertest.WebFolder+"]", "")
}

const passphrase = "correct horse battery"

func (h *hosted) finishSetup(s *ptytest.Session) {
	h.t.Helper()
	s.Answer("Do all of this? Type yes:", "yes")
	s.Answer("Enter passphrase", passphrase)
	s.Answer("Enter same passphrase", passphrase)
	s.Answer("DATABASE_URL:", "postgres://app:s%C4%8D'$x!(y);&@127.0.0.1:5432/app")
	s.Answer("SMTP_URL:", "")
	for _, name := range []string{"ENDPOINT", "REGION", "BUCKET", "ACCESS_KEY", "SECRET_KEY"} {
		s.Answer("BACKUP_"+name+":", "")
	}
}

// state is everything that setup could change, without the times and the locks.
func (h *hosted) state() string {
	h.t.Helper()
	server := h.Shell(`cd; find . -type f ! -name '*.lock' -exec sha256sum {} + | sort -k 2; find . ! -name '*.lock' -printf '%p %m %u\n' | sort`)
	here, err := exec.Command("find", h.root, h.home, "-type", "f", "-not", "-path", "*/.git/*", "-exec", "cksum", "{}", "+").Output()
	if err != nil {
		h.t.Fatal(err)
	}
	return server + string(here)
}

func TestSetup(t *testing.T) {
	h := newHosted(t)
	h.Write(servertest.WebFolder+"/index.html", "the old site", "644")
	h.Write(servertest.WebFolder+"/.htaccess", "# my line\nErrorDocument 404 /lost.html", "644")
	before := h.state()

	run := func(name string, f func(*testing.T)) {
		t.Run(name, func(t *testing.T) { h.t = t; f(t) })
	}

	run("dry run", func(t *testing.T) {
		s := h.terminal("setup", "--dry-run")
		h.answerQuestions(s)
		s.Answer("Connect the web server now? yes or no [no]", "yes")
		s.Expect("write deploy.json")
		s.Expect("PROXY_SECRET")
		s.Expect("visitors will no longer see what is in this folder now: index.html")
		s.Expect("nothing was changed")
		if code := s.End(); code != 0 {
			t.Errorf("exit code %d", code)
		}
		t.Log(s.Output())
		if after := h.state(); after != before {
			t.Errorf("a dry run changed something:\n%s\n---- before ----\n%s", after, before)
		}
	})

	run("a person who does not agree", func(t *testing.T) {
		s := h.terminal("setup")
		h.answerQuestions(s)
		s.Answer("Connect the web server now?", "yes")
		s.Answer("Do all of this?", "y")
		s.Expect("nothing was changed")
		if code := s.End(); code != 1 {
			t.Errorf("exit code %d, want 1", code)
		}
		if after := h.state(); after != before {
			t.Errorf("something changed:\n%s\n---- before ----\n%s", after, before)
		}
	})

	run("setup", func(t *testing.T) {
		s := h.terminal("setup")
		h.answerQuestions(s)
		s.Expect("already shows a site: index.html")
		s.Answer("Connect the web server now? yes or no [no]", "")
		s.Answer("Do all of this? Type yes:", "yes")
		// Without a passphrase there is no deploy key.
		s.Answer("Enter passphrase", "")
		s.Answer("Enter same passphrase", "")
		s.Expect("needs a passphrase")
		s.Answer("Enter passphrase", passphrase)
		s.Answer("Enter same passphrase", passphrase)
		s.Answer("DATABASE_URL:", "mysql://somewhere")
		s.Expect("must start with postgres://")
		s.Answer("DATABASE_URL:", "postgres://app:secret-one@127.0.0.1:1/app")
		s.Expect("saved on the server")
		s.Answer("SMTP_URL:", "")
		for _, name := range []string{"ENDPOINT", "REGION", "BUCKET", "ACCESS_KEY", "SECRET_KEY"} {
			s.Answer("BACKUP_"+name+":", "")
		}
		s.Expect("null env set SMTP_URL")
		s.Expect("null deploy")
		s.Expect("The site stays visible")
		code := s.End()
		t.Log(s.Output())
		if code != 0 {
			t.Fatalf("exit code %d", code)
		}
		if got := h.Shell(`cat public_html/.htaccess; ls -A public_html`); got != "# my line\nErrorDocument 404 /lost.html.htaccess\nindex.html\n" {
			t.Errorf("the web folder has changed:\n%s", got)
		}
		connect := h.terminal("setup")
		connect.Expect(servertest.User + "@hosting (127.0.0.1)")
		connect.Answer("Is this right? yes or no [yes]", "")
		connect.Answer("Connect the web server now?", "yes")
		connect.Answer("Do all of this?", "yes")
		for _, name := range []string{"SMTP_URL", "BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY"} {
			connect.Answer(name+":", "")
		}
		if code := connect.End(); code != 0 || strings.Contains(connect.Output(), "stays visible.") {
			t.Fatalf("exit code %d\n%s", code, connect.Output())
		}
		if strings.Contains(s.Output(), "secret-one") {
			t.Error("the value of a setting is on the screen")
		}

		var target map[string]any
		content, err := os.ReadFile(filepath.Join(h.root, "deploy.json"))
		if err != nil || json.Unmarshal(content, &target) != nil {
			t.Fatalf("deploy.json: %v\n%s", err, content)
		}
		if target["host"] != "hosting" || target["hostName"] != "127.0.0.1" || target["folder"] != appFolder || target["address"] != h.URL {
			t.Errorf("deploy.json = %s", content)
		}
		if out, err := exec.Command("git", "-C", h.root, "check-ignore", "deploy.json").CombinedOutput(); err != nil {
			t.Errorf("git does not ignore deploy.json: %v %s", err, out)
		}
		if got := h.Shell(`stat -c '%a %n' apps/shop apps/shop/.env apps/shop/remote.sh apps/shop/run.sh .ssh/authorized_keys public_html/.htaccess apps/shop/before-setup/.htaccess-*`); !regexp.MustCompile(
			`^700 \S+\n600 \S+\n700 \S+\n700 \S+\n600 \S+\n600 \S+\n644 \S+\n$`).MatchString(got) {
			t.Errorf("modes:\n%s", got)
		}
		env := h.Shell(`cat apps/shop/.env`)
		if !regexp.MustCompile(`\AENV=production\nBASE_URL=` + regexp.QuoteMeta(h.URL) + `\nPORT=1\d{4}\nAPP_KEY=[A-Za-z0-9+/]{43}=\nPROXY_SECRET=[0-9a-f]{64}\nDATABASE_URL=postgres://app:secret-one@127\.0\.0\.1:1/app\n\z`).MatchString(env) {
			t.Errorf(".env:\n%s", env)
		}
		htaccess := h.Shell(`cat public_html/.htaccess`)
		if !strings.HasPrefix(htaccess, "# BEGIN nullstack\n") || !strings.HasSuffix(htaccess, "# END nullstack\n\n# my line\nErrorDocument 404 /lost.html\n") {
			t.Errorf(".htaccess:\n%s", htaccess)
		}
		if keys := h.Shell(`cat .ssh/authorized_keys`); !strings.HasPrefix(keys, "# mine\n") || strings.Count(keys, "restrict,command=") != 2 || strings.Count(keys, "\n") != 4 {
			t.Errorf("authorized_keys:\n%s", keys)
		}
		if left := h.Shell(`find . -name '*null-*' -o -name .well-known`); left != "" {
			t.Errorf("left behind: %s", left)
		}
	})

	run("again", func(t *testing.T) {
		before := h.state()
		s := h.terminal("setup")
		s.Answer("Is this right?", "")
		s.Answer("Do all of this?", "yes") // it still asks for what is missing
		for _, name := range []string{"SMTP_URL", "BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY"} {
			s.Answer(name+":", "")
		}
		if code := s.End(); code != 0 || strings.Contains(s.Output(), "On the server") {
			t.Errorf("exit code %d\n%s", code, s.Output())
		}
		if after := h.state(); after != before {
			t.Errorf("a second run changed something:\n%s\n---- before ----\n%s", after, before)
		}
		for _, name := range []string{"SMTP_URL", "BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY"} {
			h.Shell(`echo "$1=x" >> apps/shop/.env`, name)
		}
		s = h.terminal("setup")
		s.Answer("Is this right?", "yes")
		s.Expect("there is nothing to change")
		if code := s.End(); code != 0 {
			t.Errorf("exit code %d\n%s", code, s.Output())
		}
		t.Log(s.Output())
	})

	run("a site that broke later", func(t *testing.T) {
		h.Shell(`cp public_html/.htaccess good; echo 'RewriteEngine Off' >> public_html/.htaccess`)
		s := h.terminal("setup")
		s.Answer("Is this right?", "yes")
		s.Expect("Visitors see an error now")
		s.Answer("Put the old state back? Type yes:", "no")
		s.Expect("nothing to change")
		if code := s.End(); code != 0 {
			t.Errorf("exit code %d\n%s", code, s.Output())
		}
		s = h.terminal("setup")
		s.Answer("Is this right?", "yes")
		s.Answer("Put the old state back? Type yes:", "yes")
		s.Expect("the web folder is as it was")
		if code := s.End(); code != 0 {
			t.Errorf("exit code %d\n%s", code, s.Output())
		}
		if got := h.Shell(`cat public_html/.htaccess; ls -A public_html`); got != "# my line\nErrorDocument 404 /lost.html.htaccess\nindex.html\n" {
			t.Errorf("the web folder has\n%s", got)
		}
	})

	run("a deploy.json that may be from somebody else", func(t *testing.T) {
		file := filepath.Join(h.root, "deploy.json")
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		write(t, h.root, "deploy.json", strings.Replace(string(content), `"hostName": "127.0.0.1"`, `"hostName": "elsewhere.invalid"`, 1))
		if out, err := exec.Command("git", "-C", h.root, "add", "-f", "deploy.json").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		s := h.terminal("setup")
		s.Expect("hosting (elsewhere.invalid)")
		s.Expect("leads hosting to 127.0.0.1")
		s.Expect("is in the git repository")
		s.Answer("Is this right? yes or no: ", "")
		s.Expect("Is this right? yes or no: ")
		s.Press("\x03")
		if code := s.End(); code != 130 {
			t.Errorf("exit code %d\n%s", code, s.Output())
		}
	})

	run("another server under the same name", func(t *testing.T) {
		h.Root(`rm /etc/ssh/ssh_host_*; ssh-keygen -A; kill -HUP "$(cat /run/sshd.pid)"`)
		s := h.terminal("env")
		if code := s.End(); code != 1 || !strings.Contains(s.Output(), "another key than the one you confirmed") {
			t.Errorf("exit code %d\n%s", code, s.Output())
		}
	})
}

func TestOnlyAPersonMayChangeAServer(t *testing.T) {
	root := newProject(t, fakeDev)
	for _, args := range [][]string{{"setup"}, {"setup", "--dry-run"}, {"env", "set", "SMTP_URL"}, {"env", "remove", "SMTP_URL"}} {
		cmd := null(t, root, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // without a terminal
		cmd.Stdin = strings.NewReader("yes\nyes\nyes\n")
		if code, _, stderr := finish(t, cmd); code != 2 || !strings.Contains(stderr, "a person has to do this in a terminal") {
			t.Errorf("null %v = %d, %q; want 2", args, code, stderr)
		}
	}
	for _, args := range [][]string{{"setup", "--yes"}, {"setup", "--dry-run", "x"}, {"env", "show"}, {"env", "set"}, {"env", "set", "SMTP_URL", "hunter2"}, {"env", "set", "SMTP_URL=hunter2"}, {"env", "remove", "SMTP_URL=hunter2"}} {
		code, _, stderr := finish(t, null(t, root, args...))
		if last := args[len(args)-1]; strings.Contains(last, "hunter2") && !strings.Contains(stderr, "history of your shell") {
			t.Errorf("null %v = %q", args, stderr)
		}
		if code != 2 || strings.Contains(stderr, "hunter2") {
			t.Errorf("null %v = %d, %q; want 2, and no value", args, code, stderr)
		}
	}
}

func TestEnv(t *testing.T) {
	h := newHosted(t)
	s := h.terminal("env")
	s.Expect("null setup prepares one")
	if code := s.End(); code != 1 {
		t.Errorf("exit code %d", code)
	}
	s = h.terminal("setup")
	h.answerQuestions(s)
	h.finishSetup(s)
	if code := s.End(); code != 0 {
		t.Fatalf("setup: exit code %d\n%s", code, s.Output())
	}

	// Without a terminal it can be listed, for an agent.
	cmd := h.null("env")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	code, stdout, stderr := finish(t, cmd)
	for _, want := range []string{"✓ APP_KEY            set\n", "✓ DATABASE_URL       set\n", "✗ SMTP_URL           missing\n", "– REDIS_URL          not set\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("no %q in\n%s", want, stdout)
		}
	}
	if code != 0 || stderr != "" || strings.Contains(stdout, "postgres:") || strings.Contains(stdout, "WEB_PORT") {
		t.Errorf("null env = %d, %q\n%s", code, stderr, stdout)
	}

	for name, want := range map[string]string{"SMTP_URI": "Did you mean SMTP_URL?", "PORT": "null setup makes it", "WEB_PORT": "null dev uses WEB_PORT", "LOG_FILE": "logs/app.log"} {
		s := h.terminal("env", "set", name)
		s.Expect(want)
		if code := s.End(); code != 1 {
			t.Errorf("env set %s: exit code %d", name, code)
		}
	}

	const secret = `smtp://ana:'hunter2'$x;y%5C%40@mail.example.com:587`
	s = h.terminal("env", "set", "SMTP_URL")
	s.Answer("SMTP_URL:", secret)
	s.Expect("saved on the server")
	s.Expect("No version is live yet")
	if code := s.End(); code != 0 || strings.Contains(s.Output(), "hunter2") {
		t.Errorf("exit code %d\n%s", code, s.Output())
	}
	if env := h.Shell(`cat apps/shop/.env`); !strings.Contains(env, "\nSMTP_URL="+secret+"\n") {
		t.Errorf(".env:\n%s", env)
	}

	// A DATABASE_URL is tried at once.
	cmd = h.null("env", "set", "DATABASE_URL")
	cmd.Stdin = strings.NewReader("postgres://app:hunter2@127.0.0.1:1/app")
	s = ptytest.Start(t, cmd)
	s.Expect("saved on the server")
	s.Expect("nothing listens at the server and port")
	if code := s.End(); code != 0 || strings.Contains(s.Output(), "hunter2") {
		t.Errorf("exit code %d\n%s", code, s.Output())
	}

	// With a version that is live: a value from a pipe, and a restart.
	h.GoLive(appFolder, "20261226-120000-abcdef1", "")
	pid := h.Shell(`pgrep -xf './app serve'`)
	cmd = h.null("env", "set", "SMTP_URL")
	cmd.Stdin = strings.NewReader("smtp://not-now\n")
	s = ptytest.Start(t, cmd)
	s.Answer("Restart it now? Type yes:", "no")
	s.End()
	s = h.terminal("env")
	s.Expect("settings have changed since the last good start of the app: null restart")
	s.End()
	cmd = h.null("env", "set", "SMTP_URL")
	cmd.Stdin = strings.NewReader("smtp://from-a-pipe\n")
	s = ptytest.Start(t, cmd)
	s.Answer("Restart it now? Type yes:", "yes")
	s.Expect("✓ Restart")
	s.Expect("shows it")
	if code := s.End(); code != 0 {
		t.Errorf("exit code %d\n%s", code, s.Output())
	}
	if env := h.Shell(`cat apps/shop/.env`); !strings.Contains(env, "\nSMTP_URL=smtp://from-a-pipe\n") {
		t.Errorf(".env:\n%s", env)
	}
	if after := h.Shell(`pgrep -xf './app serve'`); after == pid {
		t.Error("the app was not restarted")
	}
	cmd = h.null("env", "set", "SMTP_URL")
	cmd.Stdin = strings.NewReader("smtp://two\nlines\n")
	s = ptytest.Start(t, cmd)
	s.Expect("more than one line")
	if code := s.End(); code != 1 {
		t.Errorf("exit code %d", code)
	}

	cmd = h.null("env", "set", "SMTP_URL")
	cmd.Stdin = strings.NewReader("smtp://" + strings.Repeat("x", 70000))
	s = ptytest.Start(t, cmd)
	s.Expect("longer than 64 KB")
	if code := s.End(); code != 1 {
		t.Errorf("exit code %d", code)
	}

	// A new secret, but the web server keeps the old one, because the app does not start. Then
	// a restart alone would leave visitors with 403.
	visitors := func(when string) {
		t.Helper()
		res, err := h.Client.Get(h.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Errorf("%s visitors get %s", when, res.Status)
		}
	}
	cmd = h.null("env", "set", "SMTP_URL")
	cmd.Stdin = strings.NewReader("smtp://unusable\n")
	s = ptytest.Start(t, cmd)
	s.Answer("Restart it now? Type yes:", "no")
	s.End()
	s = h.terminal("env", "remove", "PROXY_SECRET")
	s.Answer("Remove PROXY_SECRET from the server? Type yes:", "yes")
	s.End()
	s = h.terminal("setup")
	s.Answer("Is this right?", "yes")
	s.Answer("Do all of this?", "yes")
	s.Expect("SMTP_URL is not an address")
	if code := s.End(); code != 1 {
		t.Errorf("setup: exit code %d\n%s", code, s.Output())
	}
	visitors("after the setup that failed")
	s = h.terminal("env")
	s.Expect("null setup changes both together")
	if s.End(); strings.Contains(s.Output(), "null restart") {
		t.Errorf("null env recommends a restart\n%s", s.Output())
	}
	cmd = h.null("env", "set", "SMTP_URL")
	cmd.Stdin = strings.NewReader("smtp://good\n")
	s = ptytest.Start(t, cmd)
	s.Expect("null setup changes both together")
	if code := s.End(); code != 0 || strings.Contains(s.Output(), "Restart it now") {
		t.Errorf("exit code %d\n%s", code, s.Output())
	}
	visitors("after null env set")
	s = h.terminal("restart")
	s.Expect("null setup changes both together")
	if code := s.End(); code != 1 {
		t.Errorf("restart: exit code %d", code)
	}
	visitors("after null restart")

	// Another secret for the web server.
	s = h.terminal("env", "remove", "PROXY_SECRET")
	s.Answer("Remove PROXY_SECRET from the server? Type yes:", "no")
	if code := s.End(); code != 1 || !strings.Contains(h.Shell(`cat apps/shop/.env`), "PROXY_SECRET=") {
		t.Errorf("exit code %d, or it is gone", code)
	}
	s = h.terminal("env", "remove", "PROXY_SECRET")
	s.Answer("Remove PROXY_SECRET from the server? Type yes:", "yes")
	s.Expect("Now run null setup")
	if code := s.End(); code != 0 {
		t.Errorf("exit code %d", code)
	}
	s = h.terminal("setup")
	s.Answer("Is this right?", "yes")
	s.Expect("restart the app")
	s.Answer("Do all of this?", "yes")
	s.Expect("shows the app")
	// Ctrl+C at a question for a hidden value.
	s.Expect("BACKUP_ENDPOINT:")
	s.Press("\x03")
	if code := s.End(); code != 130 {
		t.Errorf("exit code %d\n%s", code, s.Output())
	}
	if out, _ := exec.Command("pgrep", "-f", "null-[0-9]*/s -o ControlMaster=yes.*-p "+h.SSHPort).Output(); len(out) > 0 {
		t.Errorf("a login is left behind: %s", out)
	}
}
