// Package project finds the nullstack project that a folder belongs to.
package project

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrOutside says that a folder belongs to no project.
var ErrOutside = errors.New("not inside a nullstack project")

// Find returns the nearest folder, from dir upwards, that holds a project: one
// with its own commands, which cmd/dev holds. Symbolic links in dir are followed
// first; only if that leads to no project is dir taken as it is written.
func Find(dir string) (root string, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		if root, ok := above(real); ok {
			return root, nil
		}
	}
	if root, ok := above(dir); ok {
		return root, nil
	}
	return "", ErrOutside
}

func above(dir string) (root string, ok bool) {
	for ; ; dir = filepath.Dir(dir) {
		if isFile(filepath.Join(dir, "go.mod")) && isFile(filepath.Join(dir, "cmd", "dev", "main.go")) {
			return dir, true
		}
		if dir == filepath.Dir(dir) {
			return "", false
		}
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
