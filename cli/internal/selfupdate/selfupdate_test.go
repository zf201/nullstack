package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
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
	asked                 int
	installed             []string
}

func (f *fake) Latest(context.Context) (string, error) { f.asked++; return f.latest, f.latestErr }
func (f *fake) BinDir(context.Context) (string, error) { return f.bin, nil }
func (f *fake) Install(_ context.Context, v string) error {
	f.installed = append(f.installed, v)
	if f.installErr != nil {
		return f.installErr
	}
	if f.builds != "" {
		v = f.builds
	}
	return os.WriteFile(filepath.Join(f.bin, "null"), []byte("#!/bin/sh\necho 'null "+v+" (go1.26.0)'\n"), 0o755)
}

// installation is a Go bin folder with a null in it, and a fake Go around it.
func installation(t *testing.T, latest string) (*fake, string) {
	t.Helper()
	bin := t.TempDir()
	running := filepath.Join(bin, "null")
	if err := os.WriteFile(running, []byte("old"), 0o755); err != nil {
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
	if content, _ := os.ReadFile(running); string(content) != "old" || strings.Contains(out, "Updated") {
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
		wants(t, calls(), "|list -m -versions github.com/zf201/nullstack/cli|GO111MODULE=on|GOWORK=off|")
	}
}

func TestGoRunsOutsideTheProject(t *testing.T) {
	project := t.TempDir()
	t.Chdir(project)
	t.Setenv("GOFLAGS", "-trimpath")
	t.Setenv("GOSUMDB", "")
	calls := fakeGo(t, "")
	var stderr bytes.Buffer
	if err := (Toolchain{Stderr: &stderr}).Install(context.Background(), "v0.2.0"); err != nil {
		t.Fatal(err)
	}
	wants(t, calls(), "|install github.com/zf201/nullstack/cli/cmd/null@v0.2.0|", "GOSUMDB=|GOFLAGS=-trimpath")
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
		if err := (Toolchain{Stderr: &stderr}).Install(context.Background(), "v0.2.0"); err != nil {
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
		if err := (Toolchain{Stderr: new(bytes.Buffer)}).Install(context.Background(), "v0.2.0"); err == nil {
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

func TestBinDir(t *testing.T) {
	for _, test := range []struct{ gobin, gopath, want string }{
		{"/x/bin", "/y", "/x/bin"},
		{"", "/y:/z", "/y/bin"},
	} {
		fakeGo(t, `printf '%s\n' '`+test.gobin+`' '`+test.gopath+"'\n")
		if got, err := (Toolchain{}).BinDir(context.Background()); got != test.want || err != nil {
			t.Errorf("BinDir = %q, %v; want %q", got, err, test.want)
		}
	}
}

func TestToolchainWithoutGo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := (Toolchain{}).Latest(context.Background()); !errors.Is(err, ErrNoGo) {
		t.Errorf("err = %v, want ErrNoGo", err)
	}
}
