package main

import (
	"fmt"
	"io"
	"strings"
)

// mark says how serious a finding is.
type mark string

const (
	fine      mark = "✓"
	warn      mark = "!"
	problem   mark = "✗"
	unchecked mark = "-" // something else has to be repaired first
)

// finding is what a look at one thing led to.
type finding struct {
	mark mark
	what string
	text string // may have several lines
	fix  string // a command, a link or what to do; may be empty
}

// write is the only place that knows how findings look.
func (f finding) write(w io.Writer) {
	const width = len("generated files")
	next := "\n" + strings.Repeat(" ", width+4)
	text := strings.ReplaceAll(f.text, "\n", next)
	if f.fix != "" {
		text += next + "fix: " + f.fix
	}
	fmt.Fprintf(w, "%s %-*s  %s\n", f.mark, width, f.what, text)
}

// count says "1 problem" or "2 problems".
func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// some lists the first names only, if there are many.
func some(names []string) string {
	const most = 3
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	return strings.Join(names, ", ")
}
