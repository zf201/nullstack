package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

// fake stands in for Go. Its Install writes a null that answers "version".
type fake struct {
	bin, latest           string
	latestErr, installErr error
	builds                string // what the installed null says it is, if not what was asked for
	during                func()
	asked                 int
	installed             []string
}

func (f *fake) Latest(context.Context) (string, error) { f.asked++; return f.latest, f.latestErr }
func (f *fake) BinDir(context.Context) (string, error) { return f.bin, nil }
func (f *fake) Install(ctx context.Context, v, dir string) error {
	f.installed = append(f.installed, v)
	if f.during != nil {
		f.during()
	}
	if f.installErr != nil {
		return f.installErr
	}
	if f.builds != "" {
		v = f.builds
	}
	return os.WriteFile(filepath.Join(dir, "null"), program(v), 0o755)
}

// program is a null that only knows its version.
func program(version string) []byte {
	return []byte("#!/bin/sh\necho 'null " + version + " (go1.26.0)'\n")
}

// installation is a Go bin folder with a null in it, and a fake Go around it.
func installation(t *testing.T, latest string) (*fake, string) {
	t.Helper()
	bin := t.TempDir()
	running := filepath.Join(bin, "null")
	if err := os.WriteFile(running, program("v0.1.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &fake{bin: bin, latest: latest}, running
}

func update(t *testing.T, f *fake, current, running string, checkOnly bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := Update(context.Background(), f, &out, current, running, checkOnly)
	return out.String(), err
}

func wants(t *testing.T, got string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(got, part) {
			t.Errorf("output %q does not say %q", got, part)
		}
	}
}

func TestUpToDate(t *testing.T) {
	f, running := installation(t, "v0.2.0")
	out, err := update(t, f, "v0.2.0", running, false)
	if err != nil || f.installed != nil {
		t.Errorf("err %v, installed %v; want nothing installed", err, f.installed)
	}
	wants(t, out, "v0.2.0 is up to date")
}

func TestUpdates(t *testing.T) {
	f, running := installation(t, "v0.10.0")
	out, err := update(t, f, "v0.9.0", running, false)
	if err != nil || !slices.Equal(f.installed, []string{"v0.10.0"}) {
		t.Errorf("err %v, installed %v; want exactly v0.10.0", err, f.installed)
	}
	wants(t, out, "v0.9.0 → v0.10.0", running)
	if strings.Contains(out, "stays at") {
		t.Errorf("output %q speaks of another copy", out)
	}
}

func TestNeverOlder(t *testing.T) {
	for _, current := range []string{"v0.3.0", "v0.3.0-rc.1", "v0.2.1-0.20261224120000-0123456789ab", "v1.0.0+dirty"} {
		f, running := installation(t, "v0.2.0")
		out, err := update(t, f, current, running, false)
		if err != nil || f.installed != nil {
			t.Errorf("%s: err %v, installed %v; want nothing installed", current, err, f.installed)
		}
		wants(t, out, current, "v0.2.0")
	}
}

func TestPreReleaseGetsItsRelease(t *testing.T) {
	for _, current := range []string{"v0.2.0-rc.1", "v0.0.0-20261224120000-0123456789ab"} {
		f, running := installation(t, "v0.2.0")
		out, err := update(t, f, current, running, false)
		if err != nil || !slices.Equal(f.installed, []string{"v0.2.0"}) {
			t.Errorf("%s: err %v, installed %v; want v0.2.0", current, err, f.installed)
		}
		wants(t, out, current+" → v0.2.0")
	}
}

func TestOtherLocation(t *testing.T) {
	f, _ := installation(t, "v0.2.0")
	other := filepath.Join(t.TempDir(), "null")
	if err := os.WriteFile(other, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := update(t, f, "v0.1.0", other, false)
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Updated "+filepath.Join(f.bin, "null"), other+", which stays at v0.1.0")
}

// The same file by another name is not another copy.
func TestSameLocationThroughLinks(t *testing.T) {
	f, running := installation(t, "v0.2.0")
	link := filepath.Join(t.TempDir(), "null")
	if err := os.Symlink(running, link); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "bin")
	if err := os.Symlink(f.bin, dir); err != nil {
		t.Fatal(err)
	}
	f.bin = dir
	out, err := update(t, f, "v0.1.0", link, false)
	if err != nil || strings.Contains(out, "stays at") {
		t.Errorf("err %v, output %q; want no word of another copy", err, out)
	}
	wants(t, out, "Updated")
}

func TestInstallFails(t *testing.T) {
	f, running := installation(t, "v0.2.0")
	f.installErr = errors.New("no space left")
	out, err := update(t, f, "v0.1.0", running, false)
	if !errors.Is(err, f.installErr) || !strings.Contains(err.Error(), "v0.1.0 stays") {
		t.Errorf("err = %v; want the error and that v0.1.0 stays", err)
	}
	if content, _ := os.ReadFile(running); !bytes.Equal(content, program("v0.1.0")) || strings.Contains(out, "Updated") {
		t.Errorf("content %q, output %q", content, out)
	}
}

func TestInstalledVersionIsVerified(t *testing.T) {
	f, running := installation(t, "v0.2.0")
	f.builds = "v0.1.0"
	out, err := update(t, f, "v0.1.0", running, false)
	if err == nil || !strings.Contains(err.Error(), "v0.1.0") || !strings.Contains(err.Error(), "v0.2.0") || strings.Contains(out, "Updated") {
		t.Errorf("err = %v, output %q; want the mismatch reported", err, out)
	}
}

func TestDevBuild(t *testing.T) {
	f, running := installation(t, "v0.2.0")
	out, err := update(t, f, "dev", running, false)
	if err != nil || f.installed != nil || f.asked != 0 {
		t.Errorf("err %v, installed %v, asked %d; want nothing done", err, f.installed, f.asked)
	}
	wants(t, out, "local build", "not replaced", "go install github.com/zf201/nullstack/cli/cmd/null@latest")

	out, err = update(t, f, "dev", running, true)
	if err != nil || f.installed != nil {
		t.Errorf("--check: err %v, installed %v", err, f.installed)
	}
	wants(t, out, "local build", "v0.2.0", "go install github.com/zf201/nullstack/cli/cmd/null@v0.2.0")
}

func TestCheckOnly(t *testing.T) {
	f, running := installation(t, "v0.2.0")
	out, err := update(t, f, "v0.1.0", running, true)
	if err != nil || f.installed != nil {
		t.Errorf("err %v, installed %v; want nothing installed", err, f.installed)
	}
	wants(t, out, "v0.1.0 → v0.2.0", "null update")
	out, err = update(t, f, "v0.2.0", running, true)
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "up to date")
}

