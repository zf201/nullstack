package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestFilesAreWrittenAtOnceOrNotAtAll(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "script")
	write(t, root, "script", "before")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("script", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("no")
	if err := writeNextTo(path, []byte("half"), 0o644, func(from, _ string) error {
		if content, _ := os.ReadFile(from); string(content) != "half" || read(t, root, "script") != "before" {
			t.Error("the file is not complete before it is put in its place")
		}
		return failure
	}); !errors.Is(err, failure) || read(t, root, "script") != "before" {
		t.Errorf("error = %v, content = %q; want the old one", err, read(t, root, "script"))
	}
	if err := writeFile(filepath.Join(root, "link"), []byte("after")); err != nil || read(t, root, "script") != "after" {
		t.Errorf("through a link: %v, %q; want after", err, read(t, root, "script"))
	}
	if err := createFile(path, []byte("other"), 0o644); !errors.Is(err, fs.ErrExist) || read(t, root, "script") != "after" {
		t.Errorf("error = %v, want that it is there", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, %v; want the one it had", info.Mode(), err)
	}
	if err := createFile(filepath.Join(root, "new", "secret"), []byte("x"), 0o600); err != nil {
		t.Error(err)
	}
	if info, err := os.Stat(filepath.Join(root, "new", "secret")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode of a new file = %v, %v; want 0600", info.Mode(), err)
	}
	if err := writeNextTo(filepath.Join(root, "a", "b", "file"), nil, 0o644, func(string, string) error { return failure }); !errors.Is(err, failure) || isThere(filepath.Join(root, "a")) {
		t.Errorf("error = %v; want no empty folders after it", err)
	}
	noLinks := func(string, string) error { return errors.ErrUnsupported }
	for _, want := range []error{nil, fs.ErrExist} {
		if err := linkOrCreate(noLinks, "", filepath.Join(root, "copy"), []byte("all"), 0o600); !errors.Is(err, want) || read(t, root, "copy") != "all" {
			t.Errorf("without links: error = %v, want %v", err, want)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(root, ".*")); len(left) > 0 {
		t.Errorf("left behind: %q", left)
	}
}
