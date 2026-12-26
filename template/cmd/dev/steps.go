package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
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
	Slow      string // why it can take long, which is said if it does
	// NeedsBuild leaves it out if the step goBuild before it fails, because it
	// would only repeat that.
	NeedsBuild bool
	// Run does the check in place of Cmd. Its error is part of the output.
	Run func(ctx context.Context, w io.Writer) error
}

// warning is an error that does not fail a step, but is shown.
type warning string

func (w warning) Error() string { return string(w) }

// goBuild is the step that those with NeedsBuild wait for.
const goBuild = "go build"

// parallelSteps is low, because go test and Vitest use several cores themselves.
const parallelSteps = 3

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

// RunSteps runs the steps, several at a time, and returns how many failed and how
// many could not run. It writes one line for each step. For those that failed it
// ends with the useful part of their output and the command that repairs them.
func RunSteps(ctx context.Context, w io.Writer, steps []Step) (failed, skipped int) {
	width := len("generated files") // the same for every call of check
	for _, s := range steps {
		width = max(width, len(s.Name))
	}
	var (
		mu       sync.Mutex // for w and what follows
		details  = make([]string, len(steps))
		started  = make([]time.Time, len(steps)) // zero unless it runs
		wg       sync.WaitGroup
		build    sync.WaitGroup
		broken   bool // the build
		capacity = make(chan struct{}, parallelSteps)
	)
	defer watch(w, func() string {
		mu.Lock()
		defer mu.Unlock()
		var running []string
		for i, s := range steps {
			if took := time.Since(started[i]); !started[i].IsZero() {
				running = append(running, s.Name)
				if took > 10*time.Second {
					running[len(running)-1] += paint(w, faint, " "+seconds(took))
				}
				if s.Slow != "" && took > 5*time.Second {
					running[len(running)-1] += paint(w, faint, ", "+s.Slow)
				}
			}
		}
		return strings.Join(running, "  ")
	})()
	for i, s := range steps {
		if s.NeedsBuild {
			build.Wait()
			if broken {
				mu.Lock()
				if ctx.Err() == nil {
					fmt.Fprintf(w, "%s %-*s   needs a build\n", unchecked.on(w), width, s.Name)
				}
				skipped++
				mu.Unlock()
				continue
			}
		}
		capacity <- struct{}{}
		if s.Name == goBuild {
			build.Add(1)
		}
		wg.Go(func() {
			defer func() { <-capacity }()
			if s.Name == goBuild {
				defer build.Done()
			}
			slow := time.AfterFunc(slowAfter, func() {
				mu.Lock()
				defer mu.Unlock()
				if c, ok := w.(*console); ok && c.person {
					return // who sees it all the time
				}
				line := "… " + s.Name + " is still running"
				if s.Slow != "" {
					line += ", " + s.Slow
				}
				fmt.Fprintln(w, line)
			})
			start := time.Now()
			mu.Lock()
			started[i] = start
			mu.Unlock()
			out, err := s.run(ctx)
			slow.Stop()
			took := fmt.Sprintf("%5.1f s", time.Since(start).Seconds())

			mu.Lock()
			defer mu.Unlock()
			started[i] = time.Time{}
			result, note := fine, ""
			if unsure, ok := errors.AsType[warning](err); ok {
				result, note = warn, "  "+unsure.Error()
			} else if err != nil {
				result = problem
				details[i] = s.explain(w, out, err)
				if s.Name == goBuild {
					broken = true
				}
				failed++
			}
			if ctx.Err() == nil {
				fmt.Fprintf(w, "%s %-*s %s%s\n", result.on(w), width, s.Name, took, note)
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return failed, skipped
	}
	for _, detail := range details {
		io.WriteString(w, detail)
	}
	return failed, skipped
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

// explain is what people read of a step that failed: the command, so that they can run
// it alone, what helps of its output, and the fix.
func (s Step) explain(w io.Writer, out string, err error) string {
	text := "\n" + paint(w, bold+red, s.Name) + "\n"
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
	if _, ended := errors.AsType[*exec.ExitError](err); !ended || s.Run != nil || out == "" {
		out += err.Error()
	}
	text += brief(s.Name, out)
	fix := s.Fix
	if own, ok := errors.AsType[fixable](err); ok {
		fix = own.fix
	}
	if fix != "" {
		text += paint(w, amber, "fix: "+fix) + "\n"
	}
	return text
}
