package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	if work, err = filepath.EvalSymlinks(work); err != nil {
		return b, err
	}
	root, err := r.Export(ctx, c, work)
	if err != nil {
		return b, err
	}
	top := filepath.Join(work, "code")
	if err := noLinksOut(top); err != nil {
		return b, err
	}
	workspace, err := onlyFromRepo(ctx, root, top)
	if err != nil {
		return b, err
	}
	if err := r.buildWeb(ctx, root, top); err != nil {
		return b, err
	}
	b.File = filepath.Join(work, "app")
	// -trimpath: without the folders of this computer. The flags are also in GOFLAGS, because
	// something there wins over the ones that a person has set with go env -w.
	err = run(ctx, root, []string{"GOWORK=" + workspace, "GOFLAGS=-trimpath", "CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + arch, "GOAMD64=v1", "GOARM64=v8.0"},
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

// leadsOut reports whether a path ends outside of the folder top, also through links.
func leadsOut(top, path string) bool {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	below, err := filepath.Rel(top, path)
	return err != nil || below == ".." || strings.HasPrefix(below, "../")
}

// noLinksOut refuses links in the commit that lead out of it: the commit has only their
// names, and the build would take what is there on this computer.
func noLinksOut(top string) error {
	return filepath.WalkDir(top, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&fs.ModeSymlink == 0 {
			return err
		}
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if filepath.IsAbs(target) || leadsOut(top, path) || leadsOut(top, filepath.Join(filepath.Dir(path), target)) {
			name, _ := filepath.Rel(top, path)
			return fmt.Errorf("%s is a link to %s, which is outside of this repository and so not in the commit.\nPut the file itself into the repository", remote.Printable(name), remote.Printable(target))
		}
		return nil
	})
}

// onlyFromRepo refuses Go code from a folder outside of the repository: it is not in the
// commit, so the same version could be something else tomorrow. It returns the go.work that
// counts, or off.
func onlyFromRepo(ctx context.Context, root, top string) (workspace string, err error) {
	type file struct {
		Replace []struct {
			New struct{ Path, Version string }
		}
		Use []struct{ DiskPath string }
	}
	read := func(kind, name string) (f file, err error) {
		cmd := exec.CommandContext(ctx, "go", kind, "edit", "-json", name)
		cmd.Dir = filepath.Dir(name)
		cmd.Env = append(cmd.Environ(), "GOFLAGS=", "GOWORK=off")
		out, err := cmd.Output()
		if err == nil {
			err = json.Unmarshal(out, &f)
		}
		if err != nil {
			err = fmt.Errorf("go does not understand %s: %w", filepath.Base(name), err)
		}
		return f, err
	}
	inside := func(from, folder string) (string, error) {
		full := filepath.Join(filepath.Dir(from), folder)
		if real, err := filepath.EvalSymlinks(full); err == nil {
			full = real
		}
		if filepath.IsAbs(folder) || leadsOut(top, full) {
			return "", fmt.Errorf("%s takes code from %s, which is outside of this repository and so not in the commit.\nMove it into the repository, or use a published version", filepath.Base(from), remote.Printable(folder))
		}
		return full, nil
	}

	workspace, modules := "off", []string{filepath.Join(root, "go.mod")}
	for dir := root; ; dir = filepath.Dir(dir) {
		if name := filepath.Join(dir, "go.work"); isFile(name) {
			workspace = name
			break
		}
		if dir == top || dir == filepath.Dir(dir) {
			break
		}
	}
	var files []string
	if workspace != "off" {
		f, err := read("work", workspace)
		if err != nil {
			return "", err
		}
		files = append(files, workspace)
		for _, use := range f.Use {
			folder, err := inside(workspace, use.DiskPath)
			if err != nil {
				return "", err
			}
			modules = append(modules, filepath.Join(folder, "go.mod"))
		}
	}
	for _, name := range append(files, modules...) {
		kind := "mod"
		if name == workspace {
			kind = "work"
		}
		f, err := read(kind, name)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			return "", err
		}
		for _, r := range f.Replace {
			if r.New.Version == "" { // a folder
				if _, err := inside(name, r.New.Path); err != nil {
					return "", err
				}
			}
		}
	}
	return workspace, nil
}

func isFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// buildWeb builds the web app, which the binary then has in it. The packages are those of
// the person, since installing them again takes long and needs the network.
func (r Repo) buildWeb(ctx context.Context, root, top string) error {
	if _, err := os.Stat(filepath.Join(root, "web", "package.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	packages := filepath.Join(r.Root, "web", "node_modules")
	if err := samePackages(filepath.Join(root, "web", "package-lock.json"), filepath.Join(packages, ".package-lock.json")); err != nil {
		return err
	}
	if err := r.ownPackages(ctx, filepath.Join(root, "web"), top); err != nil {
		return err
	}
	if err := os.Symlink(packages, filepath.Join(root, "web", "node_modules")); err != nil {
		return err
	}
	return run(ctx, root, nil, "npm", "run", "build", "--prefix", "web")
}

// ownPackages refuses packages that are links to a folder outside of the repository, as npm
// makes them for "file:../../lib" and with npm link. Those inside, such as of a workspace,
// are in the commit.
func (r Repo) ownPackages(ctx context.Context, web, top string) error {
	refuse := func(name string) error {
		return fmt.Errorf("the package %s of the web app is a link to a folder outside of this repository, which is not in the commit.\nMove it into the repository, or use a published version", remote.Printable(name))
	}
	var lock struct {
		Packages map[string]struct {
			Resolved string
			Link     bool
		}
	}
	content, err := os.ReadFile(filepath.Join(web, "package-lock.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(content, &lock); err != nil {
		return fmt.Errorf("web/package-lock.json: %w", err)
	}
	here, err := r.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	if here, err = filepath.EvalSymlinks(strings.TrimSuffix(here, "\n")); err != nil {
		return err
	}
	for name, p := range lock.Packages {
		if p.Link && (filepath.IsAbs(p.Resolved) || leadsOut(top, filepath.Join(web, p.Resolved))) {
			return refuse(name)
		}
		installed := filepath.Join(r.Root, "web", name)
		if info, err := os.Lstat(installed); name != "" && err == nil && info.Mode()&fs.ModeSymlink != 0 && leadsOut(here, installed) {
			return refuse(name)
		}
	}
	return nil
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
