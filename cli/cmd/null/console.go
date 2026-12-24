// What commands look like. The command null and every project have this same file,
// because they cannot import each other: change both, a test compares them.

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

// Only the sixteen colours whose look the terminal chooses, so that they can be
// read on any background.
const (
	bold  = "\x1b[1m"
	red   = "\x1b[31m"
	green = "\x1b[32m"
	amber = "\x1b[33m"
	cyan  = "\x1b[36m" // what to type
	faint = "\x1b[2m"
	reset = "\x1b[0m"
)

// console is an output that several goroutines may use.
type console struct {
	w      io.Writer
	color  bool
	person bool   // somebody watches: there is a margin, and a line says what runs
	closed func() // called when nobody reads the output any more; may be nil

	mu     sync.Mutex
	open   bool // the last line has no end yet
	status string
}

// newConsole gives programs, logs and agents plain text. See https://no-color.org.
func newConsole(f *os.File, closed func()) *console {
	person := isTerminal(f) && os.Getenv("TERM") != "dumb" && !inCI()
	return &console{w: f, person: person, color: person && os.Getenv("NO_COLOR") == "", closed: closed}
}

// room is how many characters of a line are left after a margin, or 0 if the text
// must not be broken into lines.
func room(w io.Writer, margin int) int {
	c, ok := w.(*console)
	if !ok || !c.person {
		return 0
	}
	f, ok := c.w.(*os.File)
	if !ok {
		return 0
	}
	var size struct{ rows, columns, x, y uint16 }
	_, _, failed := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size))) //nolint:gosec // how the system tells the size
	if failed != 0 {
		return 0
	}
	return max(0, int(size.columns)-len("  ")-margin)
}

// wrap breaks lines between words, for what fits in length. A longer word stays.
func wrap(text string, length int) string {
	if length == 0 {
		return text
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		for utf8.RuneCountInString(line) > length {
			end := strings.LastIndexByte(string([]rune(line)[:length+1]), ' ')
			if end <= 0 {
				if end = strings.IndexByte(line, ' '); end <= 0 {
					break
				}
			}
			lines, line = append(lines, line[:end]), line[end+1:]
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull) // also a device
	return err != nil || !os.SameFile(info, null)
}

func inCI() bool {
	v := os.Getenv("CI")
	return v != "" && v != "false" && v != "0"
}

func (c *console) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.person {
		return len(p), c.send(p)
	}
	var out bytes.Buffer
	c.clear(&out)
	for line := range bytes.Lines(p) {
		if !c.open && len(bytes.TrimSpace(line)) > 0 {
			out.WriteString("  ")
		}
		out.Write(line)
		c.open = !bytes.HasSuffix(line, []byte("\n"))
	}
	c.draw(&out)
	return len(p), c.send(out.Bytes())
}

func (c *console) send(p []byte) error {
	_, err := c.w.Write(p)
	if err != nil && c.closed != nil {
		c.closed()
	}
	return err
}

func (c *console) clear(out *bytes.Buffer) {
	if c.status != "" && !c.open {
		out.WriteString("\r\x1b[K")
	}
}

// draw does not let the line wrap, because only one line is cleared.
func (c *console) draw(out *bytes.Buffer) {
	if c.status != "" && !c.open {
		out.WriteString("\x1b[?7l  " + c.status + "\x1b[?7h")
	}
}

func (c *console) setStatus(status string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out bytes.Buffer
	c.clear(&out)
	c.status = status
	c.draw(&out)
	_ = c.send(out.Bytes())
}

// watch shows below the output what runs, until done is called. It does nothing
// if nobody watches, or while what is empty.
func watch(w io.Writer, what func() string) (done func()) {
	c, ok := w.(*console)
	if !ok || !c.person {
		return func() {}
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		defer c.setStatus("")
		ticks := time.NewTicker(100 * time.Millisecond)
		defer ticks.Stop()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-ticks.C:
				if text := what(); text != "" {
					frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
					c.setStatus(paint(c, cyan, string(frames[i%len(frames)])) + " " + text)
				}
			}
		}
	}()
	return func() { close(stop); <-stopped }
}

// slowAfter is when a command says in a log that it still works.
const slowAfter = 20 * time.Second

