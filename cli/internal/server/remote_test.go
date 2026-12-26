package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zf201/nullstack/cli/internal/server/servertest"
)

const appPort = "28187"

// site is an account that is set up as null setup does it, with the stand-in as its app.
type site struct {
	*servertest.Server
	t            *testing.T
	base         string
	deploy, read string // keys
}

// TestMain limits how many servers run at once. The tests mostly wait, so on a computer
// with few processors it can be more than Go would allow. go test -parallel 2 sets another
// limit, for a computer on which others test too.
func TestMain(m *testing.M) {
	flag.Parse()
	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == "test.parallel" })
	if !given {
		flag.Set("test.parallel", "6")
	}
	os.Exit(m.Run())
}

// quick are times for tests that are not about them. The real ones are in remote.sh, and
// TestDeployWithTraffic and TestCrashesWhenLive use those.
const quick = "WATCH_SECONDS=1"

// newSite takes changes of the constants of remote.sh, such as quick.
func newSite(t *testing.T, base, constants string, args ...string) *site {
	t.Helper()
	t.Parallel() // each has a server of its own
	s := &site{Server: servertest.Start(t, args...), t: t, base: base}
	s.deploy, s.read = s.NewKey("deploy"), s.NewKey("read")
	s.Shell(`mkdir -p "$1" && chmod 700 "$1"`, base)
	script := RemoteSh
	for _, constant := range strings.Fields(constants) {
		name, _, _ := strings.Cut(constant, "=")
		script = replaceOnce(t, script, regexp.MustCompile(`(?m)^`+name+`=\S+`).FindString(script), constant)
	}
	s.script(script)
	s.Write(base+"/run.sh", RunSh, "700")
	s.Write(base+"/.env", "ENV=production\n PORT = \""+appPort+"\" \nPROXY_SECRET="+testSecret+"\n", "600")
	page, err := StartPHP(base)
	must(t, err)
	s.Write(servertest.WebFolder+"/start.php", page, "644")
	block, err := Htaccess(28187, testSecret)
	must(t, err)
	s.Write(servertest.WebFolder+"/.htaccess", block, "644")
	var lines string
	for key, mode := range map[string]Mode{s.deploy: Deploy, s.read: Read} {
		public, err := os.ReadFile(key + ".pub")
		must(t, err)
		line, err := AuthorizedKey(base, mode, string(public))
		must(t, err)
		lines += line
	}
	s.Write(servertest.Home+"/.ssh/authorized_keys", lines, "600")
	return s
}

func (s *site) script(remote string) { s.t.Helper(); s.Write(s.base+"/remote.sh", remote, "700") }

func replaceOnce(t *testing.T, text, old, new string) string {
	t.Helper()
	if old == "" || strings.Count(text, old) != 1 {
		t.Fatalf("remote.sh has %q %d times, want once", old, strings.Count(text, old))
	}
	return strings.Replace(text, old, new, 1)
}

