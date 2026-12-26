package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/remote"
)

// Binary is the app of one commit, built for the server.
type Binary struct {
	File string
	Sum  string // SHA-256, as remote.sh wants it
	Size int64
}

// Build builds a commit in the folder work. The same commit gives the same bytes, with the
// same versions of Go and Node.js: that is how a second try finds its upload on the server.
func (r Repo) Build(ctx context.Context, c Commit, arch, work string) (b Binary, err error) {
	root, err := r.Export(ctx, c, work)
	if err != nil {
		return b, err
	}
	if err := r.buildWeb(ctx, root); err != nil {
		return b, err
	}
	b.File = filepath.Join(work, "app")
	// -trimpath: without the folders of this computer. The flags are also in GOFLAGS, because
	// something there wins over the ones that a person has set with go env -w.
	err = run(ctx, root, []string{"GOFLAGS=-trimpath", "CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + arch, "GOAMD64=v1", "GOARM64=v8.0"},
		"go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w -X main.version="+c.Version(), "-o", b.File, "./cmd/app")
	if err != nil {
		return b, err
	}
	file, err := os.Open(b.File)
	if err != nil {
		return b, err
	}
	defer file.Close()
	sum := sha256.New()
	b.Size, err = io.Copy(sum, file)
	b.Sum = fmt.Sprintf("%x", sum.Sum(nil))
	return b, err
}

// buildWeb builds the web app, which the binary then has in it. The packages are those of
// the person, since installing them again takes long and needs the network.
func (r Repo) buildWeb(ctx context.Context, root string) error {
	if _, err := os.Stat(filepath.Join(root, "web", "package.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	packages := filepath.Join(r.Root, "web", "node_modules")
	if err := samePackages(filepath.Join(root, "web", "package-lock.json"), filepath.Join(packages, ".package-lock.json")); err != nil {
		return err
	}
	if err := os.Symlink(packages, filepath.Join(root, "web", "node_modules")); err != nil {
		return err
	}
	return run(ctx, root, nil, "npm", "run", "build", "--prefix", "web")
}

// samePackages compares the lock file of the commit with the one that npm keeps of what it
// has installed. After a git pull they can differ, and the build would then have the old
// packages.
func samePackages(wanted, installed string) error {
	type lock struct {
		Packages map[string]struct {
			Version, Integrity          string
			Optional, DevOptional, Peer bool
		}
	}
	read := func(file string) (l lock, err error) {
		content, err := os.ReadFile(file)
		if err == nil {
			err = json.Unmarshal(content, &l)
		}
		return l, err
	}
	want, err := read(wanted)
	if err != nil {
		return fmt.Errorf("web/package-lock.json: %w", err)
	}
	const fix = "run: npm ci --prefix web"
	have, err := read(installed)
	if err != nil {
		return errors.New("the packages of the web app are not installed, " + fix)
	}
	differ := func(name string) error {
		return fmt.Errorf("the installed packages of the web app are not those of web/package-lock.json (%s), %s", remote.Printable(name), fix)
	}
	for name, p := range want.Packages {
		// npm leaves out those for other systems.
		if _, there := have.Packages[name]; !there && name != "" && !p.Optional && !p.DevOptional && !p.Peer {
			return differ(name)
		}
	}
	for name, p := range have.Packages {
		if w, there := want.Packages[name]; !there || w.Version != p.Version || w.Integrity != p.Integrity {
			return differ(name)
		}
	}
	return nil
}

// BuildError has what a program said that did not build.
type BuildError struct{ Command, Said string }

func (e *BuildError) Error() string { return e.Command + " failed:\n" + e.Said }

func run(ctx context.Context, dir string, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	// What the web app is built from must be in the commit: Vite puts VITE_ variables into
	// it, and builds something else if NODE_ENV is set.
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "VITE_") || strings.HasPrefix(v, "NODE_ENV=") || strings.HasPrefix(v, "GOEXPERIMENT=") || strings.HasPrefix(v, "GOFIPS140=")
	})
	cmd.Env = append(cmd.Env, env...)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, exec.ErrNotFound):
		return fmt.Errorf("%s is not installed, or not in PATH", name)
	case err != nil:
		text := strings.TrimSpace(remote.Printable(string(out)))
		if text == "" {
			text = err.Error()
		}
		return &BuildError{name + " " + args[0], text}
	}
	return nil
}
