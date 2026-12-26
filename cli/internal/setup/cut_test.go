package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server/servertest"
)

// breaking is a connection that is lost right after a call with this text in its input.
type breaking struct {
	Runner
	after string
	lost  bool
}

func (b *breaking) Run(ctx context.Context, stdin io.Reader, stdout io.Writer, command string) error {
	if b.lost {
		return &remote.Lost{}
	}
	input, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	b.lost = strings.Contains(string(input), b.after)
	return b.Runner.Run(ctx, strings.NewReader(string(input)), stdout, command)
}

// upTo does the steps before the one with this name.
func upTo(t *testing.T, s *Setup, name string) {
	t.Helper()
	steps, err := s.Steps()
	must(t, err)
	for _, step := range steps {
		if step.Name == name {
			return
		}
		_, err := step.Run(t.Context())
		must(t, err)
	}
	t.Fatalf("no step %s", name)
}

func wantError(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("err = %v, want %q", err, text)
	}
}

// TestCutOff: the connection breaks at a bad moment, and the next run has to notice.
func TestCutOff(t *testing.T) {
	r := newRig(t, servertest.Home+"/apps/shop")
	r.crontab()
	run := func(name string, f func(*testing.T)) {
		t.Run(name, func(t *testing.T) { r.t = t; r.reset(); f(t) })
	}
	state := func() string {
		return r.Shell(`stat -c '%a %n' public_html public_html/.htaccess public_html/start.php; cat public_html/.htaccess public_html/start.php; ls -A public_html`)
	}

	run("a web server that cannot read the closed folder", func(t *testing.T) {
		r.Root(`groupadd -f closed; chgrp closed /home/site/public_html; printf 'User www-data\nGroup www-data\n' > /etc/apache2/conf-enabled/who.conf; apache2ctl graceful; sleep 1`)
		defer r.Root(`chgrp site /home/site/public_html; rm /etc/apache2/conf-enabled/who.conf; apache2ctl graceful; sleep 1`)
		r.Write(servertest.WebFolder+"/index.html", "old", "644")
		for _, killed := range []bool{false, true} {
			s := r.look()
			s.Account.Conn = &breaking{Runner: r.conn, after: "'644' '-' '750'"}
			if err := apply(t.Context(), s, -1); err == nil {
				t.Fatal("no error after a lost connection")
			}
			if mode := r.Shell(`stat -c %a public_html`); mode != "750\n" {
				t.Fatalf("the web folder has mode %s in the middle of the try: this test tests nothing", mode)
			}
			if killed {
				r.Shell(`pkill -9 -f '[b]ash --noprofile' || true`)
				if notes := fmt.Sprint(r.look().Notes()); !strings.Contains(notes, "its old one again: 755") {
					t.Errorf("notes = %s", notes)
				}
			} else {
				for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
					if r.Shell(`stat -c %a public_html`) == "755\n" && r.Shell(`ls -A public_html`) == "index.html\n" {
						break
					}
				}
			}
			if status, body := r.get("/"); status != 200 || body != "old" {
				t.Errorf("killed %v: the site answers %d %q", killed, status, body)
			}
			if got := r.Shell(`stat -c %a public_html; ls -A public_html apps/shop | grep -e null -e tries -e well-known || true`); got != "755\n" {
				t.Errorf("killed %v: mode and leftovers = %q", killed, got)
			}
		}
	})

	run("before the address was checked", func(t *testing.T) {
		r.Write(servertest.WebFolder+"/.htaccess", "RewriteEngine Off\n", "644")
		r.Write(servertest.WebFolder+"/start.php", "<?php echo 'mine';", "640")
		before := state()
		upTo(t, r.look(), "Address")
		for range 2 { // the second time after a person has said no
			s := r.look()
			if notes := fmt.Sprint(s.Notes()); !strings.Contains(notes, "the web server answers ") {
				t.Errorf("notes = %s", notes)
			}
			if s.Broken() == "" {
				t.Fatal("a site that answers with an error is no reason to bring the old one back")
			}
		}
		_, err := r.look().Restore(t.Context())
		must(t, err)
		if after := state(); after != before {
			t.Errorf("after Restore:\n%s\n---- before ----\n%s", after, before)
		}
	})

	run("before the keys were tried", func(t *testing.T) {
		r.Root(`echo 'AcceptEnv *' > /etc/ssh/sshd_config.d/env.conf; kill -HUP "$(cat /run/sshd.pid)"; sleep 1`)
		defer r.Root(`rm /etc/ssh/sshd_config.d/env.conf; kill -HUP "$(cat /run/sshd.pid)"; sleep 1`)
		s := r.look()
		upTo(t, s, "Access")
		lines, err := s.lines()
		must(t, err)
		_, err = s.Account.call(t.Context(), "keys", append([]string{"add"}, lines...)...)
		must(t, err)
		wantError(t, apply(t.Context(), r.look(), -1), "set BASH_ENV")
		if got := r.Shell(`grep -c restrict .ssh/authorized_keys || true`); got != "0\n" {
			t.Errorf("%s keys without a limit are left", strings.TrimSpace(got))
		}
	})

	run("keys that the server does not accept", func(t *testing.T) {
		r.Root(`cp -p /home/site/.ssh/authorized_keys /home/site/.ssh/approved; echo 'AuthorizedKeysFile .ssh/approved' > /etc/ssh/sshd_config.d/0.conf; kill -HUP "$(cat /run/sshd.pid)"; sleep 1`)
		defer r.Root(`rm /etc/ssh/sshd_config.d/0.conf; kill -HUP "$(cat /run/sshd.pid)"; sleep 1`)
		wantError(t, apply(t.Context(), r.look(), -1), "does not accept it")
		r.wantProblem("does not accept it")
		// Only one of them is approved.
		r.Shell(`grep 'null-read' .ssh/authorized_keys >> .ssh/approved`)
		r.wantProblem("the deploy key is in")
		r.Shell(`grep 'null-deploy' .ssh/authorized_keys >> .ssh/approved`)
		r.setup()
		r.wantDone()
	})

	run("a file that cannot be read", func(t *testing.T) {
		others := "MAILTO=\"\"\n"
		r.Write(servertest.Home+"/crontab", others, "600")
		keys := r.Shell(`cat .ssh/authorized_keys`)
		a := r.setup().Account
		if got := r.Shell(`cat apps/shop/before-setup/crontab-*; cat apps/shop/before-setup/authorized_keys-*; stat -c %a apps/shop/before-setup/*-*`); got != others+keys+"600\n600\n" {
			t.Errorf("the copies are %q", got)
		}
		lines, err := r.look().lines()
		must(t, err)
		for file, change := range map[string]func() error{
			"apps/shop/.env": func() error { _, err := a.Set(t.Context(), "SMTP_URL", "smtp://x"); return err },
			".ssh/authorized_keys": func() error {
				_, err := a.call(t.Context(), "keys", append([]string{"add"}, lines...)...)
				return err
			},
			"public_html/.htaccess": func() error {
				_, err := a.call(t.Context(), "connect", "null-x", r.Shell(`sha256sum < /home/site/public_html/.htaccess | cut -d ' ' -f 1 | tr -d '\n'`), "644", "-", "-", "x", "x")
				return err
			},
		} {
			before := r.Root(`cat /home/site/` + file)
			mode := strings.TrimSpace(r.Shell(`stat -c %a "$1"`, file))
			r.Shell(`chmod 000 "$1"`, file)
			if err := change(); err == nil {
				t.Errorf("%s: no error", file)
			}
			s := &Setup{Root: r.root, Target: r.target, Keys: r.keys, Account: a, HTTP: r.client()}
			err := s.Look(t.Context())
			if said := fmt.Sprint(err, s.Notes()); !strings.Contains(said, "cannot read") {
				t.Errorf("%s: a look says %s", file, said)
			}
			if after := r.Root(`cat /home/site/` + file); after != before {
				t.Errorf("%s has changed to %q", file, after)
			}
			r.Shell(`chmod "$1" "$2"`, mode, file)
		}
	})

	run("in the middle of the script", func(t *testing.T) {
		a := r.setup().Account
		for _, end := range []string{"HALF=first'", "second'", "/dev/null", "exit"} {
			err := (&Account{Conn: cutting{r.conn, end}, Folder: a.Folder, Web: a.Web}).setRaw(t.Context())
			if got := r.Shell(`grep -c first apps/shop/.env || true`); got != "0\n" {
				t.Fatalf("cut behind %q, half a script was run: %v", end, err)
			}
		}
	})
}

