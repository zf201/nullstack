package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A check that fails can print thousands of lines. A person scrolls past the cause, and
// an agent has to read them all, so this file finds the lines that help.

const (
	briefLines  = 60  // of the output of one program that failed
	briefEnd    = 10  // of them for its last lines, where many programs say why
	briefBefore = 3   // before a heading, where a cause may stand
	briefWidth  = 400 // characters of one line
)

var (
	terminalCodes = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// passedPackage is what go test says of a package without a failure.
	passedPackage = regexp.MustCompile(`^(ok  |\?   )\t`)
	// foreignFrame is a line of a JavaScript stack in code of others.
	foreignFrame = regexp.MustCompile(`^\s*(❯|at) .*(node_modules/|node:)`)
	// goFrame is the second line of a frame in a Go stack.
	goFrame = regexp.MustCompile(`^(?:\t|      )(/.+\.(go|s)):\d+`)
	// place is a file and a line in it, or a file as the heading of its findings.
	place = regexp.MustCompile(`[\w@./-]+\.(go|sql|mod|ya?ml|json|css|[cm]?[jt]sx?)(:\d+|\(\d+,\d+\)|$)`)
	// failedTest is one of a list: Vitest names all tests that fail alike first.
	failedTest = regexp.MustCompile(`^\s*(--- )?FAIL`)
	// heading starts what a program says of one failure. A log in JSON is none.
	heading = regexp.MustCompile(`^\s*((--- )?FAIL|panic:|WARNING:|Caused by:|# |\w*Error\b)|^(?i)(\s*(npm )?(error|fatal)\b|[^"{]*\berror: )`)
)

// brief shortens what a failed program said to what helps to repair it: the first
// failures, each with its place, and the end. If that leaves anything out, the
// last line names a file with all of it.
func brief(name, text string) string {
	if text == "" {
		return ""
	}
	all := strings.Split(strings.TrimRight(terminalCodes.ReplaceAllString(text, ""), "\n"), "\n")
	failed := slices.DeleteFunc(slices.Clone(all), passedPackage.MatchString)
	lines := withoutForeignFrames(failed)
	cut := len(lines) < len(failed)
	if len(lines) > briefLines {
		lines, cut = usefulLines(lines), true
	}
	for i, line := range lines {
		if r := []rune(line); len(r) > briefWidth {
			lines[i], cut = string(r[:briefWidth])+" …", true
		}
	}
	root, _ := os.Getwd()
	short := strings.ReplaceAll(strings.Join(lines, "\n")+"\n", root+"/", "")
	if !cut {
		return short
	}
	file, err := keepOutput(root, name, strings.Join(all, "\n")+"\n")
	if err != nil {
		return text
	}
	return short + fmt.Sprintf("shortened; all %d lines: %s\n", len(all), file)
}

// keepOutput saves the output in place of the last one of the same step. Others
// may write to the folder too, so it never writes to a file that is there.
func keepOutput(root, name, text string) (path string, err error) {
	file, err := os.CreateTemp("", "null-")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name()) // unless it was renamed
	_, err = file.WriteString(text)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(root))
	path = filepath.Join(os.TempDir(), fmt.Sprintf("null-%s-%x-%s.log", filepath.Base(root), sum[:4], strings.ReplaceAll(name, " ", "-")))
	return path, os.Rename(file.Name(), path)
}

// withoutForeignFrames leaves out the parts of a stack in code of others. The mistake is
// hardly ever there.
func withoutForeignFrames(lines []string) (kept []string) {
	root, _ := os.Getwd()
	for i := 0; i < len(lines); i++ {
		if i+1 < len(lines) {
			frame := goFrame.FindStringSubmatch(lines[i+1])
			if frame != nil && !strings.HasPrefix(frame[1], root+"/") {
				i++
				continue
			}
		}
		if !foreignFrame.MatchString(lines[i]) {
			kept = append(kept, lines[i])
		}
	}
	return kept
}

// usefulLines keeps the end, and the headings and places with what follows them.
// Each counts once: one mistake often fails many tests in the same place.
func usefulLines(lines []string) (useful []string) {
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })
	kept := make([]bool, len(lines)+2) // from 1, so that each line has neighbours
	free := briefLines
	keep := func(i int) {
		if i < 0 || i >= len(lines) || free <= 0 || kept[i+1] {
			return
		}
		kept[i+1] = true
		free--
		switch before, after := kept[i], kept[i+2]; {
		case !before && !after:
			free-- // for the mark of the gap
		case before && after:
			free++
		}
	}

	var starts []int
	seen := map[string]bool{}
	for i, line := range lines {
		listed := failedTest.MatchString(line) && i+1 < len(lines) && failedTest.MatchString(lines[i+1])
		first := place.MatchString(line) && (i == 0 || !place.MatchString(lines[i-1])) // the others follow it
		if !heading.MatchString(line) && !first || listed {
			continue
		}
		// Many failures start with the same words, and differ until their place.
		end := i
		for end < len(lines)-1 && !place.MatchString(lines[end]) && !heading.MatchString(lines[end+1]) {
			end++
		}
		if failure := strings.Join(lines[i:end+1], "\n"); !seen[failure] {
			seen[failure] = true
			starts = append(starts, i)
		}
	}
	for i := range lines[max(0, len(lines)-briefEnd):] {
		keep(len(lines) - 1 - i)
	}
	// First a little of each failure, then more while lines are free.
	for _, more := range []int{14, 24, briefLines} {
		for _, start := range append(starts, 0) {
			if more == 14 && heading.MatchString(lines[start]) {
				for i := start - briefBefore; i < start; i++ {
					keep(i)
				}
			}
			keep(start)
			for i := start + 1; i <= start+more && i < len(lines) && !heading.MatchString(lines[i]); i++ {
				keep(i)
			}
		}
	}

	for i, line := range lines {
		if kept[i+1] {
			useful = append(useful, line)
		} else if i == 0 || kept[i] {
			useful = append(useful, "…")
		}
	}
	return useful
}
