package docs

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// onGitHub finds the links to files of this repository that are written as
// complete addresses.
var onGitHub = regexp.MustCompile(`^https://(?:raw\.githubusercontent\.com/zf201/nullstack/main|github\.com/zf201/nullstack/(?:blob|tree)/main)/([^#]+)(#.*)?$`)

// checkLinks says what is wrong with the links in a file. Those that lead into
// the repository must exist, headings included. The others are only checked for
// their form: a test must not depend on other sites.
func checkLinks(root, file string) (problems []string) {
	content, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return []string{err.Error()}
	}
	for _, l := range links(string(content)) {
		if problem := checkLink(root, file, l.target); problem != "" {
			problems = append(problems, fmt.Sprintf("%s:%d: %s: %s", file, l.line, l.target, problem))
		}
	}
	return problems
}

func checkLink(root, file, target string) (problem string) {
	u, err := url.Parse(target)
	if err != nil || target == "" || strings.ContainsAny(target, " <>") {
		return "is not an address"
	}
	to := path.Join(path.Dir(file), u.Path)
	switch m := onGitHub.FindStringSubmatch(target); {
	case m != nil:
		to = path.Clean(m[1])
	case u.Scheme != "":
		if u.Scheme != "https" || !strings.Contains(u.Host, ".") {
			return "is not a complete https address"
		}
		return ""
	case u.Host != "" || strings.HasPrefix(u.Path, "/"):
		return "must be relative to the file, or a complete address"
	case u.Path == "":
		to = file
	// null new copies the template without the rest of the repository.
	case strings.HasPrefix(file, "template/") && !strings.HasPrefix(to, "template/"):
		return "leaves the template, so it leads nowhere in a new project"
	}
	if to == ".." || strings.HasPrefix(to, "../") {
		return "leaves the repository"
	}
	if !exists(root, to) {
		return "does not exist"
	}
	if u.Fragment == "" {
		return ""
	}
	if path.Ext(to) != ".md" {
		return "has a heading, but is not a Markdown file"
	}
	content, err := os.ReadFile(filepath.Join(root, to))
	if err != nil {
		return err.Error()
	}
	if known := anchors(string(content)); !slices.Contains(known, u.Fragment) {
		return "has no such heading, only #" + strings.Join(known, " #")
	}
	return ""
}

// exists compares every part of the path by letter case too, which macOS does
// not, but GitHub does.
func exists(root, file string) bool {
	dir := root
	for part := range strings.SplitSeq(file, "/") {
		entries, err := os.ReadDir(dir)
		if err != nil || !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == part }) {
			return file == "."
		}
		dir = filepath.Join(dir, part)
	}
	return true
}

type link struct {
	line   int
	target string
}

var (
	codeSpan = regexp.MustCompile("(`+)[^`]+(`+)")
	linkForm = regexp.MustCompile(`\]\(\s*<?([^)\s>]*)>?[^)]*\)` + // [text](target "title")
		`|^\s{0,3}\[[^\]]+\]:\s*<?([^\s>]+)>?` + // [name]: target
		`|\b(?:href|src|srcset)="([^"]*)"`)
)

// links returns the targets in a Markdown text, without what is in code.
func links(text string) (all []link) {
	for i, line := range prose(text) {
		for _, m := range linkForm.FindAllStringSubmatch(codeSpan.ReplaceAllString(line, "code"), -1) {
			all = append(all, link{i + 1, m[1] + m[2] + m[3]})
		}
	}
	return all
}

// prose returns the lines of a Markdown text. Those of code blocks are empty.
func prose(text string) []string {
	lines, fence := strings.Split(text, "\n"), ""
	for i, line := range lines {
		start := strings.TrimLeft(line, " ")
		marks := start[:len(start)-len(strings.TrimLeft(start, "`~"))]
		switch {
		case fence == "" && len(marks) >= 3:
			fence = marks
		case fence == "":
			continue
		case strings.HasPrefix(marks, fence) && strings.TrimSpace(start) == marks:
			fence = ""
		}
		lines[i] = ""
	}
	return lines
}

