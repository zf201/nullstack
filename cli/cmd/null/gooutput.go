package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// goOutput passes on what Go says while it builds. Of its downloads, one line for
// each, it only says how many there were.
type goOutput struct {
	w     *console
	begin time.Time

	mu        sync.Mutex
	partial   []byte // a line without its end
	toolchain string // the version of Go that was downloaded
	packages  int
	announced bool
}

var (
	goDownload = regexp.MustCompile(`^go: downloading (\S+) \S+\n$`)
	goItself   = regexp.MustCompile(`^go(\d[\w.]*)$`)
)

func (o *goOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.partial = append(o.partial, p...)
	end := bytes.LastIndexByte(o.partial, '\n') + 1
	for line := range bytes.Lines(o.partial[:end]) {
		if what := goDownload.FindSubmatch(line); what == nil {
			_, _ = o.w.Write(line)
			continue
		} else if v := goItself.FindSubmatch(what[1]); v != nil {
			o.toolchain = string(v[1])
		} else {
			o.packages++
		}
		if !o.announced && !o.w.person {
			o.announced = true
			fmt.Fprintln(o.w, "downloading what Go needs for this project, only this once")
		}
	}
	o.partial = bytes.Clone(o.partial[end:])
	return len(p), nil
}

// status is empty for a build that is over soon.
func (o *goOutput) status() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	took := time.Since(o.begin)
	text := "building the commands of this project"
	switch {
	case o.packages > 0:
		text = fmt.Sprintf("downloading Go packages, only this once: %d", o.packages)
	case o.toolchain != "":
		text = "downloading Go " + o.toolchain + ", only this once"
	case took < time.Second:
		return ""
	}
	return text + paint(o.w, faint, "  "+seconds(took))
}

// report sums up the downloads, once Go has ended.
func (o *goOutput) report() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.w.person && (o.packages > 0 || o.toolchain != "") {
		var got []string
		if o.toolchain != "" {
			got = append(got, o.toolchain)
		}
		if o.packages > 0 {
			got = append(got, fmt.Sprintf("%d packages", o.packages))
		}
		finished(o.w, "Go", strings.Join(got, " and ")+" downloaded, only this once", o.begin).write(o.w)
		fmt.Fprintln(o.w)
	}
	_, _ = o.w.Write(o.partial)
}
