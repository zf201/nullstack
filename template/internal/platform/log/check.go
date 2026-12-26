package log

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// CheckFile says why OpenFile would fail for path, as far as that shows without making or
// changing a file.
func CheckFile(path string) error {
	const writeAndSearch = 0x2 | 0x1 // W_OK and X_OK, to make the lock and the next file
	folder := filepath.Dir(path)
	if err := syscall.Access(folder, writeAndSearch); err != nil {
		return &fs.PathError{Op: "access", Path: folder, Err: err}
	}
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		return nil
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return &fs.PathError{Op: "open", Path: path, Err: errNotRegular}
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return file.Close()
}