var (
	heading  = regexp.MustCompile(`^ {0,3}#{1,6}\s+(.*?)(?:\s+#+)?\s*$`)
	linkText = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
)

// anchors returns the names that GitHub gives to the headings of a Markdown text:
// in lower case, without punctuation, with "-" for spaces, and numbered when they
// repeat. It knows the headings that start with #, which are the ones in use here.
func anchors(text string) (all []string) {
	for _, line := range prose(text) {
		m := heading.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := strings.Map(func(r rune) rune {
			switch {
			case r == ' ':
				return '-'
			case r == '-' || r == '_' || unicode.In(r, unicode.L, unicode.M, unicode.N):
				return unicode.ToLower(r)
			}
			return -1
		}, linkText.ReplaceAllString(m[1], "$1"))
		unique := name
		for n := 1; slices.Contains(all, unique); n++ {
			unique = fmt.Sprintf("%s-%d", name, n)
		}
		all = append(all, unique)
	}
	return all
}

func TestAnchors(t *testing.T) {
	text := strings.Join([]string{
		"# Getting started", "## `null db reset`", "## What's in it, and why?", "## API & types", "## API & types",
		"## See [the *docs*](x.md) ##", "```sh", "# not a heading", "```", "## `LOG_FILE`", "## Ključ 2.0", "#no heading",
	}, "\n")
	want := []string{"getting-started", "null-db-reset", "whats-in-it-and-why", "api--types", "api--types-1", "see-the-docs", "log_file", "ključ-20"}
	if got := anchors(text); !slices.Equal(got, want) {
		t.Errorf("anchors = %q, want %q", got, want)
	}
}

func TestLinksAreFound(t *testing.T) {
	text := strings.Join([]string{
		"[a](a.md) and ![b](b.svg \"title\")", "`[code](no.md)`", "~~~", "[code](no.md)", "```", "~~~",
		`<source srcset="c.svg"><img src="d.svg"> <a href="e.md">`, "[name]: f.md", "[`g`](g.md#x)",
	}, "\n")
	var got []string
	for _, l := range links(text) {
		got = append(got, l.target)
	}
	if want := []string{"a.md", "b.svg", "c.svg", "d.svg", "e.md", "f.md", "g.md#x"}; !slices.Equal(got, want) {
		t.Errorf("links = %q, want %q", got, want)
	}
}

func TestBrokenLinksAreReported(t *testing.T) {
	root := t.TempDir()
	for file, content := range map[string]string{
		"docs/a.md": "# One\n## Two words\n", "docs/b.md": "# B\n", "docs/pic.svg": "<svg/>", "template/README.md": "# T\n", "llms.txt": "",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, file)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		file, target string
		ok           bool
	}{
		{"docs/a.md", "b.md", true},
		{"docs/a.md", "b.md#b", true},
		{"docs/a.md", "#two-words", true},
		{"docs/a.md", "..", true},
		{"docs/a.md", "../llms.txt", true},
		{"docs/a.md", "https://go.dev/dl", true},
		{"docs/a.md", raw + "docs/b.md", true},
		{"docs/a.md", "https://github.com/zf201/nullstack/blob/main/docs/a.md#one", true},
		{"docs/a.md", "https://github.com/zf201/nullstack/tree/main/docs", true},
		{"docs/a.md", "", false},
		{"docs/a.md", "c.md", false},
		{"docs/a.md", "B.md", false},
		{"docs/a.md", "#three", false},
		{"docs/a.md", "b.md#two-words", false},
		{"docs/a.md", "pic.svg#b", false},
		{"docs/a.md", "/docs/b.md", false},
		{"docs/a.md", "../../x.md", false},
		{"docs/a.md", "http://go.dev", false},
		{"docs/a.md", "https://nowhere", false},
		{"docs/a.md", raw + "docs/c.md", false},
		{"docs/a.md", "https://github.com/zf201/nullstack/blob/main/docs/a.md#three", false},
		{"template/README.md", "../docs/a.md", false},
	} {
		if problem := checkLink(root, c.file, c.target); (problem == "") != c.ok {
			t.Errorf("%s in %s: %q, want ok = %t", c.target, c.file, problem, c.ok)
		}
	}
}