// runs starts a version without a deploy, for tests that are about what comes later.
func (s *site) runs(live, previous string) {
	s.t.Helper()
	s.put(live, "")
	if previous != "" {
		s.put(previous, "")
	}
	s.Shell(`cd "$1" && ln -sfn "releases/$2/app" app && echo "$3" > previous && bash ./run.sh`, s.base, live, previous)
	s.waitFor(live)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// ask runs a command of remote.sh over ssh.
func (s *site) ask(key string, stdin []byte, command string) (stdout, stderr string, code int) {
	s.t.Helper()
	cmd := exec.Command("ssh", append(s.SSH(key), command)...)
	var out, errOut strings.Builder
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(stdin), &out, &errOut
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		s.t.Fatal(err)
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

// want asks with the deploy key and expects an exit code, and a text in the output.
func (s *site) want(code int, text string, stdin []byte, command string) string {
	s.t.Helper()
	stdout, stderr, got := s.ask(s.deploy, stdin, command)
	if got != code || !strings.Contains(stdout+stderr, text) {
		s.t.Fatalf("%.60s: exit code %d, want %d and %q\n%s%s", command, got, code, text, stdout, stderr)
	}
	return stdout
}

// put uploads the stand-in, broken in a way that testdata/app knows, or not.
func (s *site) put(version, broken string) {
	s.t.Helper()
	app := binary(s.t, version, broken)
	s.want(0, "uploaded: "+version, app, putCommand(version, app))
}

func putCommand(version string, app []byte) string {
	return fmt.Sprintf("put %s %x", version, sha256.Sum256(app))
}

func (s *site) goLive(version string) {
	s.t.Helper()
	s.put(version, "")
	s.want(0, "live: "+version, nil, "activate "+version)
}

type state struct {
	App                                   *struct{ Version string }
	Running                               bool
	Live, Previous                        *string
	Releases, AlsoRunning                 []string
	UptimeSeconds, MemoryBytes, DiskBytes int
	Stopped                               string
	MissingTables                         []string
}

func (s *site) status() (st state) {
	s.t.Helper()
	stdout, stderr, code := s.ask(s.read, nil, "status")
	if err := json.Unmarshal([]byte(stdout), &st); err != nil || code != 0 || stderr != "" {
		s.t.Fatalf("status: %v, exit code %d\n%s%s", err, code, stdout, stderr)
	}
	return st
}

// wantLive checks which versions the server says are live and previous, and that exactly
// one app runs, without helpers.
func (s *site) wantLive(live, previous string) {
	s.t.Helper()
	text := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	if st := s.status(); text(st.Live) != live || text(st.Previous) != previous || !st.Running || len(st.AlsoRunning) > 0 {
		s.t.Errorf("live %q, previous %q, running %t, also %q; want %q and %q", text(st.Live), text(st.Previous), st.Running, st.AlsoRunning, live, previous)
	}
	if got := s.processes(); got != "./app serve\n" {
		s.t.Errorf("processes:\n%swant one ./app serve", got)
	}
	if got := s.visit("/").Version; got != live {
		s.t.Errorf("a visitor gets version %q, want %q", got, live)
	}
}

func (s *site) processes() string {
	return s.Shell(`ps -u "$UID" -o args= | grep '/app serve' | grep -v grep || true`)
}

type answer struct {
	Version, Path, Query string
	ForwardedFor         []string
	Secrets              int
}

func (s *site) visit(path string, headers ...string) (a answer) {
	s.t.Helper()
	req, err := http.NewRequest("GET", s.URL+path, nil)
	must(s.t, err)
	for i := 0; i < len(headers); i += 2 {
		req.Header[headers[i]] = append(req.Header[headers[i]], headers[i+1]) // as it is written
	}
	res, err := s.Client.Do(req)
	must(s.t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	must(s.t, err)
	if res.StatusCode != 200 || json.Unmarshal(body, &a) != nil {
		s.t.Fatalf("%s: %s\n%s", path, res.Status, body)
	}
	return a
}

// waitFor waits until the app answers visitors.
func (s *site) waitFor(version string) {
	s.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		res, err := s.Client.Get(s.URL + "/")
		if err == nil {
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode == 200 && strings.Contains(string(body), version) {
				return
			}
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("version %s does not answer: %v\n%s", version, err, s.Shell(`cat "$1/logs/stderr.log"`, s.base))
		}
	}
}

// version makes the nth version, in the order of time.
func version(n int) string { return fmt.Sprintf("20261224-1200%02d-abcdef%d", n, n%10) }

func binary(t *testing.T, version, broken string) []byte {
	t.Helper()
	return servertest.App(t, version, broken)
}

// ---- The keys ----

func TestCommands(t *testing.T) {
	s := newSite(t, oddBase, quick)
	// Only what Tools returns is there, so nothing is missing in that list.
	s.Shell(`mkdir bin && for tool in "$@"; do ln -s "$(command -v "$tool")" bin/; done`, Tools()...)
	path := regexp.MustCompile(`PATH=/usr\S+`)
	for file, script := range map[string]string{"/remote.sh": s.Shell(`cat "$1/remote.sh"`, s.base), "/run.sh": RunSh} {
		s.Write(s.base+file, replaceOnce(t, script, path.FindString(script), "PATH="+servertest.Home+"/bin"), "700")
	}
	v := version(1)
	if st := s.status(); st.Live != nil || st.App != nil || st.Running || len(st.Releases) != 0 {
		t.Errorf("status of an empty account = %+v", st)
	}
	s.want(2, "not on the server", nil, "check "+v)
	s.want(2, "no previous version", nil, "rollback")

	s.put(v, "")
	if got := s.want(0, "", nil, "pending "+v); got != v+"\n" {
		t.Errorf("pending = %q", got)
	}
	s.want(0, "", nil, "check "+v)
	s.want(0, "", nil, "backup "+v)
	if got := s.Shell(`cd "$1" && stat -c %a backups/*-"$2".dump releases releases/"$2"/app .`, s.base, v); got != "600\n700\n700\n700\n" {
		t.Errorf("modes of the files = %q", got)
	}
	s.want(0, "applied: "+v, nil, "migrate "+v)
	if got := s.want(0, "", nil, "pending "+v); got != "" {
		t.Errorf("pending after the migration = %q", got)
	}
	s.want(0, "live: "+v, nil, "activate "+v)
	s.wantLive(v, "")
	time.Sleep(time.Second) // ps counts whole seconds
	if st := s.status(); st.App == nil || st.App.Version != v || !slices.Equal(st.Releases, []string{v}) || st.MemoryBytes < 1<<20 || st.DiskBytes < 1<<20 || st.UptimeSeconds < 1 {
		t.Errorf("status = %+v", st)
	}

	// Repeated: all of it is still fine.
	s.put(v, "")
	s.want(0, "live: "+v, nil, "activate "+v)
	s.wantLive(v, "")
	if got := s.Shell(`cat "$1"/logs/stderr.log`, s.base); strings.Contains(got, "not found") {
		t.Errorf("a tool is missing in Tools: %s", got)
	}
	other := binary(t, v, "check")
	s.want(2, "other content", other, putCommand(v, other))

	if stdout, _, code := s.ask(s.read, nil, "logs 1"); code != 0 || strings.Count(stdout, "\n") != 1 || !strings.Contains(stdout, "listening") {
		t.Errorf("logs 1 = %d, %q", code, stdout)
	}
	s.Shell(`printf 'panic: \033[2Jboom\n' >> "$1/logs/stderr.log"`, s.base)
	if _, stderr, _ := s.ask(s.read, nil, "logs 5000"); !strings.Contains(stderr, "panic: [2Jboom") {
		t.Errorf("logs does not show standard error without control characters: %q", stderr)
	}

	// What the app refuses stops a deploy.
	for i, test := range []struct{ command, broken, says string }{
		{"check", "check", "SMTP_URL is required"},
		{"migrate", "migrate", "migration 2 failed"},
		{"backup", "backup", "pg_dump failed"},
		{"backup", "empty-backup", "it is empty"},
	} {
		bad := version(10 + i)
		s.put(bad, test.broken)
		s.Shell(`echo old > "$1/backups/20200101-000000-$2.dump"`, s.base, bad) // does not count
		s.want(1, test.says, nil, test.command+" "+bad)
	}
	s.wantLive(v, "")
}

// The person has agreed to replace one version, and somebody else was faster.
func TestOnlyWhatWasAgreed(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second, third := version(1), version(2), version(3)
	for _, v := range []string{first, second, third} {
		s.put(v, "")
		s.want(0, "", nil, "migrate "+v)
	}
	s.want(2, "version none is live now, and not "+second, nil, "activate "+first+" "+second)
	s.want(0, "live: "+first, nil, "activate "+first+" none")
	s.want(0, "live: "+first, nil, "activate "+first+" none") // as after a lost connection
	s.want(2, "version "+first+" is live now, and not none", nil, "activate "+second+" none")
	s.want(0, "live: "+second, nil, "activate "+second+" "+first)
	s.want(2, "version "+second+" is live now, and not "+first, nil, "activate "+third+" "+first)
	s.want(2, "version "+second+" is live now, and not "+third, nil, "rollback "+third)
	s.wantLive(second, first)
	s.want(0, "live: "+first, nil, "rollback "+second)
	s.want(0, "live: "+first, nil, "rollback "+second) // repeated
	s.wantLive(first, "")
}

func TestHostileInput(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	v := version(1)
	s.runs(v, "")
	before := s.Shell(`cd "$1" && find . -type f -not -path './logs/*' | sort`, s.base)
	sum := strings.Repeat("a", 64)
	for _, command := range []string{
		"", " ", "help", "sh", "bash -i", "status ", " status", "status x", "status\n", "status; touch hacked", "status\ntouch hacked", "STATUS",
		"logs", "logs 0", "logs -1", "logs 5001", "logs 99999", "logs 1 2", "logs $(touch hacked)", "logs a[$(touch hacked)]", "logs 1;touch hacked",
		"pending", "pending ../" + v, "pending " + v + "/../" + v, "pending " + v + " --help", "pending *",
		"check " + v + "\n", "check  " + v, "check " + strings.ToUpper(v), "check `touch hacked`", "check " + v + "0123456", "check --help",
		"put", "put " + v, "put " + v + " short", "put ../../x " + sum, "put " + v + " " + sum + " x", "put " + v + " " + strings.ToUpper(sum),
		"activate", "activate .", "activate " + v + " & touch hacked", "activate " + v + " ", "activate " + v + " some", "activate " + v + " none x", "rollback none", "rollback " + v + " " + v, "rollback;", "restore", "migrate --status", "backup --keep /tmp",
		"scp -t .", "scp -f .env", "sftp-server", "internal-sftp", "/usr/lib/openssh/sftp-server", "cat .env", "\x1b[2J", strings.Repeat("a", 100_000),
	} {
		for _, key := range []string{s.deploy, s.read} {
			stdout, stderr, code := s.ask(key, []byte("touch hacked\n"), command)
			if code != 2 || stdout != "" || !strings.HasPrefix(stderr, "refused: ") || strings.ContainsAny(stderr, "\x1b") {
				t.Errorf("%.80q: exit code %d\n%s%s", command, code, stdout, stderr)
			}
		}
	}
	for _, command := range []string{"put " + v + " " + sum, "check " + v, "backup " + v, "migrate " + v, "activate " + v, "activate " + v + " " + v, "rollback", "rollback " + v} {
		if _, stderr, code := s.ask(s.read, nil, command); code != 2 || !strings.Contains(stderr, "this key may: status") {
			t.Errorf("the read key gets %s: exit code %d\n%s", command, code, stderr)
		}
	}
	if after := s.Shell(`cd "$1" && find . -type f -not -path './logs/*' | sort`, s.base); after != before {
		t.Errorf("files before:\n%safter:\n%s", before, after)
	}
	if got := s.Shell(`find / -name 'hacked*' 2>/dev/null || true`); got != "" {
		t.Errorf("a command was executed: %s", got)
	}

	// An upload that is not what it says, or is cut.
	app := binary(t, version(2), "")
	s.want(1, "not arrive complete", app[:len(app)/2], putCommand(version(2), app))
	s.want(1, "not arrive complete", nil, putCommand(version(2), app))
	s.want(2, "not on the server", nil, "activate "+version(2))
	// One that was damaged on the server is replaced.
	s.want(0, "uploaded", app, putCommand(version(2), app))
	s.Shell(`echo x > "$1/releases/$2/app"`, s.base, version(2))
	s.want(0, "uploaded", app, putCommand(version(2), app))
	s.want(0, "", nil, "check "+version(2))
	// While one is slow, somebody uploads the same version with other content.
	slow, other := binary(t, version(3), "check"), binary(t, version(3), "")
	in, feed, err := os.Pipe()
	must(t, err)
	defer in.Close()
	cmd := exec.Command("ssh", append(s.SSH(s.deploy), putCommand(version(3), slow))...)
	var said strings.Builder
	cmd.Stdin, cmd.Stderr = in, &said
	must(t, cmd.Start())
	feed.Write(slow[:len(slow)/2])
	s.want(0, "uploaded", other, putCommand(version(3), other))
	feed.Write(slow[len(slow)/2:])
	feed.Close()
	if cmd.Wait(); cmd.ProcessState.ExitCode() != 2 || !strings.Contains(said.String(), "other content") {
		t.Errorf("the slow upload: exit code %d, %s", cmd.ProcessState.ExitCode(), &said)
	}
	s.want(0, "", nil, "check "+version(3))
	if got := s.Shell(`find "$1/releases" -name '.put-*'`, s.base); got != "" {
		t.Errorf("uploads were left: %s", got)
	}
	s.wantLive(v, "")
}

// The server allows all of this; only the line of the key forbids it.
func TestKeysGetNothingElse(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	s.runs(version(1), "")
	// So that a failure below means what it says: a key without limits can do it.
	free := s.NewKey("free")
	public, err := os.ReadFile(free + ".pub")
	must(t, err)
	s.Shell(`printf '%s' "$1" >> .ssh/authorized_keys`, string(public))

	listen := func() string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		must(t, err)
		defer l.Close()
		return l.Addr().String()
	}
	forwards := func(key string) bool {
		local := listen()
		cmd := exec.Command("ssh", s.SSH(key, "-N", "-L", local+":127.0.0.1:"+appPort)...)
		must(t, cmd.Start())
		defer func() { cmd.Process.Kill(); cmd.Wait() }()
		for range 30 {
			time.Sleep(100 * time.Millisecond)
			if res, err := http.Get("http://" + local + "/health"); err == nil {
				res.Body.Close()
				return true
			}
		}
		return false
	}
	reverse := func(key string) bool {
		cmd := exec.Command("ssh", s.SSH(key, "-N", "-o", "ExitOnForwardFailure=yes", "-R", "127.0.0.1:0:127.0.0.1:9")...)
		must(t, cmd.Start())
		ended := make(chan error, 1)
		go func() { ended <- cmd.Wait() }()
		select {
		case <-ended:
			return false
		case <-time.After(3 * time.Second):
			cmd.Process.Kill()
			<-ended
			return true
		}
	}
	scp := func(key string, options ...string) bool {
		all := s.SSH(key)
		target := all[len(all)-1]
		args := slices.Clone(all[:len(all)-1])
		args[slices.Index(args, "-p")] = "-P"
		file := filepath.Join(t.TempDir(), "x")
		cmd := exec.Command("scp", append(append(args, options...), target+":"+s.base+"/.env", file)...)
		cmd.Run()
		_, err := os.Stat(file)
		return err == nil
	}
	agent := func(key string) bool { // with an agent of its own, never the person's
		dir, err := os.MkdirTemp("", "agent") // t.TempDir is too long for a socket
		must(t, err)
		defer os.RemoveAll(dir)
		socket := filepath.Join(dir, "s")
		daemon := exec.Command("ssh-agent", "-D", "-a", socket)
		must(t, daemon.Start())
		defer func() { daemon.Process.Kill(); daemon.Wait() }()
		time.Sleep(500 * time.Millisecond)
		args := s.SSH(key, "-A")
		args[slices.Index(args, "IdentityAgent=none")] = "IdentityAgent=" + socket
		out, _ := exec.Command("ssh", append(args, "echo socket=$SSH_AUTH_SOCK")...).CombinedOutput()
		return strings.Contains(string(out), "socket=/")
	}
	terminal := func(key string) bool {
		out, _ := exec.Command("ssh", append(s.SSH(key, "-tt"), "tty; status")...).CombinedOutput()
		return strings.Contains(string(out), "/dev/pts/")
	}
	for name, key := range map[string]string{"free": free, "deploy": s.deploy, "read": s.read} {
		for what, got := range map[string]bool{
			"a forwarded port": forwards(key), "a forwarded port back": reverse(key), "sftp": scp(key, "-s"), "scp": scp(key, "-O"),
			"the agent": agent(key), "a terminal": terminal(key),
		} {
			if got != (name == "free") {
				t.Errorf("the %s key gets %s: %t", name, what, got)
			}
		}
		// ssh without a command would be a shell.
		if out, _, code := s.ask(key, []byte("echo shell\n"), ""); strings.HasSuffix(out, "shell\n") != (name == "free") {
			t.Errorf("the %s key without a command: exit code %d, %q", name, code, out)
		}
	}
	if _, err := exec.Command("ssh", s.SSH(s.read, "-W", "127.0.0.1:"+appPort)...).Output(); err == nil {
		t.Error("the read key gets a tunnel")
	}
}

// ---- The web server ----

func TestWebServer(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	s.runs(version(1), "")
	real := s.visit("/").ForwardedFor
	if len(real) != 1 || net.ParseIP(real[0]) == nil {
		t.Fatalf("X-Forwarded-For = %q, want the address of the visitor", real)
	}
	fake := strings.Repeat("f", 32)
	for _, headers := range [][]string{
		{"X-Forwarded-For", "203.0.113.7"},
		{"x-forwarded-for", "203.0.113.7", "X-Forwarded-For", "203.0.113.8, 203.0.113.9"},
		{"X_Forwarded_For", "203.0.113.7"},
		{"X-Proxy-Secret", fake},
		{"X-Proxy-Secret", fake, "x-proxy-secret", fake},
		{"X_PROXY_SECRET", fake},
		{"X-PROXY_SECRET", fake},
		{"Connection", "X-Forwarded-For"}, // asks to leave a header out
	} {
		if got := s.visit("/", headers...); !slices.Equal(got.ForwardedFor, real) || got.Secrets != 1 {
			t.Errorf("with %q the app gets the addresses %q and %d secrets", headers, got.ForwardedFor, got.Secrets)
		}
	}
	// Who leaves the secret out this way gets nothing.
	req, err := http.NewRequest("GET", s.URL+"/", nil)
	must(t, err)
	req.Header.Set("Connection", "X-Proxy-Secret")
	res, err := s.Client.Do(req)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("without the secret: %s", res.Status)
	}
	if got := s.visit("/a%20b/%C4%8D?q=1&r=%26"); got.Path != "/a b/č" || got.Query != "q=1&r=%26" {
		t.Errorf("the app gets %+v", got)
	}

	// The start page, also with files of an earlier site in the web folder.
	for _, file := range []string{"", "index.html", "index.php"} {
		if file != "" {
			s.Write(servertest.WebFolder+"/"+file, "an earlier site", "644")
		}
		if got := s.visit("/?q=1"); got.Path != "/" || got.Query != "q=1" {
			t.Errorf("/ with the file %q: the app gets %+v", file, got)
		}
	}

	get := func(address string) (*http.Response, string) {
		t.Helper()
		res, err := s.Client.Get(address)
		must(t, err)
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		must(t, err)
		return res, string(body)
	}
	if res, _ := get(s.HTTPURL + "/a?b=c"); res.StatusCode != 301 || !strings.HasPrefix(res.Header.Get("Location"), "https://127.0.0.1") || !strings.HasSuffix(res.Header.Get("Location"), "/a?b=c") {
		t.Errorf("http: %s to %q", res.Status, res.Header.Get("Location"))
	}
	// https ends at another server in front, which says so.
	req, err = http.NewRequest("GET", s.HTTPURL+"/", nil)
	must(t, err)
	req.Header.Set("X-Forwarded-Proto", "https")
	res, err = s.Client.Do(req)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Errorf("http with X-Forwarded-Proto: https: %s", res.Status)
	}
	s.Shell(`mkdir -p public_html/.well-known/acme-challenge && echo proof > public_html/.well-known/acme-challenge/x && echo secret > public_html/old.txt`)
	for _, address := range []string{s.HTTPURL, s.URL} {
		if res, body := get(address + "/.well-known/acme-challenge/x"); res.StatusCode != 200 || body != "proof\n" {
			t.Errorf("a proof for a certificate: %s %q", res.Status, body)
		}
	}
	if res, body := get(s.URL + "/start.php"); res.StatusCode != 503 || !strings.Contains(body, "Starting") {
		t.Errorf("start.php: %s\n%s", res.Status, body)
	}
	for _, path := range []string{"/.htaccess", "/old.txt", "/start.php/x", "/.well-known/../.htaccess"} {
		if _, body := get(s.URL + path); strings.Contains(body, testSecret) || strings.Contains(body, "secret\n") {
			t.Errorf("%s shows a file: %s", path, body)
		}
	}
	// Past the web server, as another customer of the server could.
	if got := s.Shell(`curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:` + appPort + `/`); got != "403" {
		t.Errorf("without the secret: %s", got)
	}
}

