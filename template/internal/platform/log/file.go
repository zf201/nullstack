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

// writeWait is how long the other process gets to finish a line it is writing.
const writeWait = time.Millisecond

// lockWait is how long a process waits for another one to finish rotating.
const lockWait = 100 * time.Millisecond

var (
	errNotRegular = errors.New("not a regular file")
	errLockHeld   = errors.New("held by another process")
)

// flock is a variable so that tests can act at the moment of locking.
var flock = syscall.Flock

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
// file over maxSize by a line. And a process that is paused between looking at
// the file and writing to it, while the other one rotates through all files, can
// lose that line with the oldest file.
//
// A line that cannot be written goes to standard error, and Write returns why.
// The next Write tries again.
func OpenFile(path string, maxSize int64, maxFiles int) (io.WriteCloser, error) {
	if maxSize < 1 || maxFiles < 1 {
		return nil, errors.New("a log file needs a size and a number of files above zero")
	}
	f := &file{path: path, maxSize: maxSize, maxFiles: maxFiles, lockWait: lockWait, sleep: time.Sleep, errOut: os.Stderr}
	// Taken now, so that a lock which cannot work shows at the start and not at
	// the first rotation. One that another process holds works: that process is
	// rotating, or hangs while it does, and must not keep this one from starting.
	lock, err := f.acquire()
	switch {
	case err == nil:
		defer lock.Close()
	case !errors.Is(err, errLockHeld):
		return nil, err
	}
	f.stuck = false // the first rotation is worth a wait again
	if err := f.open(); err != nil {
		return nil, err
	}
	return f, nil
}

// file is what OpenFile returns. Several processes may write to the same path, such as
// an old and a new app during a deploy, so it cannot trust that its open file is still
// the one there.
type file struct {
	path     string
	maxSize  int64
	maxFiles int
	lockWait time.Duration
	sleep    func(time.Duration) // a field so that tests can count the waits
	errOut   io.Writer

	mu      sync.Mutex
	log     *os.File    // nil when it has to be opened again
	opened  os.FileInfo // of log, to tell whether it is still the file at path
	stuck   bool        // the lock was not to be had, so do not wait for it again
	failing bool        // the failure has been explained
	closed  bool
	// unfinished is the size at which the file was seen to end with a part of a
	// line, or zero. A full disk can leave it so for many lines.
	unfinished int64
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
	// A full disk can take a part of a line, of this process or of the other one.
	// It is not cut off, because the other one may have written after it: the
	// next line starts on a new one instead. If both processes see the part at
	// once, both do so, and the file gets one empty line.
	if f.endsWithinLine(size) {
		p = append([]byte{'\n'}, p...)
	}
	_, err = f.log.Write(p)
	return err
}

// endsWithinLine reports whether the last line of the file, of the given size, is
// not ended. size is 0 for a new file.
//
// Linux can show the other process's write while it is half done. So a line
// counts as unfinished only if the file has not grown a moment later. Should
// that write take longer than that, the file gets an empty line.
func (f *file) endsWithinLine(size int64) bool {
	var last [1]byte
	for size > 0 && size != f.unfinished {
		if _, err := f.log.ReadAt(last[:], size-1); err != nil || last[0] == '\n' {
			return false
		}
		f.sleep(writeWait)
		info, err := f.log.Stat()
		if err != nil {
			return false
		}
		if info.Size() == size {
			f.unfinished = size
			return true
		}
		size = info.Size()
	}
	return size > 0 // seen before: no need to wait again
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
	log, err := os.OpenFile(f.path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	info, err := log.Stat()
	if err != nil {
		log.Close()
		return err
	}
	f.log, f.opened, f.unfinished = log, info, 0
	return nil
}

// rotate makes every file one number older, which drops the oldest, and opens a
// new one for p, whose size it returns. Another process may have done so
// meanwhile.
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
// it. It gives up after lockWait, with errLockHeld, because a process that hangs
// must not stop this one.
func (f *file) acquire() (*os.File, error) {
	name := f.path + ".lock"
	deadline := time.Now().Add(f.lockWait)
	for {
		lock, err := tryLock(name)
		if err == nil {
			f.stuck = false
			return lock, nil
		}
		if !errors.Is(err, errLockHeld) {
			return nil, err
		}
		if f.stuck || time.Now().After(deadline) {
			f.stuck = true
			return nil, err
		}
		time.Sleep(100 * time.Microsecond)
	}
}

// tryLock locks the file at path, which it opens each time: a lock on a file that
// was removed meanwhile would shut nobody out. It does not wait.
func tryLock(path string) (*os.File, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EINTR):
		err = errLockHeld
	case err == nil:
		var held, there os.FileInfo
		if held, err = lock.Stat(); err == nil {
			there, err = os.Stat(path)
		}
		if errors.Is(err, fs.ErrNotExist) || err == nil && !os.SameFile(held, there) {
			err = errLockHeld // removed meanwhile, so try again
		}
	}
	if err != nil {
		lock.Close()
		return nil, &fs.PathError{Op: "lock", Path: path, Err: err}
	}
	return lock, nil
}

func (f *file) closeLog() error {
	if f.log == nil {
		return nil
	}
	err := f.log.Close()
	f.log = nil
	return err
}
