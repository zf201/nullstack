package scaffold

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// ignoreRule is a line of a .gitignore file.
type ignoreRule struct {
	folder      string // where the file is; the rule holds below it
	pattern     string
	onlyFolders bool
	anywhere    bool // the pattern is for the last part of the path
	keep        bool // the file is not ignored after all
}

type ignoreRules []ignoreRule

// usuallyIgnored is what only belongs to one computer, whatever the template says.
var usuallyIgnored = mustParse(".git", ".env*", "!.env.example", "node_modules", "coverage", "*.log", ".DS_Store", "/deploy.json",
	"/web/dist/*", "!/web/dist/.gitkeep")

// match reports whether git would ignore the file. As in git, the last rule that
// fits counts.
func (rules ignoreRules) match(name string, isFolder bool) (ignored bool) {
	for _, r := range rules {
		inside := name
		if r.folder != "." {
			var below bool
			if inside, below = strings.CutPrefix(name, r.folder+"/"); !below {
				continue
			}
		}
		if r.anywhere {
			inside = path.Base(inside)
		}
		if fits, _ := path.Match(r.pattern, inside); fits && (isFolder || !r.onlyFolders) {
			ignored = !r.keep
		}
	}
	return ignored
}

func readIgnoreFile(src fs.FS, name string) (ignoreRules, error) {
	content, err := fs.ReadFile(src, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rules, err := parseIgnore(path.Dir(name), strings.Split(string(content), "\n"))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return rules, nil
}

func parseIgnore(folder string, lines []string) (rules ignoreRules, err error) {
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		r := ignoreRule{folder: folder}
		pattern, keep := strings.CutPrefix(line, "!")
		pattern, r.onlyFolders = strings.CutSuffix(pattern, "/")
		r.keep, r.anywhere = keep, !strings.Contains(pattern, "/")
		r.pattern = strings.TrimPrefix(pattern, "/")
		// The template needs neither, so they are not worth more code.
		if _, err := path.Match(r.pattern, ""); err != nil || strings.Contains(pattern, "**") || strings.Contains(pattern, `\`) {
			return nil, fmt.Errorf("null new does not understand the rule %q", line)
		}
		rules = append(rules, r)
	}
	return rules, nil
}

func mustParse(lines ...string) ignoreRules {
	rules, err := parseIgnore(".", lines)
	if err != nil {
		panic(err)
	}
	return rules
}
