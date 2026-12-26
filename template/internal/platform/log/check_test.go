package log

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckFile(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	write := func(name string, mode os.FileMode) string {
		if err := os.WriteFile(path(name), []byte("line\n"), mode); err != nil {
			t.Fatal(err)
		}
		return path(name)
	}
	for name, c := range map[string]struct {
		path string
		good bool
	}{
		"a new file":        {path("new.log"), true},
		"one that is there": {write("app.log", 0o600), true},
		"no such folder":    {path("missing/app.log"), false},
		"a folder":          {dir, false},
		"below a file":      {path("app.log/x.log"), false},
	} {
		if err := CheckFile(c.path); (err == nil) != c.good {
			t.Errorf("%s: %v, want it to be good: %t", name, err, c.good)
		}
	}
	if os.Getuid() != 0 { // who may write everywhere
		if err := CheckFile(write("read-only.log", 0o400)); err == nil {
			t.Error("a file that cannot be written is good")
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(path("app.log")); string(content) != "line\n" || len(entries) > 2 {
		t.Errorf("it changed something: %q, %v", content, entries)
	}
}