// ---- Traffic ----

// resets is how many requests may fail in a test where a process with visitors ends. When
// Linux closes one of several listeners of a port, it resets the connections that wait in
// its queue at that moment. With the hundreds of requests per second of these tests that
// is one in many deploys, and the visitor gets start.php, which tries again. Only root, or
// a filter for the port in the app, could prevent it, which is not worth it. So asking for
// none would make the tests fail now and then.
const resets = 3

// Clients have to read each answer to its end. Docker Desktop has 10,536 ports for its side of
// the connections, and those that are closed before use them up: then requests end with EOF.

// traffic sends requests all the time until the returned function is called, which
// reports the failed ones. allowed says how many may fail.
func (s *site) traffic(allowed int) (stop func()) {
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		count    int
		problems []string
		versions = map[string]int{}
		done     = make(chan struct{})
	)
	visitor := func(path string, pause time.Duration, reuse bool) {
		client := *s.Client
		transport := s.Client.Transport.(*http.Transport).Clone()
		transport.DisableKeepAlives = !reuse
		client.Transport = transport
		defer transport.CloseIdleConnections()
		for {
			select {
			case <-done:
				return
			case <-time.After(pause):
			}
			begin := time.Now()
			var a answer
			res, err := client.Get(s.URL + path)
			problem := ""
			if err != nil {
				problem = err.Error()
			} else {
				body, err := io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode != 200 || err != nil || json.Unmarshal(body, &a) != nil {
					problem = fmt.Sprintf("%s %v %.100s", res.Status, err, body)
				}
			}
			mu.Lock()
			count++
			if a.Version != "" {
				versions[a.Version]++
			}
			if problem != "" {
				problems = append(problems, begin.Format("15:04:05.000 ")+problem)
			}
			mu.Unlock()
		}
	}
	for i := range 4 {
		wg.Go(func() { visitor("/", 10*time.Millisecond, i%2 == 0) })
	}
	for i := range 3 { // always one in progress, whenever the switch comes
		wg.Go(func() { visitor("/slow", time.Duration(i)*time.Second/3, false) })
	}
	return func() {
		s.t.Helper()
		close(done)
		wg.Wait()
		s.t.Logf("%d requests, %d failed, by version: %v", count, len(problems), versions)
		if len(problems) > allowed {
			s.t.Errorf("%d of %d requests failed:\n%s", len(problems), count, strings.Join(problems[:min(len(problems), 10)], "\n"))
		}
	}
}