func TestNothingReleased(t *testing.T) {
	for _, checkOnly := range []bool{false, true} {
		f, running := installation(t, "")
		out, err := update(t, f, "v0.0.0-20261224120000-0123456789ab", running, checkOnly)
		if err != nil || f.installed != nil {
			t.Errorf("err %v, installed %v", err, f.installed)
		}
		wants(t, out, "Nothing has been released yet")
	}
}

func TestVersionOfTheBuild(t *testing.T) {
	for _, test := range []struct{ version, sum, want string }{
		{"v0.1.0", "h1:x", "v0.1.0"},
		{"v0.0.0-20261224120000-0123456789ab", "h1:x", "v0.0.0-20261224120000-0123456789ab"},
		{"(devel)", "", "dev"},
		{"", "", "dev"},
		// From a clone, Go makes up a version from git, without a checksum.
		{"v0.0.0-20261224120000-0123456789ab+dirty", "", "dev"},
		{"v0.1.0", "", "dev"},
	} {
		info := &debug.BuildInfo{Main: debug.Module{Version: test.version, Sum: test.sum}}
		if got := version(info); got != test.want {
			t.Errorf("version(%q, %q) = %q, want %q", test.version, test.sum, got, test.want)
		}
	}
}

// fakeGo puts a shell script in the place of go. It notes every call: the folder,
// the arguments and some of the environment.
func fakeGo(t *testing.T, script string) (calls func() string) {
	t.Helper()
	tools := t.TempDir()
	log := filepath.Join(tools, "log")
	note := `echo "$PWD|$*|GO111MODULE=$GO111MODULE|GOWORK=$GOWORK|GOSUMDB=$GOSUMDB|GOFLAGS=$GOFLAGS" >> ` + log + "\n"
	if err := os.WriteFile(filepath.Join(tools, "go"), []byte("#!/bin/sh\n"+note+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+":/bin:/usr/bin")
	return func() string {
		content, _ := os.ReadFile(log)
		return string(content)
	}
}

// The newest version is by number, not by place or text, and no pre-release.
func TestIgnoresPreReleases(t *testing.T) {
	for _, test := range []struct{ versions, want string }{
		{"v0.10.0 v0.9.0 v0.2.0", "v0.10.0"},
		{"v0.2.0 v0.3.0-rc.1 v0.1.0", "v0.2.0"},
		{"v1.0.0 v0.20.0 v1.0.1", "v1.0.1"},
		{"v0.3.0-rc.1", ""},
		{"", ""},
	} {
		calls := fakeGo(t, "echo github.com/zf201/nullstack/cli "+test.versions+"\n")
		got, err := Toolchain{}.Latest(context.Background())
		if err != nil || got != test.want {
			t.Errorf("Latest of %q = %q, %v; want %q", test.versions, got, err, test.want)
		}
		wants(t, calls(), "|list -mod=readonly -modfile= -m -versions github.com/zf201/nullstack/cli|GO111MODULE=on|GOWORK=off|")
	}
}

func TestGoRunsOutsideTheProject(t *testing.T) {
	project := t.TempDir()
	t.Chdir(project)
	t.Setenv("GOFLAGS", "-trimpath")
	t.Setenv("GOSUMDB", "")
	calls := fakeGo(t, "")
	var stderr bytes.Buffer
	if err := (Toolchain{Stderr: &stderr}).Install(context.Background(), "v0.2.0", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	wants(t, calls(), "|install -mod=readonly github.com/zf201/nullstack/cli/cmd/null@v0.2.0|", "GOSUMDB=|GOFLAGS=-trimpath")
	real, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(calls()) {
		dir, _, _ := strings.Cut(line, "|")
		if dir == project || dir == real {
			t.Errorf("go ran in the project: %q", line)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the folder %s is still there: %v", dir, err)
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestSaysThatChecksumsAreOff(t *testing.T) {
	for _, test := range []struct{ sumdb, nosumdb, want string }{
		{"off", "", "GOSUMDB=off"},
		{"sum.golang.org", "github.com/zf201", "GONOSUMDB=github.com/zf201"},
		{"sum.golang.org", "example.com,github.com/zf*/*", "GONOSUMDB="},
		{"sum.golang.org", "github.com/zf201/nullstack/cli", "GONOSUMDB="},
		{"sum.golang.org", "github.com/zf201/nullstack/cli/cmd,github.com/other,example.com", ""},
		{"sum.golang.org", "", ""},
	} {
		// What go env says, which covers the user's settings file and GOPRIVATE.
		fakeGo(t, `[ "$1" = env ] && printf '%s\n' '`+test.sumdb+`' '`+test.nosumdb+"'\nexit 0\n")
		var stderr bytes.Buffer
		if err := (Toolchain{Stderr: &stderr}).Install(context.Background(), "v0.2.0", t.TempDir()); err != nil {
			t.Fatal(err)
		}
		got := stderr.String()
		if test.want == "" && got != "" || test.want != "" && (!strings.Contains(got, test.want) || strings.Count(got, "\n") != 1) {
			t.Errorf("GOSUMDB=%s GONOSUMDB=%s said %q; want %q in one line", test.sumdb, test.nosumdb, got, test.want)
		}
	}
}

// An interrupted Go leaves its work folder behind, so it gets one that null
// removes, where the user wants such folders to be.
func TestInstallLeavesNoWorkFolder(t *testing.T) {
	for _, own := range []string{"", t.TempDir()} {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		built := filepath.Join(t.TempDir(), "built")
		fakeGo(t, `if [ "$1" = env ]; then printf '%s\n' sum.golang.org '' '`+own+`'; exit 0; fi
mkdir "$GOTMPDIR/go-build1" && echo "$GOTMPDIR" > `+built+`
exit 1
`)
		if err := (Toolchain{Stderr: new(bytes.Buffer)}).Install(context.Background(), "v0.2.0", t.TempDir()); err == nil {
			t.Fatal("no error")
		}
		content, err := os.ReadFile(built)
		if err != nil {
			t.Fatal(err)
		}
		work, want := strings.TrimSpace(string(content)), own
		if want == "" {
			want = tmp
		}
		if filepath.Dir(work) != filepath.Clean(want) {
			t.Errorf("Go worked in %s, want a folder in %s", work, want)
		}
		if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the work folder %s is still there: %v", work, err)
		}
	}
}

func TestListFails(t *testing.T) {
	fakeGo(t, "echo 'dial tcp: no route to host' >&2\nexit 1\n")
	_, err := Toolchain{}.Latest(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no route to host") || !strings.Contains(err.Error(), "GOPROXY") {
		t.Errorf("err = %v; want Go's message and a hint", err)
	}
}

// Asked of the real go, which needs no network for it.
func TestBinDir(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	list := a + string(os.PathListSeparator) + b
	for _, test := range []struct{ gobin, gopath, goos, want string }{
		{"/x/bin", a, "", "/x/bin"},
		{"", a, "", filepath.Join(a, "bin")},
		{"", list, "", filepath.Join(a, "bin")},
		// Go would put programs for another system elsewhere, but null is for this one.
		{"", a, "plan9", filepath.Join(a, "bin")},
		{"some/bin", a, "", ""},
	} {
		t.Setenv("GOENV", "off")
		t.Setenv("GOBIN", test.gobin)
		t.Setenv("GOPATH", test.gopath)
		t.Setenv("GOOS", test.goos)
		got, err := Toolchain{Stderr: io.Discard}.BinDir(context.Background())
		if got != test.want || (err != nil) != (test.want == "") {
			t.Errorf("GOBIN=%q GOPATH=%q GOOS=%q: BinDir = %q, %v; want %q", test.gobin, test.gopath, test.goos, got, err, test.want)
		}
		if test.want == "" && err != nil && !strings.Contains(err.Error(), "some/bin") {
			t.Errorf("err = %v, want it to name the folder", err)
		}
	}
}

func TestToolchainWithoutGo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := (Toolchain{}).Latest(context.Background()); !errors.Is(err, ErrNoGo) {
		t.Errorf("err = %v, want ErrNoGo", err)
	}
}

// onlyNull fails the test unless the file holds the program of that version, and
// is the only thing in its folder.
func onlyNull(t *testing.T, path, version string) {
	t.Helper()
	if content, err := os.ReadFile(path); err != nil || !bytes.Equal(content, program(version)) {
		t.Errorf("%s holds %q, %v; want %s", path, content, err, version)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Errorf("the bin folder holds %v, %v; want only null", entries, err)
	}
}

// The new program is built and tried out beside the old one, which is replaced
// only then.
func TestReplacesOnlyWithAVersionThatRuns(t *testing.T) {
	for name, spoil := range map[string]func(*fake){
		"wrong version": func(f *fake) { f.builds = "v0.9.0" },
		"local build":   func(f *fake) { f.builds = "dev" },
		"install fails": func(f *fake) { f.installErr = errors.New("broken") },
	} {
		t.Run(name, func(t *testing.T) {
			f, running := installation(t, "v0.2.0")
			spoil(f)
			f.during = func() { onlyNullStays(t, running) }
			out, err := update(t, f, "v0.1.0", running, false)
			if err == nil || !strings.Contains(err.Error(), "v0.1.0 stays") || strings.Contains(out, "Updated") {
				t.Errorf("err = %v, output %q", err, out)
			}
			onlyNull(t, running, "v0.1.0")
		})
	}
}

// onlyNullStays says that the old program is still whole while Go builds.
func onlyNullStays(t *testing.T, path string) {
	t.Helper()
	if content, err := os.ReadFile(path); err != nil || !bytes.Equal(content, program("v0.1.0")) {
		t.Errorf("during the install %s holds %q, %v", path, content, err)
	}
}

func TestSuccessLeavesOnlyNull(t *testing.T) {
	f, running := installation(t, "v0.2.0")
	if _, err := update(t, f, "v0.1.0", running, false); err != nil {
		t.Fatal(err)
	}
	onlyNull(t, running, "v0.2.0")
}

func TestStoppedBeforeTheNewOneTakesOver(t *testing.T) {
	f, running := installation(t, "v0.2.0")
	ctx, cancel := context.WithCancel(context.Background())
	f.during = cancel
	err := Update(ctx, f, io.Discard, "v0.1.0", running, false)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
	onlyNull(t, running, "v0.1.0")
}

// With a folder that cannot be written to, Go would write into the running
// program, which macOS then kills at every later start.
func TestReadOnlyBinFolder(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write to any folder")
	}
	f, running := installation(t, "v0.2.0")
	if err := os.Chmod(f.bin, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(f.bin, 0o755) })
	_, err := update(t, f, "v0.1.0", running, false)
	if err == nil || !strings.Contains(err.Error(), "cannot write to "+f.bin) || !strings.Contains(err.Error(), "v0.1.0 stays") || f.installed != nil {
		t.Errorf("err = %v, installed %v", err, f.installed)
	}
	onlyNull(t, running, "v0.1.0")
}

func TestCreatesTheBinFolder(t *testing.T) {
	f, _ := installation(t, "v0.2.0")
	f.bin = filepath.Join(t.TempDir(), "go", "bin")
	if _, err := update(t, f, "v0.1.0", filepath.Join(t.TempDir(), "null"), false); err != nil {
		t.Fatal(err)
	}
	onlyNull(t, filepath.Join(f.bin, "null"), "v0.2.0")
}

// The copy in Go's bin folder may be another one than the one that was called.
// It is replaced only if it is an older release.
func TestLooksAtTheOtherCopy(t *testing.T) {
	for _, test := range []struct {
		there string
		want  []string // what the output says if it is left alone
	}{
		{"dev", []string{"local build"}},
		{"v0.3.0", []string{"v0.3.0"}},
		{"v0.2.0", []string{"already", "v0.2.0"}},
		{"v0.2.1-0.20261224120000-0123456789ab", []string{"v0.2.1-0.2026"}},
		{"", []string{"does not say which version it is"}},
		{"v0.1.5", nil},
		{"v0.2.0-rc.1", nil},
	} {
		t.Run(test.there, func(t *testing.T) {
			f, installed := installation(t, "v0.2.0")
			before := program(test.there)
			if test.there == "" {
				before = []byte("#!/bin/sh\nexit 2\n")
			}
			if err := os.WriteFile(installed, before, 0o755); err != nil {
				t.Fatal(err)
			}
			running := filepath.Join(t.TempDir(), "null")
			if err := os.WriteFile(running, program("v0.1.0"), 0o755); err != nil {
				t.Fatal(err)
			}
			out, err := update(t, f, "v0.1.0", running, false)
			if err != nil {
				t.Fatal(err)
			}
			if test.want == nil {
				onlyNull(t, installed, "v0.2.0")
				return
			}
			wants(t, out, append(test.want, installed, running)...)
			if content, _ := os.ReadFile(installed); !bytes.Equal(content, before) || f.installed != nil {
				t.Errorf("replaced: %q, installed %v", content, f.installed)
			}
		})
	}
}

// What the user builds for does not matter: null is updated for this machine.
// Go says what this machine is. null itself may have been built for another one,
// such as amd64 on a Mac that translates it.
func TestInstallIsForThisMachine(t *testing.T) {
	for _, test := range []struct{ env, want string }{
		{`printf '\n\n\nhostos\nhostarch\n'`, "hostos hostarch"},
		{`exit 1`, runtime.GOOS + " " + runtime.GOARCH}, // the install then says what is wrong
	} {
		t.Setenv("GOOS", "plan9")
		t.Setenv("GOARCH", "386")
		t.Setenv("GOBIN", "/elsewhere")
		seen := filepath.Join(t.TempDir(), "seen")
		calls := fakeGo(t, `[ "$1" = env ] && { `+test.env+`; exit; }
echo "$GOOS $GOARCH $GOBIN $*" > `+seen+"\n")
		dir := t.TempDir()
		if err := (Toolchain{Stderr: io.Discard}).Install(context.Background(), "v0.2.0", dir); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(seen)
		want := test.want + " " + dir + " install -mod=readonly github.com/zf201/nullstack/cli/cmd/null@v0.2.0\n"
		if err != nil || string(got) != want {
			t.Errorf("go got %q, %v; want %q", got, err, want)
		}
		wants(t, calls(), "|env GOSUMDB GONOSUMDB GOTMPDIR GOHOSTOS GOHOSTARCH|")
	}
}

// The real go, with a module proxy of two releases in a folder, and settings
// that are meant for a project.
func TestFlagsForProjectsDoNotBreakGo(t *testing.T) {
	proxy := t.TempDir()
	at := filepath.Join(proxy, module, "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	gomod := "module " + module + "\n\ngo 1.26.0\n"
	for _, v := range []string{"v0.1.0", "v0.2.0"} {
		var archive bytes.Buffer
		z := zip.NewWriter(&archive)
		for name, content := range map[string]string{"go.mod": gomod, "cmd/null/main.go": "package main\n\nfunc main() {}\n"} {
			w, err := z.Create(module + "@" + v + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(content))
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string]string{
			v + ".zip": archive.String(), v + ".mod": gomod,
			v + ".info": `{"Version":"` + v + `","Time":"2026-12-24T00:00:00Z"}`, "list": "v0.1.0\nv0.2.0\n",
		} {
			if err := os.WriteFile(filepath.Join(at, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	cache, err := exec.Command("go", "env", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOCACHE", strings.TrimSpace(string(cache)))
	t.Setenv("GOENV", "off")
	t.Setenv("GOPATH", t.TempDir())
	t.Setenv("GOMODCACHE", "") // in GOPATH: these releases must never get into the real cache
	t.Setenv("GOPROXY", "file://"+proxy)
	t.Setenv("GOSUMDB", "off")
	for _, flag := range []string{"-mod=vendor", "-modfile=" + filepath.Join(proxy, "other.mod")} {
		// -modcacherw so that the test can remove what Go downloads.
		t.Setenv("GOFLAGS", "-modcacherw "+flag)
		var stderr bytes.Buffer
		toolchain := Toolchain{Stderr: &stderr}
		if got, err := toolchain.Latest(context.Background()); got != "v0.2.0" || err != nil {
			t.Errorf("%s: Latest = %q, %v", flag, got, err)
		}
		dir := t.TempDir()
		if err := toolchain.Install(context.Background(), "v0.2.0", dir); err != nil {
			t.Errorf("%s: Install: %v, %s", flag, err, stderr.String())
		} else if _, err := os.Stat(filepath.Join(dir, "null")); err != nil {
			t.Error(err)
		}
	}
}
