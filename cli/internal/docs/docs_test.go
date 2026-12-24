// Package docs only holds tests. They compare the documentation of the repository
// with the files, the commands and the settings that it describes.
package docs

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	root = "../../.."
	raw  = "https://raw.githubusercontent.com/zf201/nullstack/main/"
)

func read(t *testing.T, file string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// pages are the files in docs/, by their path from the root.
func pages(t *testing.T) (pages []string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		pages = append(pages, "docs/"+filepath.Base(file))
	}
	if len(pages) == 0 {
		t.Fatal("docs/ has no pages")
	}
	return pages
}

func TestDocsLinks(t *testing.T) {
	for _, file := range append(pages(t), "README.md", "llms.txt", "template/README.md") {
		for _, problem := range checkLinks(root, file) {
			t.Error(problem)
		}
	}
}

func TestLlmsListsEveryPage(t *testing.T) {
	text := read(t, "llms.txt")
	if !regexp.MustCompile(`\A# nullstack\n\n> \S`).MatchString(text) {
		t.Error("llms.txt must start with # nullstack and then a summary after >, see llmstxt.org")
	}
	for _, page := range append(pages(t), "template/AGENTS.md") {
		entry := regexp.MustCompile(`(?m)^- \[[^\]]+\]\(` + regexp.QuoteMeta(raw+page) + `\): \S`)
		if n := len(entry.FindAllString(text, -1)); n != 1 {
			t.Errorf("llms.txt has %d entries for %s, want one: - [name](%s): when to read it", n, page, raw+page)
		}
	}
	for _, l := range links(text) {
		if !strings.HasPrefix(l.target, "https://") {
			t.Errorf("llms.txt:%d: %s must be a complete address, because the file is read alone", l.line, l.target)
		}
	}
}

func TestSettingsAreDocumented(t *testing.T) {
	names := func(file, pattern string) (names []string) {
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(read(t, file), -1) {
			names = append(names, m[1])
		}
		return names
	}
	compare(t, "docs/settings.md", names("docs/settings.md", "(?m)^### `([A-Z_]+)`$"),
		"template/.env.example", names("template/.env.example", `(?m)^([A-Z_]+)=`))
}

func TestCommandsAreDocumented(t *testing.T) {
	const page = "docs/commands.md"
	var documented []string
	sections := map[string]string{}
	for _, section := range strings.Split(read(t, page), "\n### ")[1:] {
		heading, text, _ := strings.Cut(section, "\n")
		name := strings.Trim(heading, "`")
		text, _, _ = strings.Cut(text, "\n## ") // the next chapter
		documented, sections[name] = append(documented, name), text
	}
	real := maps.Collect(maps.All(projectCommands(t)))
	maps.Copy(real, ownCommands(t))
	maps.Copy(real, appCommands(t))
	compare(t, page, documented, "the code", slices.Sorted(maps.Keys(real)))
	for name, flags := range real {
		// An example shows a flag, but does not explain it.
		explained := flagPattern.FindAllString(strings.Join(prose(sections[name]), "\n"), -1)
		for _, flag := range flags {
			if !slices.Contains(explained, flag) {
				t.Errorf("%s does not explain %s of %s", page, flag, name)
			}
		}
		for _, flag := range flagPattern.FindAllString(sections[name], -1) {
			if !slices.Contains(flags, flag) {
				t.Errorf("%s has %s in the section of %s, which does not take it", page, flag, name)
			}
		}
	}
}

// compare reports what only one of two lists has, and what the first has twice.
func compare(t *testing.T, page string, documented []string, source string, real []string) {
	t.Helper()
	if len(real) == 0 {
		t.Fatalf("found nothing in %s: the test no longer understands it", source)
	}
	for _, name := range real {
		if !slices.Contains(documented, name) {
			t.Errorf("%s has no heading ### `%s`, which is in %s", page, name, source)
		}
	}
	for i, name := range documented {
		if !slices.Contains(real, name) {
			t.Errorf("%s has %s, which is not in %s", page, name, source)
		}
		if slices.Contains(documented[:i], name) {
			t.Errorf("%s has %s twice", page, name)
		}
	}
}

var flagPattern = regexp.MustCompile(`--[a-z][a-z-]*`)

// projectCommands reads the list of commands in the template's cmd/dev, and their
// flags. The cli cannot import it, and building it here would need a network.
func projectCommands(t *testing.T) map[string][]string {
	found := map[string][]string{}
	list, _ := variable(t, "template/cmd/dev/main.go", "commands").(*ast.CompositeLit)
	if list == nil {
		t.Fatal("template/cmd/dev/main.go has no list of commands")
	}
	for _, element := range list.Elts {
		name, flags := "", []string{}
		for _, field := range element.(*ast.CompositeLit).Elts {
			field := field.(*ast.KeyValueExpr)
			switch field.Key.(*ast.Ident).Name {
			case "name":
				name = texts(field.Value)[0]
			case "flags":
				flags = texts(field.Value)
			}
		}
		found["null "+name] = flags
	}
	return found
}

// ownCommands reads the commands that null handles itself, and their flags from
// the lines that start with "usage: null".
func ownCommands(t *testing.T) map[string][]string {
	found := map[string][]string{}
	list, _ := variable(t, "cli/cmd/null/main.go", "own").(*ast.CompositeLit)
	if list == nil {
		t.Fatal("cli/cmd/null/main.go has no list of its own commands")
	}
	for _, element := range list.Elts {
		name := texts(element.(*ast.KeyValueExpr).Key)[0]
		// --version is another way to write version, so it belongs to that section.
		if plain, isFlag := strings.CutPrefix(name, "--"); isFlag {
			found["null "+plain] = append(found["null "+plain], name)
		} else {
			found["null "+name] = nil
		}
	}
	for _, file := range []string{"main.go", "new.go", "update.go"} {
		for _, m := range regexp.MustCompile(`usage: (null \w+)(.*)`).FindAllStringSubmatch(read(t, "cli/cmd/null/"+file), -1) {
			if _, known := found[m[1]]; !known {
				t.Errorf("%s explains %s, which does not exist", file, m[1])
			}
			found[m[1]] = append(found[m[1]], flagPattern.FindAllString(m[2], -1)...)
		}
	}
	return found
}

// appCommands reads the commands of the app's binary from its usage. Those with a
// flag are the same command.
func appCommands(t *testing.T) map[string][]string {
	found := map[string][]string{}
	usage := texts(variable(t, "template/cmd/app/main.go", "usage"))[0]
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z]+)(.*?)  `).FindAllStringSubmatch(usage, -1) {
		name := "app " + m[1]
		found[name] = append(found[name], flagPattern.FindAllString(m[2], -1)...)
	}
	return found
}

// variable returns the value of a variable or constant of a Go file.
func variable(t *testing.T, file, name string) ast.Expr {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, file), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, declaration := range parsed.Decls {
		group, ok := declaration.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range group.Specs {
			if value, ok := spec.(*ast.ValueSpec); ok && value.Names[0].Name == name && len(value.Values) == 1 {
				return value.Values[0]
			}
		}
	}
	t.Fatalf("%s has no %s", file, name)
	return nil
}

// texts returns the string literals in an expression.
func texts(e ast.Expr) (all []string) {
	ast.Inspect(e, func(n ast.Node) bool {
		if literal, ok := n.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			text, _ := strconv.Unquote(literal.Value) // the parser has accepted it
			all = append(all, text)
		}
		return true
	})
	return all
}