func TestDeployWithTraffic(t *testing.T) {
	s := newSite(t, oddBase, "")
	first, second := version(1), version(2)
	s.runs(first, "")
	stop := s.traffic(resets)
	s.goLive(second)
	s.wantLive(second, first)
	s.want(0, "live: "+first, nil, "rollback")
	stop()
	s.wantLive(first, "")
}

func TestRepeatedWithTraffic(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	s.runs(second, first)
	stop := s.traffic(resets)
	s.want(0, "live: "+first, nil, "rollback")
	s.want(0, "live: "+first, nil, "rollback") // as after a lost connection
	s.wantLive(first, "")
	s.want(0, "live: "+second, nil, "activate "+second) // forward again
	s.wantLive(second, first)
	s.want(0, "live: "+second, nil, "activate "+second) // the same again, as after a change of .env
	stop()
	s.wantLive(second, first)
	s.put(version(3), "stutter") // one slow answer is no reason to refuse it
	s.want(0, "live", nil, "activate "+version(3))
	s.wantLive(version(3), second)
}

func TestBrokenVersionsWithTraffic(t *testing.T) {
	s := newSite(t, "/home/site/app", "START_SECONDS=6")
	live, previous := version(2), version(1)
	s.runs(live, previous)
	stop := s.traffic(0) // nothing that has visitors ends
	for i, test := range []struct{ broken, says string }{
		{"crash", "[31mcannot start"},
		{"crash-later", "crashed later"}, // after 3 seconds
		{"unhealthy", "does not work"},
		{"wrong-version", "does not work"},
	} {
		bad := version(3 + i)
		s.put(bad, test.broken)
		_, stderr, code := s.ask(s.deploy, nil, "activate "+bad)
		if code != 1 || !strings.Contains(stderr, test.says) || strings.Contains(stderr, "\x1b") {
			t.Errorf("%s: exit code %d\n%s", test.broken, code, stderr)
		}
		s.wantLive(live, previous)
	}
	stop()
}

