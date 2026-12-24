package project

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFindFromSubfolder(t *testing.T) {
	root := newProject(t)
	sub := filepath.Join(root, "web", "src")
	write(t, root, "web/src/App.tsx")
	write(t, root, "web/go.mod") // not a project by itself
	for _, dir := range []string{root, sub} {
		if got, err := Find(dir); err != nil || got != root {
			t.Errorf("Find(%s) = %q, %v; want %q", dir, got, err, root)
		}
	}
}

func TestFindOutside(t *testing.T) {
	for _, files := range [][]string{nil, {"go.mod"}, {"cmd/dev/main.go"}, {"go.mod", "cmd/dev/main.go/x"}} {
		dir := t.TempDir()
		for _, name := range files {
			write(t, dir, name)
		}
		if got, err := Find(dir); !errors.Is(err, ErrOutside) {
			t.Errorf("Find with %v = %q, %v; want ErrOutside", files, got, err)
		}
	}
}

func TestFindThroughALinkIntoAProject(t *testing.T) {
	root := newProject(t)
	write(t, root, "web/src/App.tsx")
	link := filepath.Join(t.TempDir(), "shortcut")
	if err := os.Symlink(filepath.Join(root, "web", "src"), link); err != nil {
		t.Fatal(err)
	}
	if got, err := Find(link); err != nil || got != root {
		t.Errorf("Find = %q, %v; want %q", got, err, root)
	}
}

func TestFindBelowALinkThatLeadsOutOfTheProject(t *testing.T) {
	root := newProject(t)
	link := filepath.Join(root, "data")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if got, err := Find(link); err != nil || got != root {
		t.Errorf("Find = %q, %v; want %q", got, err, root)
	}
}

// newProject returns the real path of a new project's folder.
func newProject(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir()) // macOS keeps these behind a link
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "go.mod")
	write(t, root, "cmd/dev/main.go")
	return root
}

func write(t *testing.T, root, name string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