// during is watch for one thing, such as "building the linter". Where nobody
// watches, it says so once if that takes long.
func during(w io.Writer, what string) (done func()) {
	start := time.Now()
	hide := watch(w, func() string { return what + paint(w, faint, "  "+seconds(time.Since(start))) })
	if c, ok := w.(*console); ok && c.person {
		return hide
	}
	slow := time.AfterFunc(slowAfter, func() { fmt.Fprintln(w, "… still "+what) })
	return func() { slow.Stop() }
}

func seconds(d time.Duration) string { return fmt.Sprintf("%.0f s", d.Seconds()) }

// paint colours text if w is a console that shows colours.
func paint(w io.Writer, style, text string) string {
	if c, ok := w.(*console); ok && c.color {
		return style + text + reset
	}
	return text
}

// mark says how serious a finding is.
type mark string

const (
	fine      mark = "✓"
	warn      mark = "!"
	problem   mark = "✗"
	unchecked mark = "–" // something else has to be repaired first
)

func (m mark) on(w io.Writer) string {
	return paint(w, map[mark]string{fine: green, warn: amber, problem: red, unchecked: faint}[m], string(m))
}

// finding is what a look at one thing led to, or one step of a command.
type finding struct {
	mark mark
	what string
	text string // may have several lines
	fix  string // a command, a link or what to do; may be empty
}

// finished is a step that took a while.
func finished(what, text string, since time.Time) finding {
	return finding{mark: fine, what: what, text: fmt.Sprintf("%-46s %5.1f s", text, time.Since(since).Seconds())}
}

// write is the only place that knows how findings look.
func (f finding) write(w io.Writer) {
	const width = len("generated files")
	next := "\n" + strings.Repeat(" ", width+4)
	text := strings.ReplaceAll(wrap(f.text, room(w, width+4)), "\n", next)
	if f.fix != "" {
		text += next + paint(w, amber, "fix: "+f.fix)
	}
	fmt.Fprintf(w, "%s %-*s  %s\n", f.mark.on(w), width, f.what, text)
}

// word starts a sentence, unlike a path or the name of a command.
var word = regexp.MustCompile(`^[a-z]+ `)

// complain says why a command failed. Logs get the message as it is.
func complain(w io.Writer, message string) {
	message = strings.TrimRight(message, "\n")
	if c, ok := w.(*console); ok && c.person {
		message = wrap(message, room(w, 2))
		first, rest, more := strings.Cut(message, "\n")
		if word.MatchString(first) && !strings.HasPrefix(first, "null ") {
			first = strings.ToUpper(first[:1]) + first[1:]
		}
		message = paint(w, red, string(problem)+" "+first)
		if more {
			message += "\n  " + strings.ReplaceAll(rest, "\n", "\n  ")
		}
	}
	fmt.Fprintln(w, message)
}

// entry is a command in a list of them.
type entry struct{ group, name, summary string }

func overview(w io.Writer, entries []entry) {
	group := ""
	for _, e := range entries {
		if e.group != group {
			if group != "" {
				fmt.Fprintln(w)
			}
			group = e.group
			fmt.Fprintln(w, paint(w, bold, group))
		}
		fmt.Fprintf(w, "  %s %s\n", paint(w, cyan, fmt.Sprintf("%-22s", e.name)), e.summary)
	}
}

// writeHelp is the help of one command.
func writeHelp(w io.Writer, name, summary, help string) {
	fmt.Fprintf(w, "%s   %s\n\n%s\n", paint(w, cyan, name), summary, strings.TrimSpace(help))
}

// suggestion names the command that was probably meant.
func suggestion(name string, names []string) string {
	distance := func(other string) int { return editDistance(name, other) }
	best := slices.MinFunc(names, func(a, b string) int { return distance(a) - distance(b) })
	if distance(best) > min(2, len(name)/2) {
		return "see: null help"
	}
	return "did you mean null " + best + "?"
}

// editDistance counts the letters to add, remove or replace to get from a to b.
func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			replace := diagonal
			if a[i] != b[j] {
				replace++
			}
			diagonal = row[j+1]
			row[j+1] = min(replace, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}