// A version that works on trial, where no jobs run, and crashes when it is live. What it was
// answering at that moment is lost, at most one request of each of the seven visitors; the
// helper answers all others.
func TestCrashesWhenLive(t *testing.T) {
	s := newSite(t, "/home/site/app", "")
	live, previous := version(2), version(1)
	s.runs(live, previous)
	s.put(version(3), "crash-jobs")
	stop := s.traffic(7 + resets)
	stderr := s.failing(1, "activate "+version(3))
	stop()
	if !strings.Contains(stderr, "crashed later") || !strings.Contains(stderr, "put back: "+live) {
		t.Errorf("stderr:\n%s", stderr)
	}
	s.wantLive(live, previous)
}

func (s *site) failing(want int, command string) (stderr string) {
	s.t.Helper()
	_, stderr, code := s.ask(s.deploy, nil, command)
	if code != want {
		s.t.Errorf("%s: exit code %d, want %d\n%s", command, code, want, stderr)
	}
	return stderr
}

// A version that does not stop when asked is killed, while the next one answers.
// TestRestartDue: null leaves a note before it changes .env. It goes with a good start, but
// not if it is newer than the begin of that start.
func TestRestartDue(t *testing.T) {
	s := newSite(t, servertest.Home+"/apps/shop", "")
	s.goLive(version(1))
	due := func() string { return s.Shell(`cat "$1/restart-due" 2>/dev/null || true`, s.base) }
	s.Write(s.base+"/restart-due", "one", "600")
	s.want(0, "live: ", nil, "activate "+version(1))
	if got := due(); got != "" {
		t.Errorf("after a restart the note is still there: %q", got)
	}
	s.Write(s.base+"/restart-due", "two", "600")
	s.Shell(`(sleep 2; echo three > "$1/restart-due") > /dev/null 2>&1 &`, s.base)
	s.want(0, "live: ", nil, "activate "+version(1))
	if got := due(); got != "three\n" {
		t.Errorf("the note of a change during the restart = %q", got)
	}
}

// TestWebServerDiffers: with another PORT or PROXY_SECRET than the web server, no version may
// start, because visitors would not reach it. The secret is in no answer.
func TestWebServerDiffers(t *testing.T) {
	s := newSite(t, oddBase, quick)
	s.runs(version(1), version(2))
	s.Write(s.base+"/web-folder", servertest.WebFolder+"\n", "600")
	const other = "another-secret-another-secret-another"
	differs := func(want bool) {
		t.Helper()
		stdout, _, code := s.ask(s.read, nil, "status")
		if code != 0 || !strings.Contains(stdout, fmt.Sprintf(`"webServerDiffers": %v,`, want)) || strings.Contains(stdout, other) || strings.Contains(stdout, testSecret) {
			t.Errorf("status, want %v: %s", want, stdout)
		}
	}
	differs(false) // also with spaces and quotes in .env
	s.want(0, "live: ", nil, "activate "+version(1))
	good := s.Shell(`cat "$1/.env"`, s.base)
	pid := s.processes()
	for _, bad := range []string{strings.Replace(good, testSecret, other, 1), strings.Replace(good, appPort, "28188", 1), strings.Replace(good, "PROXY_SECRET=", "X=", 1)} {
		s.Write(s.base+"/.env", bad, "600")
		differs(true)
		for _, command := range []string{"activate " + version(1), "activate " + version(2), "rollback"} {
			_, stderr, code := s.ask(s.deploy, nil, command)
			if code != 2 || !strings.Contains(stderr, "null setup changes both together") || strings.Contains(stderr, other) || strings.Contains(stderr, testSecret) {
				t.Errorf("%s = %d, %s", command, code, stderr)
			}
		}
		if s.processes() != pid {
			t.Error("another process runs")
		}
		s.wantLive(version(1), version(2))
		s.visit("/")
	}
	// Without null's part in .htaccess there is nothing to compare, and no visitor to lose.
	htaccess := s.Shell(`cat public_html/.htaccess`)
	s.Write(servertest.WebFolder+"/.htaccess", "# mine\n", "644")
	differs(false)
	s.Write(servertest.WebFolder+"/.htaccess", htaccess, "644")
	s.Write(s.base+"/.env", good, "600")
	s.want(0, "live: ", nil, "rollback")
	s.waitFor(version(2))
}

