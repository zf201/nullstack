package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"example.com/app/internal/platform/testkit"
)

// Links in mails would open the app of another project.
func TestBaseURLHasTheWebPort(t *testing.T) {
	for base, right := range map[string]bool{
		"http://127.0.0.1:5174": true, "http://localhost:5174/": true, "https://shop.example.com": true, "http://127.0.0.1:5173": false, "http://127.0.0.1": false,
	} {
		err := sameWebPort(func(string) string { return base }, 5174)
		if (err == nil) != right {
			t.Errorf("sameWebPort(%s) = %v, want it right = %t", base, err, right)
		}
	}
}

func TestStopKillsWhatIgnoresTheSignal(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	p, err := start(&testkit.Buffer{}, "sh", "-c", `trap "" TERM; (trap "" TERM; while :; do sleep 0.1; done) & echo $! > "`+pidFile+`"; while :; do sleep 0.1; done`)
	if err != nil {
		t.Fatal(err)
	}
	grandchild := waitForPID(t, pidFile)
	p.stop(200*time.Millisecond, nil)
	waitUntilGone(t, p.cmd.Process.Pid)
	waitUntilGone(t, grandchild)
}

func TestStopWaitsForACleanEnd(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	var out testkit.Buffer
	p, err := start(&out, "sh", "-c", `trap 'sleep 0.3; echo cleaned up; exit 0' TERM; echo $$ > "`+ready+`"; while :; do sleep 0.05; done`)
	if err != nil {
		t.Fatal(err)
	}
	waitForPID(t, ready)
	p.stop(10*time.Second, nil)
	if !strings.Contains(out.String(), "cleaned up") {
		t.Errorf("output = %q, want the process to finish by itself", out.String())
	}
}

func TestScanSeesOnlyTheAppsFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.go", "x/q.sql", "go.mod"} {
		write(t, root, name, "1")
	}
	first := scan(root)
	for _, name := range []string{"web/node_modules/p/x.go", "web/dist/x.go", ".git/x.go", "web/src/app.ts", "notes.txt"} {
		write(t, root, name, "1")
	}
	if !first.same(scan(root)) {
		t.Error("a file that is not part of the app counts as a change")
	}
	for what, change := range map[string]func(){
		"a longer file": func() { write(t, root, "a.go", "12") },
		"a later file":  func() { os.Chtimes(filepath.Join(root, "x/q.sql"), time.Time{}, time.Now().Add(time.Hour)) },
		"a new file":    func() { write(t, root, "y/b.go", "") },
		"a lost file":   func() { os.Remove(filepath.Join(root, "go.mod")) },
	} {
		before := scan(root)
		change()
		if before.same(scan(root)) {
			t.Errorf("%s does not count as a change", what)
		}
	}
}

const fakeApp = `package main

import (
	"fmt"
	"os"
	"time"
)

func main() {
	if os.Args[1] == "migrate" {
		fmt.Println("nothing to apply")
		return
	}
	fmt.Println("serving VERSION")
	time.Sleep(time.Hour)
}
`

