// Package selfupdate replaces the installed null command with its newest release.
// It never touches a project.
package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
)

const (
	module  = "github.com/zf201/nullstack/cli"
	command = module + "/cmd/null"
)

// Go is what an update needs from the Go toolchain.
type Go interface {
	// Latest returns the newest release, or "" if there is none yet.
	Latest(ctx context.Context) (string, error)
	// Install builds that version of null into the folder dir.
	Install(ctx context.Context, version, dir string) error
	BinDir(ctx context.Context) (string, error)
}

// Current returns the version of the running program, or "dev" for a local build.
func Current() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	return version(info)
}

func version(info *debug.BuildInfo) string {
	// Only a downloaded module has a checksum. For a build from a clone, Go
	// makes up a version from the state of git.
	if info.Main.Sum == "" || !semver.MatchString(info.Main.Version) {
		return "dev"
	}
	return info.Main.Version
}

// Update installs the newest release if it is newer than current, and says on w
// what it did. running is the path of the program that was called. With
// checkOnly, nothing is installed.
func Update(ctx context.Context, g Go, w io.Writer, current, running string, checkOnly bool) error {
	local := !semver.MatchString(current)
	if local && !checkOnly {
		fmt.Fprintf(w, "This null is a local build, which is not replaced: it may hold changes that no release has.\nTo install the newest release instead: go install %s@latest\n", command)
		return nil
	}
	latest, err := g.Latest(ctx)
	switch {
	case err != nil:
		return err
	case latest == "":
		fmt.Fprintln(w, "Nothing has been released yet, so there is nothing to install.")
		return nil
	case local:
		fmt.Fprintf(w, "This null is a local build. The newest release is %s: go install %s@%[1]s\n", latest, command)
		return nil
	}
	switch c := compare(latest, current); {
	case c == 0:
		fmt.Fprintf(w, "null %s is up to date.\n", current)
		return nil
	case c < 0:
		fmt.Fprintf(w, "null %s is newer than the newest release, %s. Nothing to install.\n", current, latest)
		return nil
	}
	fmt.Fprintf(w, "null %s → %s\n", current, latest)
	if checkOnly {
		fmt.Fprintln(w, "To install it: null update")
		return nil
	}

	dir, err := g.BinDir(ctx)
	if err != nil {
		return err
	}
	installed := filepath.Join(dir, "null")
	// Asked before the install, which replaces the file.
	other := realPath(running) != realPath(installed)
	elsewhere := fmt.Sprintf("The null you ran is another copy, %s, which stays at %s. Put %s first in your PATH, or remove that copy.\n", running, current, dir)
	if other {
		why, err := keeps(ctx, installed, latest)
		if err != nil {
			return err
		}
		if why != "" {
			fmt.Fprintf(w, "%s %s, so it is not replaced.\n%s", installed, why, elsewhere)
			return nil
		}
	}
	if err := install(ctx, g, installed, latest); err != nil {
		return fmt.Errorf("the update failed, null %s stays: %w", current, err)
	}
	fmt.Fprintf(w, "Updated %s to %s.\n", installed, latest)
	if other {
		fmt.Fprint(w, elsewhere)
	}
	return nil
}

// keeps says why the program at path, which is not the one that was called,
// must not give way to latest, or "" if it may.
func keeps(ctx context.Context, path, latest string) (why string, err error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	there, err := versionOf(ctx, path)
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil:
		return fmt.Sprintf("does not say which version it is (%v)", err), nil
	case !semver.MatchString(there):
		return "is a local build, which may hold changes that no release has", nil
	case compare(latest, there) == 0:
		return "is already " + there, nil
	case compare(latest, there) < 0:
		return fmt.Sprintf("is %s, newer than the newest release", there), nil
	}
	return "", nil
}

// install puts that version of null at path. It is built in a folder beside it
// and replaces what is there only once it has run, in one step. So a failure
// leaves the old program as it was, and Go never writes into a program that is
// running, which macOS would then kill at every later start.
func install(ctx context.Context, g Go, path, version string) error {
	dir := filepath.Dir(path)
	var temp string
	err := os.MkdirAll(dir, 0o777)
	if err == nil {
		temp, err = os.MkdirTemp(dir, ".null-update-")
	}
	if err != nil {
		return fmt.Errorf("cannot write to %s: %w", dir, err)
	}
	defer os.RemoveAll(temp)

	if err := g.Install(ctx, version, temp); err != nil {
		return err
	}
	built := filepath.Join(temp, "null")
	got, err := versionOf(ctx, built)
	switch {
	case err != nil:
		return fmt.Errorf("the new null does not run: %w", err)
	case got != version:
		return fmt.Errorf("the new null says it is %s, not %s", got, version)
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return os.Rename(built, path)
}

// versionOf asks a null which version it is.
func versionOf(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	// An older null hands "version" to the project around it.
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(out))
	if len(fields) < 2 || fields[0] != "null" {
		return "", fmt.Errorf("it answers %q", strings.TrimSpace(string(out)))
	}
	return fields[1], nil
}

func realPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

// semver matches a version as Go writes it: the three numbers, what makes it a
// pre-release, and what says nothing about its order.
var semver = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// compare says whether the release is newer than (1), the same as (0) or older
// than (-1) the version current. Both must match semver.
func compare(release, current string) int {
	r, c := semver.FindStringSubmatch(release), semver.FindStringSubmatch(current)
	for i := 1; i <= 3; i++ {
		// Without leading zeros, a longer number is a larger one.
		if n := len(r[i]) - len(c[i]); n != 0 {
			return max(-1, min(1, n))
		}
		if n := strings.Compare(r[i], c[i]); n != 0 {
			return n
		}
	}
	// A release comes after its pre-releases.
	if c[4] != "" {
		return 1
	}
	return 0
}
