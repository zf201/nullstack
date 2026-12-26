package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// ErrNoTerminal says that nobody can be asked. An agent or a script gets it.
var ErrNoTerminal = errors.New("a person has to do this in a terminal")

// Terminal asks the person at the terminal. It is /dev/tty and never the input of null: so
// nothing that was piped in, and no flag, can answer.
type Terminal struct {
	file *os.File
	read *lineReader
}

// lineReader reads in the background, because a read of a terminal cannot be stopped.
type lineReader struct {
	want  chan struct{}
	lines chan line
}

type line struct {
	text string
	err  error
}

// OpenTerminal returns ErrNoTerminal if there is none.
func OpenTerminal() (*Terminal, error) {
	file, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, ErrNoTerminal
	}
	t := &Terminal{file: file, read: &lineReader{make(chan struct{}), make(chan line, 1)}}
	go t.read.run(file)
	return t, nil
}

func (r *lineReader) run(from io.Reader) {
	// One byte at a time: what comes after the line may be for ssh or ssh-keygen.
	for range r.want {
		var text []byte
		b := make([]byte, 1)
		for {
			n, err := from.Read(b)
			if n == 1 && b[0] != '\n' {
				text = append(text, b[0])
				continue
			}
			if n == 1 {
				err = nil
			} else if err == nil {
				continue
			}
			r.lines <- line{strings.TrimSuffix(string(text), "\r"), err}
			break
		}
	}
}

// File is for output that the person must see.
func (t *Terminal) File() *os.File { return t.file }

// Close ends asking.
func (t *Terminal) Close() {
	close(t.read.want)
	t.file.Close()
}

// maxLine is what the terminals of all systems pass on. Of a longer line some drop the end
// without a word.
const maxLine = 1000

func (t *Terminal) line(ctx context.Context, prompt string) (string, error) {
	fmt.Fprint(t.file, prompt)
	t.read.want <- struct{}{}
	select {
	case <-ctx.Done():
		fmt.Fprintln(t.file)
		return "", ctx.Err()
	case got := <-t.read.lines:
		switch {
		case errors.Is(got.err, io.EOF):
			fmt.Fprintln(t.file)
			return "", errors.New("the input ended")
		case got.err != nil:
			return "", got.err
		case len(got.text) >= maxLine:
			return "", fmt.Errorf("a terminal takes at most %d characters: send a longer value to null env set through a pipe", maxLine)
		}
		return got.text, nil
	}
}

// Ask asks for a line. preset is the answer if the person only presses Enter.
func (t *Terminal) Ask(ctx context.Context, question, preset string) (string, error) {
	if preset != "" {
		question += " [" + preset + "]"
	}
	text, err := t.line(ctx, "  "+question+": ")
	if text = strings.TrimSpace(text); text == "" {
		text = preset
	}
	return text, err
}

// Yes asks for a decision. What was typed before the question does not count, and only a
// typed "yes" agrees.
func (t *Terminal) Yes(ctx context.Context, question string) (bool, error) {
	if err := t.change(func(*syscall.Termios) {}); err != nil {
		return false, err
	}
	text, err := t.line(ctx, "  "+question+" Type yes: ")
	return err == nil && strings.EqualFold(strings.TrimSpace(text), "yes"), err
}

// Word asks the person to type a certain word, such as the name of the app, and reports
// whether they did. As with Yes, what was typed before the question does not count.
func (t *Terminal) Word(ctx context.Context, question, word string) (bool, error) {
	if err := t.change(func(*syscall.Termios) {}); err != nil {
		return false, err
	}
	text, err := t.line(ctx, "  "+question+": ")
	return err == nil && strings.TrimSpace(text) == word, err
}

// Hidden asks for a value that does not appear on the screen. The spaces around it stay.
func (t *Terminal) Hidden(ctx context.Context, question string) (string, error) {
	var before syscall.Termios
	if err := t.change(func(now *syscall.Termios) { before = *now; now.Lflag &^= syscall.ECHO }); err != nil {
		return "", err // rather not at all than visible
	}
	defer fmt.Fprintln(t.file)
	defer func() { _ = t.change(func(now *syscall.Termios) { *now = before }) }()
	return t.line(ctx, "  "+question+": ")
}

// change changes how the terminal works, and forgets what was typed but not read.
func (t *Terminal) change(edit func(*syscall.Termios)) error {
	var state syscall.Termios
	if err := t.ioctl(getState, &state); err != nil {
		return err
	}
	edit(&state)
	return t.ioctl(setState, &state)
}

func (t *Terminal) ioctl(what uintptr, state *syscall.Termios) error {
	for {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, t.file.Fd(), what, uintptr(unsafe.Pointer(state)))
		switch errno {
		case 0:
			return nil
		case syscall.EINTR:
		default:
			return fmt.Errorf("the terminal cannot be used: %w", errno)
		}
	}
}