func TestFailedBuildKeepsTheOldAPI(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module x\n\ngo 1.27\n")
	write(t, root, "cmd/app/main.go", strings.Replace(fakeApp, "VERSION", "one", 1))
	t.Chdir(root)
	var out testkit.Buffer
	api := &apiServer{out: &out, bin: t.TempDir(), grace: time.Second}
	defer api.stop(nil)

	api.rebuild(t.Context(), nil)
	eventually(t, "the first version", func() bool { return strings.Contains(out.String(), "serving one") })
	first := api.process

	write(t, root, "cmd/app/main.go", "package main\n\nfunc main() { oops }\n")
	api.rebuild(t.Context(), nil)
	if api.process != first || first.ended() || !strings.Contains(out.String(), "✗ the build failed, the old version keeps running\n") || !strings.Contains(out.String(), "undefined: oops") {
		t.Errorf("the old version still runs = %t; output %s", !first.ended(), out.String())
	}

	write(t, root, "cmd/app/main.go", strings.Replace(fakeApp, "VERSION", "two", 1))
	api.rebuild(t.Context(), nil)
	eventually(t, "the second version", func() bool { return strings.Contains(out.String(), "serving two") })
	if !strings.Contains(out.String(), "✓ repaired, built in") {
		t.Errorf("output %s, want that the build is repaired", out.String())
	}
	if !first.ended() {
		t.Error("the old version still runs beside the new one")
	}

	second := api.process
	write(t, root, "cmd/app/main_test.go", "package main\n")
	api.rebuild(t.Context(), nil)
	if api.process != second {
		t.Error("the app was restarted although nothing in it changed")
	}

	write(t, root, "cmd/app/main_test.go", "package main\n\nfunc {\n")
	write(t, root, "cmd/app/more.go", "package main\n\nfunc {\n")
	api.rebuild(t.Context(), nil)
	os.Remove("cmd/app/more.go")
	api.rebuild(t.Context(), nil)
	if api.process != second || strings.Count(out.String(), "repaired") != 2 {
		t.Errorf("output %s, want that undoing a change repairs it too", out.String())
	}
}

func TestTakenPort(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	n, _ := strconv.Atoi(port)
	err = portFree("WEB_PORT", n)
	if err == nil || !strings.Contains(err.Error(), port) || !strings.Contains(err.Error(), "WEB_PORT") {
		t.Errorf("error = %v, want the port and the setting", err)
	}
	l.Close()
	if err := portFree("WEB_PORT", n); err != nil {
		t.Errorf("error = %v for a free port", err)
	}
}

// Two terminals with null dev, or what is left after it was killed.
func TestSecondDevNamesTheFirst(t *testing.T) {
	root := t.TempDir()
	write(t, root, "cmd/dev/main.go", "package main\n")
	write(t, root, "go.mod", "module x\n")
	t.Chdir(root)
	var ports []int
	for range 2 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		ports = append(ports, l.Addr().(*net.TCPAddr).Port)
	}
	first := fmt.Sprintf(`case "$*" in
*"-p 6 "*) echo p6; echo c%%s; echo n%s;;
*cwd*) echo p7; echo capp1; echo n%s;;
*"TCP:%d "*) echo p7; echo R6; echo capp1;;
*) echo p8; echo R6; echo cnode;;
esac`, root, root, ports[0])
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	setEnv(t, "PORT", strconv.Itoa(ports[0]))
	t.Setenv("WEB_PORT", strconv.Itoa(ports[1]))
	for parent, stop := range map[string]string{"dev-1f": "kill 6, or Ctrl+C where null dev runs", "launchd": "kill 7 8"} {
		program(t, bin, "lsof", fmt.Sprintf(first, parent))
		want := "this project already runs: app1, process 7, and node, process 8\nTo stop it: " + stop
		if code, _, stderr := runIn(t, root, "dev"); code != 1 || stderr != want+"\n" {
			t.Errorf("dev = %d, %q; want %q", code, stderr, want)
		}
		if err := alreadyRuns(t.Context(), ports...); err == nil || err.Error() != want {
			t.Errorf("under %s: error = %v, want %s", parent, err, want)
		}
	}
	// It may be something that the user has started.
	program(t, bin, "lsof", strings.Replace(fmt.Sprintf(first, "zsh"), "app1", "node", 2))
	want := "programs in this project's folder have its ports: node, process 7, and node, process 8\nTo stop them: kill 7 8"
	if err := alreadyRuns(t.Context(), ports...); err == nil || err.Error() != want {
		t.Errorf("error = %v, want %s", err, want)
	}
	want = "a program in this project's folder has the port: node, process 8\nTo stop it: kill 8"
	if err := alreadyRuns(t.Context(), ports[1]); err == nil || err.Error() != want {
		t.Errorf("error = %v, want %s", err, want)
	}
	program(t, bin, "lsof", "exit 1")
	if err := alreadyRuns(t.Context(), ports...); err != nil {
		t.Errorf("error = %v although nobody knows whose they are", err)
	}
}

