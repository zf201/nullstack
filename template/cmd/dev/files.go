package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// writeFile replaces the content of a file, or makes the file. Nobody ever sees half
// of it, not even after a full disk: the content is in place at once or not at all.
func writeFile(path string, content []byte) error {
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target // or the link itself would be replaced
	}
	return writeNextTo(path, content, mode, os.Rename)
}

// createFile is writeFile for a file that must not exist yet.
func createFile(path string, content []byte, mode fs.FileMode) error {
	return writeNextTo(path, content, mode, func(from, to string) error {
		return linkOrCreate(os.Link, from, to, content, mode) // unlike Rename, it replaces nothing
	})
}

// linkOrCreate writes the file itself on a disk that knows no links, such as exFAT.
func linkOrCreate(link func(from, to string) error, from, to string, content []byte, mode fs.FileMode) error {
	if err := link(from, to); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	file, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(to)
	}
	return err
}

// writeNextTo writes a temporary file in the same folder, and has place put it at path.
// Go, Vite and the migrations pass over its name.
func writeNextTo(path string, content []byte, mode fs.FileMode, place func(from, to string) error) (err error) {
	var made []string // folders, the innermost first
	for dir := filepath.Dir(path); !isThere(dir); dir = filepath.Dir(dir) {
		made = append(made, dir)
	}
	defer func() {
		if err != nil {
			for _, dir := range made {
				os.Remove(dir) // or it would look like something of the user's; fails if it is not empty
			}
		}
	}()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(content)
	if err := errors.Join(err, file.Chmod(mode), file.Close()); err != nil {
		return err
	}
	return place(file.Name(), path)
}

func isThere(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
