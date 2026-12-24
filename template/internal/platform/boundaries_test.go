// The one layer rule that .golangci.yml cannot express: the others are there.
// This test reads the files itself and imports none of them, so null check --fast
// runs it after every change of Go code.
package platform_test

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestModulesUseOnlyEachOthersRootPackage(t *testing.T) {
	const root = "../.."
	files, problems, err := moduleImports(root)
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatalf("no Go files in %s/internal/modules, so nothing was checked", root)
	}
	for _, problem := range problems {
		t.Error(problem)
	}
}

func TestReachingIntoAnotherModuleIsReported(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":                              "module example.com/shop\n",
		"internal/modules/billing/billing.go": "package billing\n",
		"internal/modules/orders/orders.go": `package orders

import (
	_ "example.com/shop/internal/modules/billing"
	_ "example.com/shop/internal/modules/orders/prices"
)
`,
		"internal/modules/orders/prices/prices.go": `package prices

import _ "example.com/shop/internal/modules/billing/rates"
`,
		"internal/modules/orders/orders_test.go": `package orders_test

import _ "example.com/shop/internal/modules/billing/billingtest"
`,
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, problems, err := moduleImports(root)
	if err != nil {
		t.Fatal(err)
	}
	const advice = ": a module may use only another module's root package, so export what you need in "
	want := []string{
		"internal/modules/orders/orders_test.go:3" + advice + "internal/modules/billing and import that",
		"internal/modules/orders/prices/prices.go:3" + advice + "internal/modules/billing and import that",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
}

// moduleImports reads every Go file of the modules below root, and returns how
// many there are and which of their imports reach into another module.
func moduleImports(root string) (files int, problems []string, err error) {
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return 0, nil, err
	}
	module := ""
	for line := range strings.Lines(string(gomod)) {
		if name, ok := strings.CutPrefix(line, "module "); ok {
			module = strings.TrimSpace(name)
		}
	}
	modules := module + "/internal/modules/"

	dir := filepath.Join(root, "internal", "modules")
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "testdata" {
			return filepath.SkipDir
		}
		if entry.IsDir() || filepath.Ext(path) != ".go" {
			return nil
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		own, _, _ := strings.Cut(filepath.ToSlash(relative), "/")
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		files++
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			inside, ok := strings.CutPrefix(imported, modules)
			if other, sub, _ := strings.Cut(inside, "/"); ok && other != own && sub != "" {
				problems = append(problems, fmt.Sprintf("internal/modules/%s:%d: a module may use only another module's root package, so export what you need in internal/modules/%s and import that",
					filepath.ToSlash(relative), set.Position(spec.Pos()).Line, other))
			}
		}
		return nil
	})
	return files, problems, err
}