func TestWebPort(t *testing.T) {
	for value, want := range map[string]int{"": 5173, "3000": 3000, "x": 0, "70000": 0} {
		got, err := webPort(func(string) string { return value })
		if got != want || (err != nil) != (want == 0) {
			t.Errorf("webPort(%q) = %d, %v; want %d", value, got, err, want)
		}
	}
}

func TestLabelledLinesStayWhole(t *testing.T) {
	var out strings.Builder
	c := &console{w: &out}
	api, web := c.labelled("api", false), c.labelled("web", false)
	api.Write([]byte("one\ntw"))
	web.Write([]byte("three\n"))
	api.Write([]byte("o\nlast"))
	api.flush()
	if want := "api │ one\nweb │ three\napi │ two\napi │ last\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func TestConsoleTellsWhenNobodyReads(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	stopped := false
	c := &console{w: w, closed: func() { stopped = true }}
	c.Write([]byte("x"))
	if !stopped {
		t.Error("a closed output did not stop the command")
	}
}

func TestLastWordsOfTheAPIAreShown(t *testing.T) {
	for name, end := range map[string]func(a *apiServer){
		"stopped": func(a *apiServer) { a.stop(nil) },
		"crashed": func(a *apiServer) { <-a.ended(); a.reportEnd() },
	} {
		script := "printf 'last words'"
		if name == "stopped" {
			script += "; while :; do sleep 0.05; done"
		}
		out := &testkit.Buffer{}
		label := (&console{w: out}).labelled("api", false)
		p, err := start(label, "sh", "-c", script)
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, "the output", func() bool {
			label.mu.Lock()
			defer label.mu.Unlock()
			return len(label.partial) > 0
		})
		end(&apiServer{out: label, process: p, grace: time.Second})
		if !strings.Contains(out.String(), "api │ last words\n") {
			t.Errorf("%s: output = %q, want the unfinished line", name, out.String())
		}
	}
}

// The whole command, with stand-ins for the app and the web server.
func TestDev(t *testing.T) {
	url, _ := noted(t, fstest.MapFS{"00001_a.sql": file("CREATE TABLE a ();")})
	setEnv(t, "DATABASE_URL", url)
	t.Setenv("PORT", freePort(t))
	t.Setenv("WEB_PORT", freePort(t))
	root := t.TempDir()
	write(t, root, "go.mod", "module x\n\ngo 1.27\n")
	write(t, root, "cmd/app/main.go", strings.Replace(fakeApp, "VERSION", "one", 1))
	write(t, root, "db/migrations/00001_a.sql", "CREATE TABLE a ();")
	program(t, filepath.Join(root, "web/node_modules/.bin"), "vite", "sleep 60")
	// The migration is edited while the first build runs.
	real, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	program(t, bin, "go", `[ -e changed ] || { touch changed; echo 'CREATE TABLE a (x int, y int);' > db/migrations/00001_a.sql; }
exec "`+real+`" "$@"`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Chdir(root)

	unlock, _ := lockProject(syscall.LOCK_EX)
	if code, _, stderr := runIn(t, root, "dev"); code != 1 || !strings.Contains(stderr, "null db reset is running") {
		t.Errorf("dev during a reset = %d, %q; want a refusal", code, stderr)
	}
	unlock()

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var out testkit.Buffer
	ended := make(chan int)
	go func() { ended <- run(ctx, []string{"dev"}, nil, &out, &out) }()
	eventually(t, "the app", func() bool { return strings.Contains(out.String(), "serving one") })
	if _, free := lockProject(syscall.LOCK_EX); free {
		t.Error("a reset would not see that null dev runs")
	}
	write(t, root, "cmd/app/main.go", strings.Replace(fakeApp, "VERSION", "two", 1))
	eventually(t, "the next build", func() bool { return strings.Contains(out.String(), "serving two") })
	stop()
	<-ended
	if said := out.String(); strings.Count(said, "00001_a.sql changed after it was applied") != 1 || strings.Count(said, "built in") != 2 {
		t.Errorf("output = %s, want one warning, from the first build that counts", said)
	}
}