func TestHangsAtStop(t *testing.T) {
	s := newSite(t, "/home/site/app", quick+" STOP_SECONDS=5")
	s.put(version(1), "hang")
	s.want(0, "live", nil, "activate "+version(1))
	s.put(version(2), "")
	stop := s.traffic(resets)
	s.want(0, "was killed", nil, "activate "+version(2))
	stop()
	s.wantLive(version(2), version(1))
}

// Some servers do not show who listens. Then the old version must still not end before the
// new one, which needs 4 seconds here, answers.
func TestHiddenSockets(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	s.script(replaceOnce(t, s.Shell(`cat "$1/remote.sh"`, s.base), "/proc/net/tcp", "/proc/net/hidden"))
	first, second := version(1), version(2)
	s.runs(first, "")
	s.put(second, "slow-start")
	stop := s.traffic(resets)
	s.want(0, "live", nil, "activate "+second)
	s.wantLive(second, first)
	s.want(0, "live", nil, "activate "+second) // the same version: its answers tell nothing
	stop()
	s.wantLive(second, first)
	if got := s.Shell(`grep -c '"jobs":false' "$1/logs/app.log"`, s.base); got != "2\n" {
		t.Errorf("the log has %s helpers, want 2", got)
	}
}

// Most versions start at once, and say so before the script looks.
func TestHiddenSocketsAtOnce(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	s.script(replaceOnce(t, s.Shell(`cat "$1/remote.sh"`, s.base), "/proc/net/tcp", "/proc/net/hidden"))
	first, second := version(1), version(2)
	s.runs(first, "")
	s.put(second, "")
	stop := s.traffic(resets)
	for _, command := range []string{"activate " + second, "rollback", "activate " + first, "activate " + second, "activate " + second, "rollback"} {
		s.want(0, "live", nil, command)
	}
	stop()
	s.wantLive(first, "")
}

func TestHiddenSocketsWithoutProof(t *testing.T) {
	s := newSite(t, "/home/site/app", quick+" START_SECONDS=6")
	s.script(replaceOnce(t, s.Shell(`cat "$1/remote.sh"`, s.base), "/proc/net/tcp", "/proc/net/hidden"))
	s.addPlaces()
	s.runs(version(1), "")
	// For bash this is the same as the clock of the server set back by an hour.
	s.Write(s.base+"/at-helper", "SECONDS=$((SECONDS - 3600))\n", "600")
	s.put(version(2), "slow-start-silent")
	stop := s.traffic(0)
	if stderr := s.failing(1, "activate "+version(2)); !strings.Contains(stderr, "did not get ready") || !strings.Contains(stderr, "not in the usual words") {
		t.Errorf("stderr:\n%s", stderr)
	}
	stop()
	s.wantLive(version(1), "")
}

func TestNothingRuns(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	for i, broken := range []string{"crash", "crash-jobs-at-once"} {
		s.put(version(i), broken)
		s.want(3, "nothing runs", nil, "activate "+version(i))
		for range 20 { // run.sh would try again after a few seconds
			if got := s.processes(); got != "" {
				t.Fatalf("%s still runs:\n%s", broken, got)
			}
			time.Sleep(200 * time.Millisecond)
		}
		if st := s.status(); st.Live != nil || st.Running {
			t.Errorf("status after %s = %+v", broken, st)
		}
	}
	s.goLive(version(2)) // nothing of it is in the way
	s.wantLive(version(2), "")
}

// A restart is about the settings, so it must not bring old code back, whatever happens.
func TestRestartKeepsTheVersion(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	s.runs(second, first)
	s.Write(s.base+"/restart-due", "one", "600")
	s.Shell(`cp -p "$1/.env" "$1/good"; echo SMTP_URL=smtp://only-on-trial >> "$1/.env"`, s.base)
	for _, command := range []string{"activate " + second, "activate " + second + " " + second} { // it runs, and it does not
		if stderr := s.failing(3, command); !strings.Contains(stderr, "refuses the password") || !strings.Contains(stderr, second+" is started again and again") || strings.Contains(stderr, "put back") {
			t.Errorf("%s:\n%s", command, stderr)
		}
		if st := s.status(); st.Live == nil || *st.Live != second || st.Previous == nil || *st.Previous != first {
			t.Errorf("%s: status = %+v, want %s live and %s before it", command, st, second, first)
		}
		if got := s.Shell(`cat "$1/restart-due"`, s.base); got != "one" {
			t.Errorf("%s: the note of the restart is %q", command, got)
		}
	}
	s.Shell(`mv "$1/good" "$1/.env"`, s.base)
	s.want(0, "live: "+second, nil, "activate "+second)
	s.wantLive(second, first)
	if got := s.Shell(`ls "$1"`, s.base); strings.Contains(got, "restart-due") {
		t.Error("after a good restart the note is still there")
	}

	// The same for a version that needs longer than the script waits, but then works.
	s.script(replaceOnce(t, s.Shell(`cat "$1/remote.sh"`, s.base), "  started \"$1\" \"$before\"", "  false && started \"$1\" \"$before\""))
	s.Shell(`until pgrep -xf './app serve' > /dev/null; do sleep .1; done`)
	s.want(0, "live: "+second, nil, "activate "+second)
	s.wantLive(second, first)
}

// A version that ran well and does not start for a reason that passes is started again.
func TestStartsWhenTheReasonIsGone(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	s.runs(first, first) // as after a rollback: there is no other version to go back to
	s.put(second, "")
	for _, command := range []string{"activate " + first, "activate " + second} {
		s.Shell(`touch "$1/database-is-down"`, s.base)
		s.want(3, "version "+first+" is started again and again", nil, command)
		if st := s.status(); st.Live == nil || *st.Live != first {
			t.Errorf("%s: status = %+v, want %s to stay live", command, st, first)
		}
		s.Shell(`rm "$1/database-is-down"`, s.base)
		s.waitFor(first)
		s.wantLive(first, "")
	}
	// Also by cron and start.php, if run.sh was killed meanwhile.
	s.Shell(`touch "$1/database-is-down"`, s.base)
	s.want(3, "nothing runs", nil, "activate "+first)
	s.Shell(`rm "$1/database-is-down"; pkill -9 -f 'run[.]sh clean'; pkill -9 -xf './app serve'; bash "$1/run.sh"`, s.base)
	s.waitFor(first)
	s.wantLive(first, "")
}

