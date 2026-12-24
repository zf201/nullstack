package selfupdate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ErrNoGo says that there is no go command to update with.
var ErrNoGo = errors.New("go is not installed or not in PATH")

// Toolchain is the Go of the user, with their settings. Stderr is where Go tells
// what it does while it installs.
type Toolchain struct{ Stderr io.Writer }

// Latest asks for the releases. Go leaves out the ones that were retracted.
//
// Flags in the user's GOFLAGS that are meant for a project, such as -mod=vendor,
// would make Go fail outside of one, so the calls say otherwise themselves.
func (t Toolchain) Latest(ctx context.Context) (string, error) {
	var stderr strings.Builder
	out, err := t.run(ctx, &stderr, nil, "list", "-mod=readonly", "-modfile=", "-m", "-versions", module)
	if errors.Is(err, ErrNoGo) {
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("%s\nnull could not ask for the releases. If Go's message does not say why, the network or GOPROXY may be the reason (%w)", strings.TrimSpace(stderr.String()), err)
	}
	latest := ""
	// The first field is the module, the rest are its versions.
	for _, v := range strings.Fields(out) {
		if m := semver.FindStringSubmatch(v); m != nil && m[4] == "" && (latest == "" || compare(v, latest) > 0) {
			latest = v
		}
	}
	return latest, nil
}

func (t Toolchain) Install(ctx context.Context, version, dir string) error {
	// GONOSUMDB is GOPRIVATE if it is not set itself. If this fails, the
	// install says what is wrong.
	out, _ := t.run(ctx, io.Discard, nil, "env", "GOSUMDB", "GONOSUMDB", "GOTMPDIR", "GOHOSTOS", "GOHOSTARCH")
	settings := append(strings.Split(out, "\n"), "", "", "", "", "")
	if off := unverified(settings[0], settings[1]); off != "" {
		fmt.Fprintf(t.Stderr, "note: your Go settings (%s) switch off checksum verification for null, so Go installs it unverified.\n", off)
	}
	// Interrupted, Go leaves its work folder behind, so it gets one that is
	// removed here.
	work, err := os.MkdirTemp(settings[2], "null-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	// null is for this machine, whatever the user builds for, and whatever the
	// running null was built for.
	goos, goarch := cmp.Or(settings[3], runtime.GOOS), cmp.Or(settings[4], runtime.GOARCH)
	env := []string{"GOBIN=" + dir, "GOOS=" + goos, "GOARCH=" + goarch, "GOTMPDIR=" + work}
	_, err = t.run(ctx, t.Stderr, env, "install", "-mod=readonly", command+"@"+version)
	if err != nil && !errors.Is(err, ErrNoGo) {
		return fmt.Errorf("go install: %w", err)
	}
	return err
}

// BinDir is where "go install" puts programs for this machine.
func (t Toolchain) BinDir(ctx context.Context) (string, error) {
	out, err := t.run(ctx, t.Stderr, nil, "env", "GOBIN", "GOPATH")
	if err != nil {
		return "", err
	}
	dir, gopath, _ := strings.Cut(out, "\n")
	if dir == "" {
		list := filepath.SplitList(strings.TrimSpace(gopath))
		if len(list) == 0 {
			return "", errors.New("go has neither GOBIN nor GOPATH")
		}
		dir = filepath.Join(list[0], "bin")
	}
	// Go refuses to install into a relative folder.
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("Go's bin folder %s is not an absolute path, see GOBIN and GOPATH", dir)
	}
	return dir, nil
}

// unverified returns the setting by which Go would not check null against the
// checksum database, or "". It is the user's own choice, so null only says so.
func unverified(sumdb, patterns string) string {
	if sumdb == "off" {
		return "GOSUMDB=off"
	}
	for _, pattern := range strings.Split(patterns, ",") {
		if matchesPrefix(pattern, module) {
			return "GONOSUMDB=" + patterns + ", which GOPRIVATE also sets"
		}
	}
	return ""
}

// matchesPrefix says whether the glob pattern matches as many leading elements of
// the module path as it has itself, as Go reads GONOSUMDB.
func matchesPrefix(pattern, module string) bool {
	pattern = strings.TrimSuffix(pattern, "/")
	elements := strings.Split(module, "/")
	n := strings.Count(pattern, "/") + 1
	if pattern == "" || n > len(elements) {
		return false
	}
	ok, _ := path.Match(pattern, strings.Join(elements[:n], "/"))
	return ok
}

// run runs go in an empty folder, so that no project's go.mod, go.work, vendor
// folder or toolchain line has a say, and returns what it prints. When ctx ends,
// Go is interrupted. env is added to the environment.
func (t Toolchain) run(ctx context.Context, stderr io.Writer, env []string, args ...string) (string, error) {
	if _, err := exec.LookPath("go"); err != nil {
		return "", ErrNoGo
	}
	dir, err := os.MkdirTemp("", "null-update-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	var out strings.Builder
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	// Without a go.mod, "go list -m" needs module mode to be on, which a user's
	// GO111MODULE=auto does not give.
	cmd.Env = append(os.Environ(), "PWD="+dir, "GO111MODULE=on", "GOWORK=off")
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdout, cmd.Stderr = &out, stderr
	// Interrupted, Go stops what it started before it ends.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	return out.String(), err
}
