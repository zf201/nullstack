package main

import (
	"maps"
	"os"
	"path"
	"time"
)

// version tells whether a file was changed.
type version struct {
	modified time.Time
	size     int64
}

// files are those the API is built from.
type files map[string]version

// scan lists the files below root. One that disappears meanwhile is left out.
func scan(root string) files {
	found := files{}
	_ = walkProject(root, func(name string, entry os.DirEntry) error {
		switch path.Ext(name) {
		case ".go", ".sql", ".mod":
			if info, err := entry.Info(); err == nil {
				found[name] = version{info.ModTime(), info.Size()}
			}
		}
		return nil
	})
	return found
}

func (f files) same(other files) bool { return maps.Equal(f, other) }