func TestMissingTools(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	s.runs(version(1), "")
	for _, tool := range []string{"flock", "pgrep", "curl"} {
		s.Root("mv /usr/bin/" + tool + " /usr/bin/" + tool + ".off")
		s.want(2, "this server lacks what null needs: "+tool, nil, "activate "+version(1))
		s.Root("mv /usr/bin/" + tool + ".off /usr/bin/" + tool)
	}
	s.Root("mv /usr/bin/setsid /usr/bin/setsid.off")
	s.Shell(`for i in 1 2 3; do ! bash "$1/run.sh" 2> /dev/null || exit 1; done`, s.base)
	if _, stderr, _ := s.ask(s.read, nil, "logs 1"); strings.Count(stderr, "lacks: setsid") != 1 {
		t.Errorf("logs does not say once why the app does not start:\n%s", stderr)
	}
}

// ---- Trouble ----

func TestStartsAgain(t *testing.T) {
	s := newSite(t, oddBase, quick)
	v := version(1)
	get := func() (*http.Response, string) {
		t.Helper()
		// Headers reach the environment of PHP on many servers, and from there the app.
		req, err := http.NewRequest("GET", s.URL+"/start.php?x=1", nil)
		must(t, err)
		req.Header.Set("Proxy", "http://203.0.113.7")
		res, err := s.Client.Do(req)
		must(t, err)
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		must(t, err)
		return res, string(body)
	}
	if res, _ := get(); res.StatusCode != 503 {
		t.Errorf("start.php before the first deploy: %s", res.Status)
	}

	t.Log("many visitors at once start it only once in two seconds")
	s.Write(s.base+"/run.sh", `echo started >> "${0%/*}/starts"`, "700")
	time.Sleep(2 * time.Second)
	begin := time.Now()
	var visitors sync.WaitGroup
	for range 100 {
		visitors.Go(func() {
			if res, err := s.Client.Get(s.URL + "/start.php"); err == nil {
				res.Body.Close()
			}
		})
	}
	visitors.Wait()
	time.Sleep(200 * time.Millisecond)
	if n, most := strings.Count(s.Shell(`cat "$1/starts"`, s.base), "\n"), 1+int(time.Since(begin)/time.Second); n < 1 || n > most {
		t.Errorf("100 visitors started run.sh %d times, want 1 to %d", n, most)
	}
	s.Write(s.base+"/run.sh", RunSh, "700")

	s.runs(v, "")
	first := s.Shell(`pgrep -xf './app serve'`)

	t.Log("start.php and cron while it runs")
	cron, err := Crontab(s.base)
	must(t, err)
	_, line, _ := strings.Cut(strings.Split(cron, "\n")[1], "* * * * ")
	line = strings.ReplaceAll(line, `\%`, "%") // as cron does
	for range 5 {
		res, body := get()
		if res.StatusCode != 503 || res.Header.Get("Cache-Control") != "no-store" || strings.Contains(body, "/home") || strings.Contains(body, "Warning") {
			t.Errorf("start.php: %s\n%s", res.Status, body)
		}
		s.Shell(`env -i /bin/sh -c "$1"`, line)
	}
	if got := s.Shell(`pgrep -xf './app serve'`); got != first {
		t.Errorf("processes before %q, after %q", first, got)
	}

	t.Log("a crash")
	s.Shell(`pkill -9 -xf './app serve'`)
	s.waitFor(v)
	s.wantLive(v, "")

	killAll := `pkill -9 -f 'run[.]sh clean'; pkill -9 -xf './app serve'; ! pgrep -f 'run[.]sh clean'`
	t.Log("everything is gone, and many visitors come at once")
	s.Shell(killAll)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if res, err := s.Client.Get(s.URL + "/"); err == nil {
				res.Body.Close()
			}
		})
	}
	wg.Wait()
	s.waitFor(v)
	s.wantLive(v, "")

	t.Log("everything is gone, and cron comes")
	s.Shell(killAll)
	s.Shell(`env -i /bin/sh -c "$1"`, line)
	for range 50 {
		if s.processes() != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.wantLive(v, "")

	t.Log("only run.sh is gone: nobody starts a second app, and a deploy repairs it")
	s.Shell(`pkill -9 -f 'run[.]sh clean'`)
	get()
	time.Sleep(time.Second)
	s.wantLive(v, "")
	s.goLive(version(2))
	s.wantLive(version(2), v)
	if got := s.Shell(`pgrep -cf 'run[.]sh clean$'`); got != "2\n" { // with the one that limits stderr.log
		t.Errorf("%s copies of run.sh", got)
	}

	t.Log("standard error stays small")
	s.Shell(`head -c 7000000 /dev/zero | tr '\0' x >> "$1/logs/stderr.log"`, s.base)
	time.Sleep(12 * time.Second)
	if got := s.Shell(`cat "$1"/logs/stderr.log* | wc -c`, s.base); len(strings.TrimSpace(got)) > 7 || strings.TrimSpace(got) > "5000000" {
		t.Errorf("stderr.log and stderr.log.1 have %s bytes", got)
	}
}

// cut starts a command and kills ssh after a while, as if the network went away.
func (s *site) cut(after time.Duration, stdin io.Reader, command string) {
	s.t.Helper()
	cmd := exec.Command("ssh", append(s.SSH(s.deploy), command)...)
	cmd.Stdin = stdin
	must(s.t, cmd.Start())
	time.Sleep(after)
	cmd.Process.Kill()
	cmd.Wait()
}

// free waits until the command that lost its connection has ended.
func (s *site) free() {
	s.t.Helper()
	s.Shell(`flock -w 60 "$1/deploy.lock" true`, s.base)
}

func TestLostConnection(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second, third := version(1), version(2), version(3)
	s.runs(first, "")
	stop := s.traffic(resets)

	app := binary(t, second, "")
	in, feed, err := os.Pipe()
	must(t, err)
	go feed.Write(app[:len(app)/2])
	s.cut(time.Second, in, putCommand(second, app))
	in.Close()
	feed.Close()
	s.put(second, "")

	for _, after := range []time.Duration{500 * time.Millisecond, 2500 * time.Millisecond} {
		s.cut(after, nil, "activate "+second)
		s.free()
		s.wantLive(second, first) // it went on alone
	}
	s.want(0, "live: "+second, nil, "activate "+second)
	s.wantLive(second, first)

	s.put(third, "slow-migrate")
	s.cut(1500*time.Millisecond, nil, "migrate "+third)
	s.free()
	if got := s.want(0, "", nil, "pending "+third); got != "" {
		t.Errorf("the migration stopped when the connection was lost, pending: %s", got)
	}
	s.want(0, "applied", nil, "migrate "+third)
	stop()
}

