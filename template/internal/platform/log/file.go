package log

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"
	"syscall"
	"time"
)

// lockWait is how long a process waits for another one to finish rotating.
const lockWait = 100 * time.Millisecond

var errNotRegular = errors.New("not a regular file")

// OpenFile returns a writer that appends to the file at path, which only the
// owner may read. Before the file would grow past maxSize bytes it becomes
// path.1, path.1 becomes path.2 and so on, to maxFiles files in all. The folder
// must exist: one that is made for a mistyped path would hide the log.
//
// Every Write must be one whole line, as slog's JSON handler does it with one
// Write for each entry: a file is only ever rotated between two writes. A line
// longer than maxSize gets a file of its own.
//
// Other processes may write to the same path through OpenFile, as during a
// deploy. Only one at a time rotates, holding a lock on path.lock. Writing takes
// no lock, so lines that two processes write in the same instant can leave a
// file over maxSize by a line.
//
// A line that cannot be written goes to standard error, and Write returns why.
// The next Write tries again.
func OpenFile(path string, maxSize int64, maxFiles int) (io.WriteCloser, error) {
	if maxSize < 1 || maxFiles < 1 {
		return nil, errors.New("a log file needs a size and a number of files above zero")
	}
	f := &file{path: path, maxSize: maxSize, maxFiles: maxFiles, errOut: os.Stderr}
	// Taken now, so that a lock which cannot work shows at the start and not at
	// the first rotation.
	lock, err := f.acquire()
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := f.open(); err != nil {
		return nil, err
	}
	return f, nil
}

type file struct {
	path     string
	maxSize  int64
	maxFiles int
	errOut   io.Writer

	mu      sync.Mutex
	log     *os.File    // nil when it has to be opened again
	opened  os.FileInfo // of log, to tell whether it is still the file at path
	stuck   bool        // the lock was not to be had, so do not wait for it again
	failing bool        // the failure has been explained
	closed  bool
}

func (f *file) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.append(p); err != nil {
		// There is nobody to tell if standard error fails too.
		if !f.failing {
			fmt.Fprintf(f.errOut, "cannot write the log file, so lines come here until it works again: %v\n", err)
			f.failing = true
		}
		_, _ = f.errOut.Write(p)
		return 0, err
	}
	f.failing = false
	return len(p), nil
}

func (f *file) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return f.closeLog()
}

func (f *file) append(p []byte) error {
	if f.closed {
		return fs.ErrClosed
	}
	size, err := f.current()
	if err != nil {
		return err
	}
	if f.full(size, p) {
		if size, err = f.rotate(p); err != nil {
			return err
		}
	}
	n, err := f.log.Write(p)
	if err != nil && n > 0 {
		f.takeBack(n)
	}
	return err
}

// current makes sure that the open file is the one at path, which another process
// may have rotated, and returns its size, which the other one adds to as well.
func (f *file) current() (int64, error) {
	info, err := os.Stat(f.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if err == nil && f.log != nil && os.SameFile(info, f.opened) {
		return info.Size(), nil
	}
	if err := f.open(); err != nil {
		return 0, err
	}
	return f.opened.Size(), nil
}

// full reports whether p has to go to a new file.
func (f *file) full(size int64, p []byte) bool {
	return size > 0 && size+int64(len(p)) > f.maxSize
}

// open opens the file at path, which may be a new one.
func (f *file) open() error {
	_ = f.closeLog() // of a file that is no longer written
	// Opening a pipe would wait for a reader, and rotating a device would move it.
	if info, err := os.Stat(f.path); err == nil && !info.Mode().IsRegular() {
		return &fs.PathError{Op: "open", Path: f.path, Err: errNotRegular}
	}
	log, err := os.OpenFile(f.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := log.Stat()
	if err != nil {
		log.Close()
		return err
	}
	f.log, f.opened = log, info
	return nil
}

// rotate makes every file one number older, which drops the oldest, and opens a
// new one, whose size it returns. Another process may have done so meanwhile.
func (f *file) rotate(p []byte) (int64, error) {
	lock, err := f.acquire()
	if err != nil {
		return 0, err
	}
	defer lock.Close() // which releases the lock
	size, err := f.current()
	if err != nil || !f.full(size, p) {
		return size, err
	}
	name := func(age int) string {
		if age == 0 {
			return f.path
		}
		return fmt.Sprintf("%s.%d", f.path, age)
	}
	if f.maxFiles == 1 {
		if err := os.Remove(f.path); err != nil {
			return 0, err
		}
	}
	for age := f.maxFiles - 1; age > 0; age-- {
		if err := os.Rename(name(age-1), name(age)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
	}
	return 0, f.open()
}

// acquire takes the lock under which path is rotated; closing the file releases
// it. It is opened each time, so that all processes lock the same file, even
// after it was removed. It gives up after lockWait, because a process that hangs
// must not stop this one.
func (f *file) acquire() (*os.File, error) {
	lock, err := os.OpenFile(f.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			f.stuck = false
			return lock, nil
		case !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR):
			err = &fs.PathError{Op: "lock", Path: lock.Name(), Err: err}
		case f.stuck || time.Now().After(deadline):
			f.stuck = true
			err = &fs.PathError{Op: "lock", Path: lock.Name(), Err: errors.New("held by another process")}
		default:
			time.Sleep(100 * time.Microsecond)
			continue
		}
		lock.Close()
		return nil, err
	}
}

// takeBack removes the last n bytes written, a part of a line that a full disk
// took and that would spoil the next one. It leaves them if another process has
// written since.
func (f *file) takeBack(n int) {
	end, err := f.log.Seek(0, io.SeekCurrent) // where the write of this process ended
	if info, statErr := f.log.Stat(); err == nil && statErr == nil && info.Size() == end {
		_ = f.log.Truncate(end - int64(n)) // the write has failed already
	}
}

func (f *file) closeLog() error {
	if f.log == nil {
		return nil
	}
	err := f.log.Close()
	f.log = nil
	return err
}