func (a *Account) setRaw(ctx context.Context) error {
	_, err := a.call(ctx, "set", "HALF", "HALF=first's second")
	return err
}

// cutting is a connection that ends after the last place with this text.
type cutting struct {
	Runner
	behind string
}

func (c cutting) Run(ctx context.Context, stdin io.Reader, stdout io.Writer, command string) error {
	input, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	all := string(input)
	i := strings.LastIndex(all, c.behind)
	if i < 0 {
		panic("the input has no " + c.behind)
	}
	return c.Runner.Run(ctx, strings.NewReader(all[:i+len(c.behind)]), stdout, command)
}

// TestSiteStays: a site that people see is not replaced by an empty page.
func TestSiteStays(t *testing.T) {
	r := newRig(t, servertest.Home+"/apps/shop")
	later := func() *Setup {
		s := r.look()
		s.Later = s.ShowsSite()
		return s
	}
	if later().Later {
		t.Error("an empty folder shows a site")
	}
	r.Write(servertest.WebFolder+"/index.html", "old", "644")
	before := r.Shell(`stat -c '%a %n' public_html; ls -A public_html`)
	s := later()
	if !s.Later || s.Site() != "index.html" {
		t.Fatalf("Later = %v, Site = %q", s.Later, s.Site())
	}
	must(t, apply(t.Context(), s, -1))
	if status, body := r.get("/"); status != 200 || body != "old" {
		t.Errorf("the site answers %d %q", status, body)
	}
	if after := r.Shell(`stat -c '%a %n' public_html; ls -A public_html`); after != before {
		t.Errorf("the web folder is now %q", after)
	}
	steps, err := later().Steps()
	must(t, err)
	if len(steps) != 0 {
		t.Errorf("another run would do %v", steps)
	}

	// The wrong folder shows in the first run.
	r.target.WebFolder = servertest.Home + "/other"
	r.Shell(`mkdir other; echo x > other/index.html`)
	wantError(t, apply(t.Context(), later(), -1), "does not show the files in")
	if left := r.Shell(`ls -A other`); left != "index.html\n" {
		t.Errorf("left behind: %q", left)
	}
	r.target.WebFolder = servertest.WebFolder

	r.GoLive(r.base, "20261226-120000-abcdef1")
	if s = later(); s.Later {
		t.Error("with a live version it still waits")
	}
	must(t, apply(t.Context(), s, -1))
	if status, body := r.get("/"); status != 200 || !strings.Contains(body, "20261226-120000-abcdef1") {
		t.Errorf("the app answers %d %q", status, body)
	}
	r.wantDone()
}

