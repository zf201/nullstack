package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
	"slices"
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
	// Run does the check in place of Cmd. Its error is part of the output.
	Run func(ctx context.Context, w io.Writer) error
}

// warning is an error that does not fail a step, but is shown.
type warning string

func (w warning) Error() string { return string(w) }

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

// RunSteps runs the steps, several at a time, and returns how many failed. It
// writes one line for each step that passes. For the others it ends with the useful
// part of their output and the command that repairs them. Several often fail over
// the same lines of code, which are shown only once.
func RunSteps(ctx context.Context, w io.Writer, steps []Step) (failed int) {
	width := len("generated files") // the same for every call of check
	for _, s := range steps {
		width = max(width, len(s.Name))
	}
	var (
		mu       sync.Mutex // for w and what follows
		details  = make([]string, len(steps))
		places   = make([][]string, len(steps))
		started  = make([]time.Time, len(steps)) // zero unless it runs
		wg       sync.WaitGroup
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
		capacity <- struct{}{}
		wg.Go(func() {
			defer func() { <-capacity }()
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
				details[i], places[i] = s.explain(w, out, err), s.placesIn(out+"\n"+err.Error())
				failed++
			}
			if ctx.Err() == nil {
				fmt.Fprintf(w, "%s %-*s %s%s\n", result.on(w), width, s.Name, took, note)
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return failed
	}
	var shown, same []string
	for i, detail := range details {
		isNew := func(place string) bool {
			return !slices.ContainsFunc(shown, func(s string) bool { return s == place || strings.HasPrefix(s, place+":") })
		}
		if len(places[i]) > 0 && !slices.ContainsFunc(places[i], isNew) {
			same = append(same, steps[i].Name)
			continue
		}
		shown = append(shown, places[i]...)
		io.WriteString(w, detail)
	}
	if len(same) > 0 {
		fmt.Fprintf(w, "\n%s\n", wrap("also failed, but only where the code above is wrong: "+strings.Join(same, ", "), room(w, 0)))
	}
	return failed
}

var (
	codePlace  = regexp.MustCompile(`([\w@./-]+\.\w+)[:(](\d+)[:,]`)
	codeFile   = regexp.MustCompile(`^[\w@./-]+\.\w+$`)
	testFailed = regexp.MustCompile(`(?m)^\s*--- FAIL`)
)

// placesIn lists the lines of code that an output names, and the files that ESLint
// has as headings. A failed test is about more than a line, so it has none.
func (s Step) placesIn(output string) (places []string) {
	if testFailed.MatchString(output) {
		return nil
	}
	root, _ := os.Getwd()
	output = terminalCodes.ReplaceAllString(strings.ReplaceAll(output, root+"/", ""), "")
	for _, line := range withoutForeignFrames(strings.Split(output, "\n")) {
		if strings.Contains(line, ": : # ") {
			continue // golangci-lint names the first file of a package that does not compile
		}
		line = strings.ReplaceAll(line, s.Dir+"/src/", "src/")
		if codeFile.MatchString(line) {
			places = append(places, line)
		}
		for _, m := range codePlace.FindAllStringSubmatch(line, -1) {
			places = append(places, strings.TrimPrefix(m[1], "./")+":"+m[2])
		}
	}
	return places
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
