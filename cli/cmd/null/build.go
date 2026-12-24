package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// oldAfter is the age at which what calls left in the cache is removed.
const oldAfter = 24 * time.Hour

// unusedAfter is the age at which all that a project has in the cache is removed.
const unusedAfter = 30 * 24 * time.Hour

// build builds the project's cmd/dev into the cache folder and returns the
// binary. "go run" would not do: it keeps neither the exit code nor the signals
// sent to it. If a signal arrives, build stops Go and returns it.
func build(root string, signals <-chan os.Signal) (binary string, stopped os.Signal, err error) {
	if _, err := exec.LookPath("go"); err != nil {
		return "", nil, goMissing(root)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", nil, err
	}
	// One folder for each project, named so that a person can tell which is which.
	all := filepath.Join(cache, "nullstack", "dev")
	sum := sha256.Sum256([]byte(root))
	name := []rune(filepath.Base(root))
	dir := filepath.Join(all, fmt.Sprintf("%s-%x", string(name[:min(len(name), 40)]), sum[:8]))
	forgetRemoved(all)
	forgetUnused(all, dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	// Each call builds in a folder of its own, so that calls do not disturb each
	// other.
	work, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(work)
	if err := remember(dir, work, root); err != nil {
		return "", nil, err
	}

	next := filepath.Join(work, "dev")
	// Go leaves a file alone that is already what it would build, so starting
	// from the last build saves linking it again.
	if last, err := os.ReadFile(lastUsed(dir)); err == nil {
		if err := os.WriteFile(next, last, 0o700); err != nil {
			return "", nil, err
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Without the state of git, a commit is no change of the commands.
	cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", next, "./cmd/dev")
	cmd.Dir = root
	// The commands run here, whatever the caller builds for.
	// Interrupted, Go leaves its work folder behind, so it gets the one that is
	// removed here.
	cmd.Env = append(cmd.Environ(), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH, "GOTMPDIR="+work)
	said := &goOutput{w: newConsole(os.Stderr, nil), begin: time.Now()} // standard output is the command's
	cmd.Stdout, cmd.Stderr = said, said
	hide := watch(said.w, said.status)
	// Interrupted, Go stops what it started before it ends.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		hide()
		return "", nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case stopped = <-signals:
		cancel()
		<-done
		hide()
		return "", stopped, nil
	case err := <-done:
		hide()
		said.report()
		// Go can end by the same signal before null has seen it.
		select {
		case stopped = <-signals:
			return "", stopped, nil
		default:
		}
		if err != nil {
			return "", nil, err
		}
	}

	binary, err = keep(dir, next)
	if err != nil {
		return "", nil, err
	}
	removeOld(dir)
	return binary, nil, nil
}

// keep moves a build to a path that only ever holds this content, so that each
// call runs what it has built itself, whatever other calls build meanwhile. The
// build that is there already is kept, because macOS checks a new file when it
// first runs.
func keep(dir, next string) (binary string, err error) {
	built, err := os.ReadFile(next)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(built)
	binary = filepath.Join(dir, fmt.Sprintf("dev-%x", sum[:8]))
	now := time.Now()
	// Its time says when it was last used.
	err = os.Chtimes(binary, now, now)
	if errors.Is(err, os.ErrNotExist) {
		err = os.Rename(next, binary)
	}
	return binary, err
}

// lastUsed returns the build of dir that was used last, or "".
func lastUsed(dir string) (path string) {
	var latest time.Time
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "dev-") {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().After(latest) {
			path, latest = filepath.Join(dir, entry.Name()), info.ModTime()
		}
	}
	return path
}

// removeOld removes builds that no call has used for a while, and the work
// folders of calls that were killed. Not at once: another call may be about to
// run a build, or still be working in its folder.
func removeOld(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "dev-") && !strings.HasPrefix(entry.Name(), "build-") {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > oldAfter {
			os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
	}
}

// projectFile says in a cache folder which project it belongs to.
const projectFile = "project"

func remember(dir, work, root string) error {
	// Complete at once, because other calls read it.
	next := filepath.Join(work, projectFile)
	if err := os.WriteFile(next, []byte(root), 0o600); err != nil {
		return err
	}
	return os.Rename(next, filepath.Join(dir, projectFile))
}

// forgetRemoved removes the builds of projects whose folder no longer exists.
// Nothing depends on it, so errors are left for the next call.
func forgetRemoved(all string) {
	files, _ := filepath.Glob(filepath.Join(all, "*", projectFile))
	for _, file := range files {
		root, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if _, err := os.Stat(string(root)); errors.Is(err, os.ErrNotExist) {
			os.RemoveAll(filepath.Dir(file))
		}
	}
}

// cacheFolder is how build names the folder of a project.
var cacheFolder = regexp.MustCompile(`-[0-9a-f]{16}$`)

// forgetUnused removes the builds of projects in which null was not called for a
// long time, but never those in keep. Every call changes the project's folder, so
// its time says when that was. A command that still runs goes on without its file.
func forgetUnused(all, keep string) {
	entries, _ := os.ReadDir(all)
	for _, entry := range entries {
		dir := filepath.Join(all, entry.Name())
		if !entry.IsDir() || dir == keep || !cacheFolder.MatchString(entry.Name()) { // a link is no folder
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > unusedAfter {
			os.RemoveAll(dir)
		}
	}
}

// goMissing names the version of Go that the project needs.
func goMissing(root string) error {
	version := ""
	if mod, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		if found := regexp.MustCompile(`(?m)^go (\S+)`).FindSubmatch(mod); found != nil {
			version = " " + string(found[1])
		}
	}
	return fmt.Errorf("this project needs Go%s, which is not installed or not in PATH: https://go.dev/dl", version)
}
