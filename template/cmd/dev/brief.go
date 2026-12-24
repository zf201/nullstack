package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	briefLines = 60  // of the output of one program that failed
	briefWidth = 400 // characters of one line
	// briefAround is how many lines after a place or a heading are shown, enough
	// for the code that Vitest prints there.
	briefAround = 6
)

var (
	terminalCodes = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// passedTests are the lines of go test about packages without a failure.
	passedTests = regexp.MustCompile(`^(ok  |\?   )\t`)
	// foreignFrame is a line of a JavaScript stack in code of others.
	foreignFrame = regexp.MustCompile(`^\s*(❯|at) .*(node_modules/|node:)`)
	// goFrame is the second line of a frame in a Go stack.
	goFrame = regexp.MustCompile(`^\t(/.+\.(go|s)):\d+`)
	// place is a file and a line in it, or a file as the heading of its findings.
	place = regexp.MustCompile(`[\w@./-]+\.(go|sql|mod|ya?ml|json|css|[cm]?[jt]sx?)(:\d+|\(\d+,\d+\)|$)`)
	// heading starts what a program says of one failure.
	heading = regexp.MustCompile(`^\s*(--- FAIL|FAIL|panic:|fatal error:|\w*Error:|# )`)
)

// brief shortens what a failed program said to what helps to repair it: the first
// failures, each with its place. If that leaves anything out, the last line names
// a file with all of it.
func brief(name, text string) string {
	if text == "" {
		return ""
	}
	all := strings.Split(strings.TrimRight(terminalCodes.ReplaceAllString(text, ""), "\n"), "\n")
	lines := withoutNoise(all)
	if len(lines) > briefLines {
		lines = aroundFailures(lines)
	}
	lines = lines[:min(len(lines), briefLines)]
	cut := len(lines) < len(all)
	for i, line := range lines {
		if r := []rune(line); len(r) > briefWidth {
			lines[i], cut = string(r[:briefWidth])+" …", true
		}
	}
	short := strings.Join(lines, "\n") + "\n"
	if root, err := os.Getwd(); err == nil {
		short = strings.ReplaceAll(short, root+"/", "")
	}
	if !cut {
		return short
	}
	file, err := os.CreateTemp("", "null-"+strings.ReplaceAll(name, " ", "-")+"-*.log")
	if err != nil {
		return text
	}
	defer file.Close()
	if _, err := file.WriteString(strings.Join(all, "\n") + "\n"); err != nil {
		return text
	}
	return short + fmt.Sprintf("shortened; all %d lines: %s\n", len(all), file.Name())
}

// withoutNoise leaves out what passed, and the code of others in stacks.
func withoutNoise(lines []string) (kept []string) {
	root, _ := os.Getwd()
	for i := 0; i < len(lines); i++ {
		if i+1 < len(lines) {
			frame := goFrame.FindStringSubmatch(lines[i+1])
			if frame != nil && !strings.HasPrefix(frame[1], root+string(filepath.Separator)) {
				i++
				continue
			}
		}
		if !passedTests.MatchString(lines[i]) && !foreignFrame.MatchString(lines[i]) {
			kept = append(kept, lines[i])
		}
	}
	return kept
}

// aroundFailures keeps places and headings with the lines after them, each only
// once: one mistake often fails many tests in the same place.
func aroundFailures(lines []string) (kept []string) {
	const mostHeadings = 5 // in a row, as Vitest lists tests that fail alike
	seen := map[string]bool{}
	left, headings := 0, 0
	for _, line := range lines {
		isHeading := heading.MatchString(line)
		headings++
		if !isHeading {
			headings = 0
		}
		if isHeading || place.MatchString(line) {
			if left = briefAround; seen[line] || headings > mostHeadings {
				left = 0
			}
			seen[line] = true
		}
		if left > 0 {
			kept = append(kept, line)
		} else if len(kept) > 0 && kept[len(kept)-1] != "…" {
			kept = append(kept, "…")
		}
		left--
	}
	if len(seen) == 0 {
		return lines
	}
	return kept
}
