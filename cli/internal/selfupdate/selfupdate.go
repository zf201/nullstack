// Package selfupdate replaces the installed null command with its newest release.
// It never touches a project.
package selfupdate

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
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
	// Install puts that version of null into BinDir.
	Install(ctx context.Context, version string) error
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
	if err := g.Install(ctx, latest); err != nil {
		return fmt.Errorf("the update failed, null %s stays: %w", current, err)
	}
	if err := verify(ctx, installed, latest); err != nil {
		return err
	}
	fmt.Fprintf(w, "Updated %s to %s.\n", installed, latest)
	if other {
		fmt.Fprintf(w, "The null you ran is another copy, %s, which stays at %s. Put %s first in your PATH, or remove that copy.\n", running, current, dir)
	}
	return nil
}

// verify asks the installed program which version it is.
func verify(ctx context.Context, path, want string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("installed %s, but %s does not run: %w", want, path, err)
	}
	if !slices.Contains(strings.Fields(string(out)), want) {
		return fmt.Errorf("installed %s, but %s says %q", want, path, strings.TrimSpace(string(out)))
	}
	return nil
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
