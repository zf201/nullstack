package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/zf201/nullstack/cli/internal/ptytest"
	"github.com/zf201/nullstack/cli/internal/remote"
)

func TestOnlyAPersonMayDeploy(t *testing.T) {
	root := newProject(t, fakeDev)
	for _, args := range [][]string{{"deploy"}, {"rollback"}, {"restart"}, {"stop"}, {"restore", "backups/a.dump"}} {
		cmd := null(t, root, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // without a terminal
		cmd.Stdin = strings.NewReader("shop\nshop\nyes\n")
		if code, _, stderr := finish(t, cmd); code != 2 || !strings.Contains(stderr, "a person has to do this in a terminal") {
			t.Errorf("null %v = %d, %q; want 2", args, code, stderr)
		}
	}
	// A program gets JSON, whatever happens.
	for _, test := range []struct {
		dir, says string
		args      []string
	}{
		{root, "settings", []string{"status", "--json"}},
		{root, "does not take", []string{"status", "--json", "x"}},
		{t.TempDir(), "project", []string{"status", "--json"}},
	} {
		code, stdout, stderr := finish(t, null(t, test.dir, test.args...))
		var got map[string]any
		if err := json.Unmarshal([]byte(stdout), &got); err != nil || code == 0 || stderr == "" || !strings.Contains(fmt.Sprint(got["error"]), test.says) {
			t.Errorf("null %v = %d, %q, %q", test.args, code, stdout, stderr)
		}
		t.Logf("%s", stdout)
	}
	for _, args := range [][]string{{"deploy", "--yes"}, {"rollback", "shop"}, {"restart", "--force"}, {"stop", "--yes"}, {"restore", "--yes"}, {"restore", "a", "b"}, {"restore", "--keep-jobs"}, {"status", "x"}, {"logs", "x"}, {"logs", "0"}, {"logs", "5001"}, {"logs", "5", "6"}} {
		if code, _, stderr := finish(t, null(t, root, args...)); code != 2 || stderr == "" {
			t.Errorf("null %v = %d, %q; want 2 and why", args, code, stderr)
		}
	}
}

// shop is a hosted project whose app is the stand-in, built by null deploy itself.
type shop struct {
	*hosted
	network *network
	broken  string
	names   []string // of the migrations
}

// newShop prepares the account with null setup. stageServer makes the waits there short.
func newShop(t *testing.T) *shop {
	t.Helper()
	s := &shop{hosted: newHosted(t)}
	s.network = newNetwork(t, s.SSHPort)
	config, err := os.ReadFile(s.config)
	if err != nil {
		t.Fatal(err)
	}
	write(t, s.home, "ssh_config", strings.Replace(string(config), "Port "+s.SSHPort, "Port "+s.network.port, 1))
	s.SSHPort = s.network.port
	ignore, err := os.ReadFile(filepath.Join(templateFolder(t), ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, s.root, ".gitignore", string(ignore))
	s.commit("First")
	session := s.terminal("setup")
	s.answerQuestions(session)
	s.finishSetup(session)
	if code := session.End(); code != 0 {
		t.Fatalf("setup: exit code %d\n%s", code, session.Output())
	}
	return s
}

func (s *shop) git(args ...string) string {
	s.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", s.root, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes the app as it is now, and returns the version that a deploy gives it.
func (s *shop) commit(subject string) (version string) {
	s.t.Helper()
	source, err := os.ReadFile("../../internal/server/testdata/app/main.go")
	if err != nil {
		s.t.Fatal(err)
	}
	code := strings.Replace(string(source), `var version, broken = "dev", ""`, fmt.Sprintf(`var version, broken = "dev", %q`, s.broken), 1)
	code = strings.Replace(code, `var migrations = ""`, fmt.Sprintf(`var migrations = %q`, strings.Join(s.names, " ")), 1)
	write(s.t, s.root, "cmd/app/main.go", code)
	s.git("add", "-A")
	s.git("commit", "-q", "--allow-empty", "-m", subject)
	hash := s.git("rev-parse", "HEAD")
	var seconds int64
	fmt.Sscan(s.git("show", "-s", "--format=%ct", "HEAD"), &seconds)
	return time.Unix(seconds, 0).UTC().Format("20060102-150405") + "-" + hash[:12]
}

func (s *shop) migration(name, content string) {
	s.t.Helper()
	write(s.t, s.root, "db/migrations/"+name, content)
	s.names = append(s.names, name)
}

// ready makes settings.go one that production accepts.
func (s *shop) ready() {
	s.t.Helper()
	file := filepath.Join(s.root, "internal/settings/settings.go")
	content, err := os.ReadFile(file)
	if err != nil {
		s.t.Fatal(err)
	}
	text := strings.ReplaceAll(string(content), "@example.com", "@shop.test")
	text = strings.Replace(text, "UsesBackups = true", "UsesBackups = false", 1)
	write(s.t, s.root, "internal/settings/settings.go", text)
}

// agree answers what every deploy and rollback asks.
func agree(session *ptytest.Session) {
	session.Answer("Type shop to ", "shop")
	session.Answer("Enter passphrase", passphrase)
}

// ends checks how a session ended, and that it says all of this.
func (s *shop) ends(session *ptytest.Session, code int, says ...string) {
	s.t.Helper()
	got := session.End()
	s.t.Log(session.Output())
	if got != code {
		s.t.Errorf("exit code %d, want %d", got, code)
	}
	for _, text := range says {
		if !strings.Contains(session.Output(), text) {
			s.t.Errorf("it does not say %q", text)
		}
	}
	if strings.Contains(session.Output(), passphrase) {
		s.t.Error("the passphrase is on the screen")
	}
}

func (s *shop) live() string {
	s.t.Helper()
	return s.Shell(`cd apps/shop; v=$(readlink app); v=${v#releases/}; printf %s "${v%/app}"`)
}

// Clients have to read each answer to its end. Docker Desktop has 10,536 ports for its side of
// the connections, and those that are closed before use them up: then requests end with EOF.

// visitors ask for a page all the time, until stop, which returns how many did and how many
// got something else than the app.
func (s *shop) visitors() (stop func() (asked, failed int64)) {
	var n, bad atomic.Int64
	var over atomic.Bool
	var all sync.WaitGroup
	for range 3 {
		all.Go(func() {
			for !over.Load() {
				res, err := s.Client.Get(s.URL + "/things")
				n.Add(1)
				if err != nil {
					bad.Add(1)
					continue
				}
				body, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode != 200 || !strings.Contains(string(body), `"version"`) {
					bad.Add(1)
				}
				time.Sleep(3 * time.Millisecond)
			}
		})
	}
	return func() (int64, int64) { over.Store(true); all.Wait(); return n.Load(), bad.Load() }
}

// smooth fails if visitors noticed a change of versions. A few requests can be lost when a
// listener closes, see the tests of remote.sh.
func (s *shop) smooth(what string, stop func() (int64, int64)) {
	s.t.Helper()
	asked, failed := stop()
	s.t.Logf("%s: %d requests, %d failed", what, asked, failed)
	if failed > 3 || asked < 50 {
		s.t.Errorf("%s: %d of %d requests failed", what, failed, asked)
	}
}

// TestUnattendedDeploy is what a coding agent can do after a person has allowed it.
func TestUnattendedDeploy(t *testing.T) {
	s := newShop(t)
	alone := func(want int, says ...string) {
		t.Helper()
		cmd := s.null("deploy", "--unattended")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // without a terminal
		code, stdout, stderr := finish(t, cmd)
		t.Logf("%s%s", stdout, stderr)
		if code != want {
			t.Fatalf("exit code %d, want %d", code, want)
		}
		for _, text := range says {
			if !strings.Contains(stdout+stderr, text) {
				t.Errorf("it does not say %q", text)
			}
		}
	}
	s.ready()
	s.migration("00001_base.sql", "CREATE TABLE a ();\n")
	first := s.commit("The first version")
	alone(1, "a person has to deploy")
	session := s.terminal("setup", "--unattended")
	session.Answer("Is this right?", "yes")
	s.ends(session, 1, "has a passphrase")

	folders, err := filepath.Glob(filepath.Join(s.home, ".config/nullstack/*/deploy*"))
	if err != nil || len(folders) != 2 {
		t.Fatalf("the deploy key: %v, %v", folders, err)
	}
	for _, file := range folders {
		os.Remove(file)
	}
	session = s.terminal("setup", "--unattended")
	session.Answer("Is this right?", "yes")
	session.Expect("WITHOUT a passphrase")
	session.Answer("Do all of this? Type yes:", "yes")
	session.Answer("SMTP_URL:", "")
	s.ends(session, 0)

	alone(0, "Live: "+first)
	s.migration("00002_more.sql", "CREATE TABLE b ();\n")
	second := s.commit("With a migration")
	alone(0, "00002_more.sql", "Backup", "Live: "+second)
	if got := s.live(); got != second {
		t.Errorf("%s is live, want %s", got, second)
	}

	session = s.terminal("stop")
	session.Answer("Stop it now?", "yes")
	s.ends(session, 0)
	s.commit("While a person has stopped the app")
	alone(1, "A person has stopped the app", "nothing was sent to the server")
	if got := s.live(); got != second {
		t.Errorf("%s is live, want %s", got, second)
	}
}

func TestDeploy(t *testing.T) {
	s := newShop(t)
	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, func(t *testing.T) { s.t = t; f(t) }) {
			t.FailNow() // each one builds on those before
		}
	}
	var first, second string

	step("what this computer can find", func(t *testing.T) {
		write(t, s.root, "new.txt", "not committed")
		s.ends(s.terminal("deploy"), 1, "new.txt", "git stash -u")
		os.Remove(filepath.Join(s.root, "new.txt"))
		s.ends(s.terminal("deploy"), 1, "MailFrom, AlertEmail, BackupPublicKey")
		s.ready()
		s.migration("00001_\x1b[2J.sql", "")
		s.commit("A name that steers the terminal")
		s.ends(s.terminal("deploy"), 1, `00001_\x1b[2J.sql`, "rename it")
		os.Remove(filepath.Join(s.root, "db/migrations", s.names[0]))
		s.names = nil
		s.commit("Without it")
		s.git("update-index", "--add", "--cacheinfo", "160000,"+s.git("rev-parse", "HEAD")+",vendored")
		s.git("commit", "-q", "-m", "A submodule")
		os.Mkdir(filepath.Join(s.root, "vendored"), 0o755) // as git leaves it after a clone
		s.ends(s.terminal("deploy"), 1, "submodules", "vendored")
		os.Remove(filepath.Join(s.root, "vendored"))
		write(t, s.root, "cmd/dev/main.go", strings.Replace(fakeDev, `case "fail":`, `case "fail", "check":`, 1))
		s.commit("A check that fails")
		s.ends(s.terminal("deploy"), 1, "null check does not pass")
		write(t, s.root, "cmd/dev/main.go", strings.Replace(fakeDev, `case "fail":`, "case \"check\":\n\t\tos.WriteFile(\"changed.txt\", nil, 0o644)\n\tcase \"fail\":", 1))
		s.commit("A check during which somebody works")
		s.ends(s.terminal("deploy"), 1, "changed.txt")
		os.Remove(filepath.Join(s.root, "changed.txt"))
		write(t, s.root, "cmd/dev/main.go", fakeDev)
		if s.Shell(`ls apps/shop`) != "remote.sh\nrun.sh\n" && s.Shell(`ls -d apps/shop/releases 2>/dev/null || true`) != "" {
			t.Error("something was uploaded")
		}
	})

	step("a person who does not agree", func(t *testing.T) {
		s.migration("00001_base.sql", "CREATE TABLE a ();\n")
		first = s.commit("The \x1b[31mfirst version")
		for _, answer := range []string{"yes", "Shop", ""} {
			session := s.terminal("deploy")
			session.Answer("Type shop to ", answer)
			s.ends(session, 1, "nothing was changed")
		}
		if got := s.Shell(`ls -d apps/shop/releases 2>/dev/null || true`); got != "" {
			t.Error("something was uploaded")
		}
	})

	step("the first deploy", func(t *testing.T) {
		session := s.terminal("deploy")
		session.Expect("1 migration, after a backup")
		session.Expect("00001_base.sql")
		session.Answer("Type shop to ", "shop")
		session.Answer("Enter passphrase", "wrong")
		session.Answer("Enter passphrase", passphrase)
		s.ends(session, 0, "git push", "✓ Upload", "✓ Backup", "1 migration applied", "✓ Go live", s.URL+" shows it", "Live: "+first)
		if s.live() != first {
			t.Errorf("live is %s, want %s", s.live(), first)
		}
		if strings.Contains(session.Output(), "\x1b[31mfirst") {
			t.Error("the subject of a commit steers the terminal")
		}
		s.ends(s.terminal("deploy"), 0, "live already")
	})

	step("status and logs without a person", func(t *testing.T) {
		alone := func(args ...string) (int, string, string) {
			t.Helper()
			cmd := s.null(args...)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			code, stdout, stderr := finish(t, cmd)
			t.Logf("null %v = %d\n%s%s", args, code, stdout, stderr)
			return code, stdout, stderr
		}
		if code, stdout, _ := alone("status"); code != 0 || !strings.Contains(stdout, first) || !strings.Contains(stdout, "has all migrations") || !strings.Contains(stdout, "shows this version") {
			t.Error("the status is not good")
		}
		code, stdout, _ := alone("status", "--json")
		var st map[string]any
		if err := json.Unmarshal([]byte(stdout), &st); err != nil || code != 0 || st["live"] != first || st["running"] != true || st["addressProblem"] != "" || st["error"] != "" || st["app"].(map[string]any)["database"] != "ok" {
			t.Errorf("status --json: %v", err)
		}
		s.network.down.Store(true)
		code, stdout, _ = alone("status", "--json")
		s.network.down.Store(false)
		if st = nil; json.Unmarshal([]byte(stdout), &st) != nil || code != 1 || len(st) != 1 || st["error"] == "" {
			t.Errorf("status --json without a server: %d, %q", code, stdout)
		}
		s.Shell(`cd apps/shop && printf '%s\n' '{"time":"2026-12-24T17:00:07.06+01:00","level":"ERROR","msg":"oh no","input":"\u001b[2J"}' '{"time":"2026-12-24T17:00:08.06+01:00","level":"INFO","msg":"request","method":"GET","route":"/x","status":502,"durationMs":1}' '{"time":"2026-12-24T17:00:09.06+01:00","level":"INFO","msg":"fine"}' "$(printf 'panic \033[2J')" >> logs/app.log`)
		if code, stdout, _ := alone("logs"); code != 0 || !strings.Contains(stdout, `"msg":"fine"`) || !strings.Contains(stdout, `panic \x1b[2J`) || strings.Contains(stdout, "\x1b") {
			t.Error("the log is not as it should be")
		}
		if _, stdout, _ := alone("logs", "1"); stdout != `panic \x1b[2J`+"\n" {
			t.Errorf("one line: %q", stdout)
		}
		if _, stdout, _ := alone("logs", "--errors"); strings.Count(stdout, "\n") != 3 || strings.Contains(stdout, "fine") {
			t.Errorf("errors: %q", stdout)
		}
		session := s.terminal("logs", "--follow", "2")
		session.Expect("fine")
		session.Expect(`panic \x1b[2J`)
		s.Shell(`cd apps/shop && echo '{"time":"2026-12-24T17:00:10+01:00","level":"WARN","msg":"later"}' >> logs/app.log`)
		session.Expect("! later")
		s.network.down.Store(true)
		s.network.cut()
		session.Expect("trying again")
		s.network.down.Store(false)
		s.Shell(`cd apps/shop && echo '{"time":"2026-12-24T17:00:11+01:00","level":"INFO","msg":"after the break"}' >> logs/app.log`)
		session.Expect("after the break")
		session.Press("\x03")
		s.ends(session, 0)
		if strings.Count(session.Output(), "later") != 1 || strings.Contains(session.Output(), "oh no") {
			t.Error("a line is there twice, or one that was not asked for")
		}
	})

	step("a second version with a migration", func(t *testing.T) {
		s.migration("00002_drop.sql", "-- safe: the first version never reads it\nDROP TABLE b;\n")
		second = s.commit("Second")
		stop := s.visitors()
		session := s.terminal("deploy")
		session.Expect("00002_drop.sql")
		session.Expect("marked as safe: the first version never reads it")
		agree(session)
		s.ends(session, 0, "Second", "To go back to "+first)
		s.smooth("second deploy", stop)
		if s.live() != second {
			t.Errorf("live is %s", s.live())
		}
	})

	step("a version that crashes", func(t *testing.T) {
		s.broken = "crash"
		s.commit("Crashes")
		stop := s.visitors()
		session := s.terminal("deploy")
		session.Expect("no migrations")
		agree(session)
		s.ends(session, 1, "cannot start", "Live is still "+second, "This deploy has not changed the database", "Correct the code")
		s.smooth("crash", stop)
	})

	step("a migration that fails", func(t *testing.T) {
		s.broken = "second-migration"
		s.migration("00003_good.sql", "")
		s.migration("00004_bad.sql", "")
		s.commit("Bad migration")
		stop := s.visitors()
		session := s.terminal("deploy")
		agree(session)
		s.ends(session, 1, "00004_bad.sql failed", "Live is still "+second, "changed, up to the migration that failed: 00003_good.sql.")
		s.smooth("bad migration", stop)

		// The second try knows that one of the two is applied.
		session = s.terminal("deploy")
		session.Expect("1 migration, after a backup")
		session.Answer("Type shop to ", "no")
		s.ends(session, 1)
	})

	step("somebody else deploys", func(t *testing.T) {
		s.broken = ""
		s.commit("Late")
		session := s.terminal("deploy")
		session.Expect("Type shop to ")
		s.GoLive(appFolder, "20270101-120000-abcdef1", "")
		session.Type("shop")
		session.Answer("Enter passphrase", passphrase)
		s.ends(session, 1, "20270101-120000-abcdef1 is live now, and you have agreed to replace "+second, "Live is now 20270101-120000-abcdef1", "has not changed the database")

		// And one whose commit is not here.
		session = s.terminal("deploy")
		session.Expect("git fetch")
		session.Answer("Type shop to ", "no")
		s.ends(session, 1)
	})

	step("rollback and restart", func(t *testing.T) {
		stop := s.visitors()
		session := s.terminal("rollback")
		session.Expect(second)
		session.Answer("Type shop to ", "yes")
		s.ends(session, 1, "nothing was changed")
		session = s.terminal("rollback")
		agree(session)
		s.ends(session, 0, "Live: "+second, "git fetch")
		if s.live() != second {
			t.Errorf("live is %s", s.live())
		}
		s.ends(s.terminal("rollback"), 1, "knows no version before")

		pid := s.Shell(`pgrep -xf './app serve'`)
		session = s.terminal("restart")
		session.Answer("Restart it now? Type yes:", "yes")
		s.ends(session, 0, "✓ Restart", "shows it")
		if s.Shell(`pgrep -xf './app serve'`) == pid {
			t.Error("the app was not restarted")
		}
		s.smooth("rollback and restart", stop)

		s.Shell(`cd apps/shop && cp -p .env .env.good && echo SMTP_URL=unusable >> .env`)
		session = s.terminal("restart")
		session.Answer("Restart it now? Type yes:", "no")
		s.ends(session, 1, "nothing was changed")
		session = s.terminal("restart")
		session.Answer("Restart it now? Type yes:", "yes")
		s.ends(session, 1, "SMTP_URL is not an address", "null env set")
		s.Shell(`cd apps/shop && mv .env.good .env`)
	})
	step("a server that null setup has to bring up to date first", func(t *testing.T) {
		pid := s.Shell(`pgrep -xf './app serve'`)
		s.commit("Not yet")
		for _, test := range []struct{ change, undo, says string }{
			{`cp -p .env good; sed -i 's/^PROXY_SECRET=.*/PROXY_SECRET=another-secret-another-secret-another/' .env`, `mv good .env`, "null setup changes both together"},
			{`cp -p run.sh good; echo '# older' >> run.sh`, `mv good run.sh`, "null setup brings them up to date"},
		} {
			s.Shell(`cd apps/shop; ` + test.change + `; echo ` + second + ` > previous.good; mv previous previous.was 2> /dev/null; ls releases | grep -v ` + second + ` | tail -n 1 > previous`)
			before := s.Shell(`ls apps/shop/releases`)
			for command, says := range map[string]string{"deploy": "othing was sent", "rollback": "othing was changed", "restart": "was not restarted"} {
				session := s.terminal(command)
				s.ends(session, 1, says, test.says)
				s.doesNotSay(session, "another-secret", "Type ")
			}
			code, stdout, _ := finish(t, s.null("status"))
			if code != 0 || !strings.Contains(stdout, second) || !strings.Contains(stdout, test.says) {
				t.Errorf("status = %d\n%s", code, stdout)
			}
			if code, _, stderr := finish(t, s.null("logs", "1")); code != 0 {
				t.Errorf("logs = %d, %s", code, stderr)
			}
			if s.Shell(`ls apps/shop/releases`) != before || s.Shell(`pgrep -xf './app serve'`) != pid || s.live() != second {
				t.Error("something was changed")
			}
			s.Shell(`cd apps/shop; ` + test.undo + `; rm -f previous previous.good; mv previous.was previous 2> /dev/null || true`)
		}
	})

	step("the same version with other content", func(t *testing.T) {
		version := s.commit("Built elsewhere")
		s.Shell(`cd apps/shop && mkdir "releases/$1" && echo other > "releases/$1/app" && chmod 700 "releases/$1/app" && sha256sum < "releases/$1/app" | cut -d ' ' -f 1 > "releases/$1/app.sha256"`, version)
		session := s.terminal("deploy")
		agree(session)
		s.ends(session, 1, "with other content", "--allow-empty", "Live is still "+second)
	})

	step("after a version whose commit is not here", func(t *testing.T) {
		s.GoLive(appFolder, "20270202-120000-abcdef1", "")
		version := s.commit("Afterwards")
		session := s.terminal("deploy")
		session.Expect("not known yet")
		agree(session)
		session.Expect("also needs 1 migration")
		session.Expect("00004_bad.sql")
		session.Answer("Type shop to apply", "no")
		s.ends(session, 1, "stopped. The new version stays")
		session = s.terminal("deploy") // now it is on the server, which knows
		session.Expect("1 migration, after a backup")
		agree(session)
		s.ends(session, 0, "Live: "+version)

		// Reading may take longer than the login lives, so it needs the passphrase again.
		s.GoLive(appFolder, "20270203-120000-abcdef2", "")
		s.migration("00005_more.sql", "")
		version = s.commit("More")
		session = s.terminal("deploy")
		agree(session)
		session.Answer("Type shop to apply", "shop")
		session.Answer("Enter passphrase", passphrase)
		s.ends(session, 0, "Live: "+version)
		s.doesNotSay(session, "The connection broke")
	})

	step("a setting that is only wrong when it is live", func(t *testing.T) {
		live := s.live()
		before := s.Shell(`cat apps/shop/previous`) // another version, which must not come back
		if before == live+"\n" {
			t.Fatal("there is no other version before it")
		}
		stays := func() {
			t.Helper()
			if got := s.live(); got != live || s.Shell(`cat apps/shop/previous`) != before {
				t.Errorf("live is %s, want %s and the same version before it", got, live)
			}
		}
		set := func(value string) *ptytest.Session {
			cmd := s.null("env", "set", "SMTP_URL")
			cmd.Stdin = strings.NewReader(value + "\n")
			session := ptytest.Start(t, cmd)
			session.Answer("Restart it now? Type yes:", "yes")
			return session
		}
		problem := []string{"does not start, and nothing runs now", "refuses the password", "Visitors get no app until this is corrected", "same version stays live", "null env set <NAME>, and then null restart"}
		session := set("smtp://only-on-trial")
		s.ends(session, 1, append(problem, "he settings are saved, but")...)
		s.doesNotSay(session, "goes on with", "What runs goes on", "put back")
		stays()
		s.ends(s.terminal("env"), 0, "have changed since the last good start")
		session = s.terminal("restart")
		session.Answer("Restart it now? Type yes:", "yes")
		s.ends(session, 1, problem...)
		stays()
		s.ends(set("smtp://good"), 0, "✓ Restart", live)
		stays()
		s.ends(s.terminal("status"), 0, "shows this version")
	})
}

// The tests run null as a program of its own, so its times come from the environment.
func init() {
	for name, limit := range map[string]*time.Duration{"BUSY_FOR": &busyFor, "OWN_FOR": &ownFor} {
		if d, err := time.ParseDuration(os.Getenv(name)); err == nil {
			*limit = d
		}
	}
}

// doesNotSay fails if a session has claimed one of these.
func (s *shop) doesNotSay(session *ptytest.Session, texts ...string) {
	s.t.Helper()
	for _, text := range texts {
		if strings.Contains(session.Output(), text) {
			s.t.Errorf("it says %q", text)
		}
	}
}

// Only the server knows whether the database has changed. Without its answer null must not
// say that a migration may be edited: it may be applied a second later.
func TestLostInAMigration(t *testing.T) {
	t.Setenv("OWN_FOR", "9s")
	s := newShop(t)
	s.ready()
	s.commit("First")
	// A program that knows the passphrase does not get asked: a person has to type it.
	write(t, s.home, "askpass", "#!/bin/sh\ntouch "+filepath.Join(s.home, "asked")+"\necho '"+passphrase+"'\n")
	if err := os.Chmod(filepath.Join(s.home, "askpass"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_ASKPASS", filepath.Join(s.home, "askpass"))
	t.Setenv("SSH_ASKPASS_REQUIRE", "force")
	t.Setenv("DISPLAY", ":0")
	session := s.terminal("deploy")
	agree(session)
	s.ends(session, 0)
	if _, err := os.Stat(filepath.Join(s.home, "asked")); err == nil {
		t.Error("ssh took the passphrase from a program")
	}

	hold := func() { s.Shell(`touch apps/shop/hold`) }
	free := func() {
		s.Shell(`rm apps/shop/hold; for i in $(seq 100); do pgrep -xf 'releases/[^ ]+/app migrate' > /dev/null || exit 0; sleep .1; done; exit 1`)
	}
	cutInMigration := func() *ptytest.Session {
		session := s.terminal("deploy")
		agree(session)
		session.Expect("✓ Backup")
		s.Shell(`for i in $(seq 300); do pgrep -xf 'releases/[^ ]+/app migrate' > /dev/null && exit; sleep .1; done; exit 1`)
		s.network.cut()
		session.Expect("The connection broke")
		session.Expect("answers again")
		return session
	}
	unknown := []string{"Whether the database has changed is not known", "Do not change the files of these migrations", "null deploy of the same commit"}
	wrong := []string{"database was not changed", "has not changed the database", "may be changed"}

	s.broken = "held-migrate"
	s.migration("00001_slow.sql", "")
	s.commit("Slow")
	hold()
	session = cutInMigration()
	for range 3 {
		session.Answer("Enter passphrase", "wrong")
	}
	s.ends(session, 1, append(unknown, "00001_slow.sql")...)
	s.doesNotSay(session, wrong...)
	free()

	// The right passphrase, but its own migration takes longer than null waits.
	s.migration("00002_slow.sql", "")
	version := s.commit("Slower")
	hold()
	session = cutInMigration()
	session.Answer("Enter passphrase", passphrase)
	session.Expect("what the lost connection had begun")
	session.Expect("Ctrl+C is safe")
	logins := s.network.logins.Load()
	s.ends(session, 1, append(unknown, "another deploy is running")...)
	s.doesNotSay(session, wrong...)
	if n := s.network.logins.Load() - logins; n > 2 { // one for the waiting, one for the last look
		t.Errorf("%d logins while it waited", n)
	}
	free()

	// Ctrl+C does not end the migration, so it warns too.
	s.migration("00003_slow.sql", "")
	version = s.commit("Slowest")
	hold()
	session = cutInMigration()
	session.Answer("Enter passphrase", passphrase)
	session.Expect("Ctrl+C is safe")
	session.Press("\x03")
	s.ends(session, 130, append(unknown[:2:2], "00003_slow.sql")...)
	free()

	// What the message promises.
	session = s.terminal("deploy")
	session.Expect("no migrations")
	agree(session)
	s.ends(session, 0, "Live: "+version)
}

// The person has agreed to one change. While null waits for the deploy of somebody else, that
// deploy makes it another one.
func TestSomebodyElseDuringTheWait(t *testing.T) {
	s := newShop(t)
	s.ready()
	const first, second, third, fourth = "20270101-120000-abcdef1", "20270102-120000-abcdef2", "20270103-120000-abcdef3", "20270104-120000-abcdef4"
	for _, version := range []string{first, second} {
		s.GoLive(appFolder, version, "")
	}
	// It has the lock until the file is gone, and then leaves another version live.
	deploys := func(version, before string) {
		s.Shell(`cd apps/shop; touch hold; (flock 9; while [ -e hold ]; do sleep .1; done; echo "$2" > previous; ln -sfn "releases/$1/app" app) 9>> deploy.lock > /dev/null 2>&1 &
			for i in $(seq 50); do flock -n deploy.lock true 2> /dev/null || exit 0; sleep .1; done`, version, before)
	}
	for _, test := range []struct{ command, version, before string }{{"rollback", third, second}, {"deploy", fourth, third}} {
		if test.command == "deploy" {
			s.commit("Mine")
		}
		deploys(test.version, test.before)
		session := s.terminal(test.command)
		agree(session)
		session.Expect("Another deploy, or a restore, is running")
		s.Shell(`rm apps/shop/hold`)
		s.ends(session, 1, "omebody else has deployed in the meantime: "+test.version+" is live now", "At this moment "+test.version+" is live", "Talk to them")
		s.doesNotSay(session, "✓ Go", "shows it")
		if s.live() != test.version {
			t.Errorf("%s: live is %s, want %s of the other person", test.command, s.live(), test.version)
		}
	}

	// A restart is for whatever is live, so it goes on, and names the right version.
	s.Shell(`cd apps/shop; echo "$2" > previous; ln -sfn "releases/$1/app" app`, second, first) // both are on the server
	deploys(first, second)
	session := s.terminal("restart")
	session.Answer("Restart it now? Type yes:", "yes")
	session.Expect("Another deploy, or a restore, is running")
	s.Shell(`rm apps/shop/hold`)
	s.ends(session, 0, "Somebody else has deployed in the meantime: "+first+" is live now, and not "+second, "✓ Restart          "+first, "shows it")
}

// restartProblem may say that the settings are wrong, or that the app goes on, only if that is
// what the server has said.
func TestRestartProblem(t *testing.T) {
	const trial = "version v does not work, so it does not go live. The end of its output:\n"
	for said, c := range map[string]struct {
		code      int
		says, not string
	}{
		trial + "SMTP_URL is wrong":                                                  {1, "does not work with its settings", "did not work"},
		trial + "remote.sh: line 1: logs/try.log: No space left on device":           {1, "the restart did not work", "settings"},
		"version v did not get ready beside the one that runs, or the disk is full.": {1, "the restart did not work. What runs goes on", "settings"},
		"Killed":                                {1, "null status shows whether", "goes on"},
		"nothing runs now":                      {3, "Visitors get no app", "What runs goes on"},
		"refused: there is no PORT in .env":     {2, "What runs goes on", "does not start"},
		"refused: another deploy is running, x": {2, "When it is done: null restart", "settings"},
	} {
		if got := restartProblem(&remote.Failed{Code: c.code, Said: said}).Error(); !strings.Contains(got, c.says) || strings.Contains(got, c.not) {
			t.Errorf("%s\n%s", said, got)
		}
	}
}

func TestDeployWithABadConnection(t *testing.T) {
	s := newShop(t)
	// The site of before is still what visitors see.
	s.Shell(`mv public_html/.htaccess htaccess; echo old > public_html/index.html`)
	s.ready()
	s.migration("00001_base.sql", "")
	s.broken = "crash"
	s.commit("Never works")
	session := s.terminal("deploy")
	agree(session)
	s.ends(session, 1, "nothing runs now", "No version was live before", "The database was changed: 00001_base.sql")
	s.broken = ""
	version := s.commit("First")
	session = s.terminal("deploy")
	session.Answer("Type shop to ", "shop")
	s.network.cutAfter(1 << 20)
	session.Answer("Enter passphrase", passphrase)
	session.Expect("The connection broke")
	session.Expect("answers again")
	session.Answer("Enter passphrase", passphrase)
	s.ends(session, 0, "has them already", "Visitors do not get the app yet", "null setup connects", "Live: "+version)
	s.Shell(`mv htaccess public_html/.htaccess`)

	// While somebody else deploys, and then in the middle of the switch.
	version = s.commit("Second")
	stop := s.visitors()
	unlock := s.Shell(`cd apps/shop; (flock 9; sleep 6) 9>> deploy.lock > /dev/null 2>&1 & echo locked`)
	if unlock != "locked\n" {
		t.Fatal(unlock)
	}
	session = s.terminal("deploy")
	agree(session)
	session.Expect("✓ Check")
	s.Shell(`for i in $(seq 300); do pgrep -xf 'releases/[^ ]+/app serve --no-jobs' > /dev/null && exit; sleep .1; done; exit 1`)
	s.network.cut()
	session.Expect("The connection broke")
	s.ends(session, 0, "Live: "+version)
	if strings.Count(session.Output(), "Enter passphrase") != 1 {
		t.Error("it asks for the passphrase again, although the server had finished")
	}
	s.smooth("a connection lost in the switch", stop)

	// Ctrl+C while the server works.
	s.broken = "slow-start"
	version = s.commit("Third")
	session = s.terminal("deploy")
	agree(session)
	session.Expect("✓ Check")
	s.Shell(`for i in $(seq 300); do pgrep -xf 'releases/[^ ]+/app serve --no-jobs' > /dev/null && exit; sleep .1; done; exit 1`)
	session.Press("\x03")
	s.ends(session, 130, "If the server has begun this step, it finishes it")
	for range 300 {
		if s.live() == version {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if s.live() != version {
		t.Error("the server did not finish")
	}
	if out, _ := exec.Command("pgrep", "-f", "null-[0-9]*/s -o ControlMaster=yes.*-p "+s.SSHPort).Output(); len(out) > 0 {
		t.Errorf("a login is left behind: %s", out)
	}
}

// network stands between null and the server, so that a test can break the connection.
type network struct {
	port   string
	down   atomic.Bool // no connection works
	logins atomic.Int64
	mu     sync.Mutex
	open   map[net.Conn]bool
	limit  int64 // of bytes to the server, or 0
}

func newNetwork(t *testing.T, to string) *network {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	n := &network{port: port, open: map[net.Conn]bool{}}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			n.logins.Add(1)
			server, err := net.Dial("tcp", "127.0.0.1:"+to)
			if err != nil || n.down.Load() {
				client.Close()
				if err == nil {
					server.Close()
				}
				continue
			}
			n.mu.Lock()
			n.open[client], n.open[server] = true, true
			n.mu.Unlock()
			go func() { io.Copy(client, server); client.Close(); server.Close() }()
			go func() { io.Copy(server, &limited{client, n}); client.Close(); server.Close() }()
		}
	}()
	return n
}

// cut breaks all connections. New ones work.
func (n *network) cut() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for c := range n.open {
		c.Close()
		delete(n.open, c)
	}
}

// cutAfter breaks them once, after so many bytes to the server.
func (n *network) cutAfter(bytes int64) { n.mu.Lock(); n.limit = bytes; n.mu.Unlock() }

type limited struct {
	net.Conn
	n *network
}

func (l *limited) Read(p []byte) (int, error) {
	got, err := l.Conn.Read(p)
	l.n.mu.Lock()
	over := false
	if l.n.limit > 0 {
		l.n.limit -= int64(got)
		if over = l.n.limit <= 0; over {
			l.n.limit = 0
		}
	}
	l.n.mu.Unlock()
	if over {
		l.n.cut()
		return 0, io.EOF
	}
	return got, err
}

func TestAgo(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Second: "less than a minute", 90 * time.Second: "1 minute", 5 * time.Hour: "5 hours", 49 * time.Hour: "2 days"} {
		if got := ago(d); got != want {
			t.Errorf("ago(%v) = %q, want %q", d, got, want)
		}
	}
}