// places are lines of remote.sh after which a test can do something, by writing a file
// with the name of the place.
var places = []struct{ name, line string }{
	{"helper", `  launch "$1" "$PORT" "$log" "$option"`},
	{"link", `  mv -Tf app.next app || { [ -n "${3-}" ] && ln -sfn "releases/$1/app" app; } || return 2`},
	{"previous", `  mv -f previous.next previous`},
	{"stopped", `  stop $before`},
	{"run", `  bash ./run.sh 9>&-`},
	{"started", `  started "$1" "$before" "$place" "$errors" || return 1`},
	{"failed", `  say "version $version did not work when it went live. The end of its output:"`},
}

func (s *site) addPlaces() {
	s.t.Helper()
	script := s.Shell(`cat "$1/remote.sh"`, s.base)
	for _, place := range places {
		script = replaceOnce(s.t, script, "\n"+place.line+"\n", "\n"+place.line+"\n  [ ! -e at-"+place.name+" ] || . ./at-"+place.name+"\n")
	}
	s.script(script)
}

// The script itself is killed at any moment of a switch, as a host may do. Visitors are
// still answered, and the next command puts everything right, whichever it is.
func TestScriptIsKilled(t *testing.T) {
	t.Parallel()
	for i := range 4 { // each half of the places, with each command after it
		next, half := []string{"activate", "rollback"}[i/2], i%2
		t.Run(fmt.Sprintf("%s-%d", next, half+1), func(t *testing.T) {
			s := newSite(t, "/home/site/app", quick)
			s.addPlaces()
			live, previous := version(2), version(1)
			s.runs(live, previous)
			stop := s.traffic(7 + resets) // one version crashes
			for i, place := range places {
				if i%2 != half {
					continue
				}
				if next == "rollback" && place.name == "link" {
					continue // previous is written a moment later, so it is one version too old
				}
				v := version(3 + i)
				broken := ""
				if place.name == "failed" {
					broken = "crash-jobs-at-once"
				}
				s.put(v, broken)
				s.Write(s.base+"/at-"+place.name, "rm at-*; kill -9 $$\n", "600")
				if _, _, code := s.ask(s.deploy, nil, "activate "+v); code >= 0 && code <= 3 {
					t.Fatalf("%s: the script was not killed, exit code %d", place.name, code)
				}
				if st := s.status(); place.name != "failed" && len(st.AlsoRunning) == 0 {
					t.Errorf("%s: status does not show that two copies answer: %+v", place.name, st)
				}
				switch {
				case broken != "" && next == "activate": // it is still bad
					stop() // nothing answers now: it is live, so the script does not choose another one
					s.failing(3, "activate "+v)
					s.want(0, "live: "+live, nil, "rollback")
					s.wantLive(live, "")
					stop = s.traffic(7 + resets)
				case next == "activate":
					s.want(0, "live: "+v, nil, "activate "+v)
					s.wantLive(v, live)
					live, previous = v, live
				case place.name == "helper": // the new version was not live yet
					s.want(0, "live: "+previous, nil, "rollback")
					s.wantLive(previous, "")
					live = previous
				default:
					s.want(0, "live: "+live, nil, "rollback")
					s.wantLive(live, "")
				}
				if t.Failed() {
					t.Fatalf("after a kill at %s", place.name)
				}
			}
			stop()
		})
	}
}

func TestTwoAtOnce(t *testing.T) {
	s := newSite(t, "/home/site/app", "WATCH_SECONDS=3")
	s.runs(version(1), "")
	s.put(version(2), "")
	s.put(version(3), "")
	first := make(chan int)
	go func() {
		_, _, code := s.ask(s.deploy, nil, "activate "+version(2))
		first <- code
	}()
	time.Sleep(time.Second)
	app := binary(t, version(4), "")
	for _, command := range []string{"activate " + version(3), "migrate " + version(3), "check " + version(3), "backup " + version(3), "rollback", putCommand(version(4), app)} {
		s.want(2, "another deploy is running", app, command)
	}
	s.status() // reading is always allowed
	if code := <-first; code != 0 {
		t.Errorf("the first deploy: exit code %d", code)
	}
	s.wantLive(version(2), version(1))
}

func TestFullDisk(t *testing.T) {
	s := newSite(t, "/home/site/small/app", quick, "--tmpfs", "/home/site/small:size=48m,mode=777,exec")
	s.addPlaces()
	first, second, third := version(1), version(2), version(3)
	s.runs(first, "")
	s.put(second, "")
	const fill = `cat /dev/zero > /home/site/small/fill 2>/dev/null || true`
	stop := s.traffic(resets)

	s.Shell(fill)
	app := binary(t, third, "")
	s.want(1, "disk full", app, putCommand(third, app))
	s.want(1, "no space left", nil, "backup "+second)
	s.want(1, "disk is full", nil, "activate "+second)
	s.wantLive(first, "")
	if got := s.Shell(`cd "$1" && find releases backups -name '.put-*' -o -name '*.dump' -o -name "$2"`, s.base, third); got != "" {
		t.Errorf("left behind: %s", got)
	}

	s.Shell(`rm small/fill`)
	s.put(third, "")
	s.want(0, "", nil, "backup "+second)
	s.want(0, "live", nil, "activate "+second)
	s.wantLive(second, first)

	// It becomes full while the versions change.
	s.Write(s.base+"/at-helper", "rm at-helper; "+fill+"\n", "600")
	s.failing(1, "activate "+third)
	s.wantLive(second, first)
	s.Shell(`rm small/fill`)
	s.Write(s.base+"/at-previous", "rm at-previous; "+fill+"\n", "600")
	s.want(0, "live", nil, "activate "+third)
	stop()
	s.wantLive(third, second)
}

func TestOldReleasesGo(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	// The clocks of the computers differ: the first one is far in the future.
	future := "20991231-235959-abcdef0"
	s.runs(version(1), future)
	for n := 2; n <= 7; n++ {
		s.put(version(n), "")
	}
	// The clock of the server was a day ahead until now.
	s.Shell(`cd "$1/releases" && for v in *; do touch -d "$(date -d "@$(($(stat -c %Y "$v") + 86400))")" "$v"; done`, s.base)
	s.put(version(8), "")
	s.want(0, "", nil, "check "+version(8))
	got := s.status().Releases
	slices.Sort(got)
	want := []string{version(1), version(4), version(5), version(6), version(7), version(8), future}
	if !slices.Equal(got, want) {
		t.Errorf("releases = %q\nwant %q: the last five, the live and the previous one", got, want)
	}
	s.want(0, "live: "+future, nil, "rollback")
	s.wantLive(future, "")
}
