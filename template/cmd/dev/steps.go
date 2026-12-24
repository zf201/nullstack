package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// Step is one check.
type Step struct {
	Name, Dir string
	Cmd       []string
	Fix       string // the command that repairs it, if there is one
	// Run does the check in place of Cmd. Its error is part of the output.
	Run func(ctx context.Context, w io.Writer) error
}

// warning is an error that does not fail a step, but is shown.
type warning string

func (w warning) Error() string { return string(w) }

const (
	// parallelSteps is low, because go test and Vitest use several cores themselves.
	parallelSteps = 3
	// slowAfter is when a command says that it still works.
	slowAfter = 20 * time.Second
)

// fixable is an error that knows which command repairs it.
type fixable struct {
	error
	fix string
}

// panicked is the error of a check that broke down itself.
type panicked struct {
	value any
	stack []byte
}

func (p panicked) Error() string { return fmt.Sprintf("panic: %v\n%s", p.value, p.stack) }

// recovered runs f and turns a panic into an error, so that the command still
// stops its other programs and removes its temporary files.
func recovered(f func() error) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = panicked{value, debug.Stack()}
		}
	}()
	return f()
}

// RunSteps runs the steps, several at a time, and returns how many failed. It
// writes one line for each step that passes. For the others it ends with the useful
// part of their output and the command that repairs them.
func RunSteps(ctx context.Context, w io.Writer, steps []Step) (failed int) {
	width := len("generated files") // the same for every call of check
	for _, s := range steps {
		width = max(width, len(s.Name))
	}
	var (
		mu       sync.Mutex // for w and details
		wg       sync.WaitGroup
		details  = make([]string, len(steps))
		capacity = make(chan struct{}, parallelSteps)
	)
	for i, s := range steps {
		capacity <- struct{}{}
		wg.Go(func() {
			defer func() { <-capacity }()
			slow := time.AfterFunc(slowAfter, func() {
				mu.Lock()
				defer mu.Unlock()
				fmt.Fprintln(w, paint(w, faint, "… "+s.Name+" is still running"))
			})
			start := time.Now()
			out, err := s.run(ctx)
			slow.Stop()
			took := fmt.Sprintf("%5.1f s", time.Since(start).Seconds())

			mu.Lock()
			defer mu.Unlock()
			mark, note := paint(w, green, "✓"), ""
			if warn, ok := errors.AsType[warning](err); ok {
				mark, note = paint(w, amber, "!"), "  "+warn.Error()
			} else if err != nil {
				mark = paint(w, red, "✗")
				details[i] = s.explain(w, out, err)
				failed++
			}
			if ctx.Err() == nil {
				fmt.Fprintf(w, "%s %-*s %s%s\n", mark, width, s.Name, took, note)
			}
		})
	}
	wg.Wait()
	if ctx.Err() == nil {
		io.WriteString(w, strings.Join(details, ""))
	}
	return failed
}

func (s Step) run(ctx context.Context) (out string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if s.Run != nil {
		err = recovered(func() error { return s.Run(ctx, &buf) })
	} else {
		cmd := newCommand(ctx, s.Dir, s.Cmd...)
		cmd.Stdout, cmd.Stderr = &buf, &buf
		err = runCommand(cmd)
	}
	return buf.String(), err
}

func (s Step) explain(w io.Writer, out string, err error) string {
	text := "\n" + paint(w, bold, s.Name) + "\n"
	if s.Run == nil {
		line := strings.Join(s.Cmd, " ")
		if s.Dir != "" {
			line = "cd " + s.Dir + " && " + line
		}
		text += paint(w, faint, "$ "+line) + "\n"
	}
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	text += brief(s.Name, out+err.Error())
	fix := s.Fix
	if own, ok := errors.AsType[fixable](err); ok {
		fix = own.fix
	}
	if fix != "" {
		text += paint(w, amber, "fix: "+fix) + "\n"
	}
	return text
}