func TestLinks(t *testing.T) {
	r := newRig(t, servertest.Home+"/apps/shop")
	a := r.setup().Account
	r.Shell(`mv apps/shop/.env env; ln -s ../../env apps/shop/.env`)
	r.wantProblem(".env is a link")
	_, err := a.Set(t.Context(), "SMTP_URL", "smtp://x")
	wantError(t, err, "is a link")
	r.Shell(`rm apps/shop/.env; mv env apps/shop/.env; mv .ssh/authorized_keys .ssh/k; ln -s nowhere .ssh/authorized_keys`)
	r.wantProblem("a link to a file that does not exist")
	_, err = a.call(t.Context(), "keys", "add", "x")
	wantError(t, err, "does not exist")
	if got := r.Shell(`readlink .ssh/authorized_keys`); got != "nowhere\n" {
		t.Errorf("the link is now %q", got)
	}
}

func TestThisProject(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	git("init", "-q")
	s := &Setup{Root: root}
	if s.ignored() || Tracked(root) {
		t.Error("deploy.json is ignored or tracked in an empty repository")
	}

	// A link could lead to any file of the person.
	outside := filepath.Join(t.TempDir(), "config")
	must(t, os.WriteFile(outside, []byte("mine\n"), 0o600))
	must(t, os.Symlink(outside, filepath.Join(root, ".gitignore")))
	_, err := s.saveHere(false)
	wantError(t, err, "not a normal file")
	if content, _ := os.ReadFile(outside); string(content) != "mine\n" {
		t.Errorf("the file behind the link is now %q", content)
	}

	must(t, os.WriteFile(filepath.Join(root, remote.TargetFile), []byte("{}"), 0o600))
	git("add", remote.TargetFile)
	if !Tracked(root) || !s.ignored() {
		t.Error("a tracked deploy.json is not noticed, or gets a line in .gitignore")
	}
}

// endless is a server that never stops writing.
type endless struct{}

func (endless) Run(_ context.Context, _ io.Reader, stdout io.Writer, _ string) error {
	for range 1 << 20 {
		if _, err := stdout.Write([]byte(strings.Repeat("x", 1024))); err != nil {
			return err
		}
	}
	return nil
}

func TestTooMuch(t *testing.T) {
	if _, _, err := (&Account{Conn: endless{}}).List(t.Context()); !errors.Is(err, remote.ErrTooMuch) {
		t.Errorf("err = %v", err)
	}
}
