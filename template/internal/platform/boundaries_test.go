// The rules about modules that .golangci.yml cannot express: the others are there.
// These tests read the files themselves and import none of them, so null check
// --fast runs them after every change of Go code.
package platform_test

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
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
	writeProject(t, root, map[string]string{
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
	})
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

func TestEveryModuleIsConnected(t *testing.T) {
	problems, err := unconnected("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range problems {
		t.Error(problem)
	}
}

func TestForgottenModuleIsReported(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"go.mod": "module example.com/shop\n",
		"internal/modules/billing/http.go": `package billing

func RegisterHTTP() {}
`,
		"internal/modules/orders/orders.go": `package orders

func RegisterHTTP() {}
func RegisterJobs() {}
func Registered() {}

type Registry struct{}

func (Registry) RegisterMore() {}
`,
		"cmd/app/app.go": `package main

import orderbook "example.com/shop/internal/modules/orders"

func main() {
	billing.RegisterHTTP() // of another package, as billing is not imported
	orderbook.RegisterHTTP()
}
`,
		"cmd/app/app_test.go": `package main

import "example.com/shop/internal/modules/orders"

func init() { orders.RegisterJobs() }
`,
	})
	problems, err := unconnected(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"internal/modules/billing has RegisterHTTP, but the app never calls it: add billing.RegisterHTTP to addModules in cmd/app/app.go",
		"internal/modules/orders has RegisterJobs, but the app never calls it: add orders.RegisterJobs to addModules in cmd/app/app.go",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
}

func TestJobsHoldNoText(t *testing.T) {
	problems, err := jobsWithText("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range problems {
		t.Error(problem)
	}
}

func TestJobWithTextIsReported(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"internal/modules/orders/jobs.go": `package orders

type paidJob struct {
	OrderID, UserID uuid.UUID
	Lines           []uuid.UUID
	Attempt         int
	At              time.Time
}

func (paidJob) Kind() string { return "orders.paid" }

func (*sentJob) Kind() string { return "orders.sent" }

type notAJob struct{ Name string }
`,
		"internal/modules/orders/orders.go": `package orders

type sentJob struct {
	OrderID uuid.UUID
	Email   string
	Order
}

type Order struct{ Name string }
`,
	})
	problems, err := jobsWithText(root)
	if err != nil {
		t.Fatal(err)
	}
	const advice = ", but a job may hold only IDs, numbers and times, because it stays in the database and its backups: read the rest when it runs. If the type cannot hold personal data, add it to harmless in boundaries_test.go"
	want := []string{
		"internal/modules/orders: sentJob holds Email string" + advice,
		"internal/modules/orders: sentJob holds Order" + advice,
	}
	if !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
}

func writeProject(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// unconnected returns the RegisterHTTP and RegisterJobs of modules below root that
// cmd/app does not call.
func unconnected(root string) (problems []string, err error) {
	module, err := modulePath(root)
	if err != nil {
		return nil, err
	}
	called := map[string]bool{} // such as example.com/app/internal/modules/customers.RegisterHTTP
	err = parseGo(filepath.Join(root, "cmd", "app"), func(file *ast.File) {
		imports := map[string]string{}
		for _, spec := range file.Imports {
			imported, _ := strconv.Unquote(spec.Path.Value) // the parser has accepted it
			name := path.Base(imported)
			if spec.Name != nil {
				name = spec.Name.Name
			}
			imports[name] = imported
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if used, ok := n.(*ast.SelectorExpr); ok {
				if of, ok := used.X.(*ast.Ident); ok {
					called[imports[of.Name]+"."+used.Sel.Name] = true
				}
			}
			return true
		})
	})
	if err != nil {
		return nil, err
	}

	modules, err := os.ReadDir(filepath.Join(root, "internal", "modules"))
	if err != nil {
		return nil, err
	}
	for _, entry := range modules {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		err := parseGo(filepath.Join(root, "internal", "modules", name), func(file *ast.File) {
			for _, declaration := range file.Decls {
				f, ok := declaration.(*ast.FuncDecl)
				if !ok || f.Recv != nil || f.Name.Name != "RegisterHTTP" && f.Name.Name != "RegisterJobs" {
					continue
				}
				if !called[module+"/internal/modules/"+name+"."+f.Name.Name] {
					problems = append(problems, fmt.Sprintf("internal/modules/%s has %s, but the app never calls it: add %s.%[2]s to addModules in cmd/app/app.go",
						name, f.Name.Name, file.Name.Name))
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return problems, nil
}

// harmless are the types of the fields that a job may have.
var harmless = regexp.MustCompile(`^(\[\]|\*)?(uuid\.UUID|time\.Time|bool|u?int(8|16|32|64)?)$`)

// jobsWithText returns the fields of jobs, which are the structs with a method Kind,
// that could hold personal data.
func jobsWithText(root string) (problems []string, err error) {
	dirs, err := filepath.Glob(filepath.Join(root, "internal", "modules", "*"))
	if err != nil {
		return nil, err
	}
	for _, dir := range dirs {
		var jobs []string
		structs := map[string]*ast.StructType{}
		err := parseGo(dir, func(file *ast.File) {
			ast.Inspect(file, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.FuncDecl:
					if n.Recv != nil && n.Name.Name == "Kind" {
						jobs = append(jobs, strings.TrimPrefix(types.ExprString(n.Recv.List[0].Type), "*"))
					}
				case *ast.TypeSpec:
					if s, ok := n.Type.(*ast.StructType); ok {
						structs[n.Name.Name] = s
					}
				}
				return true
			})
		})
		if err != nil {
			return nil, err
		}
		for _, job := range jobs {
			if structs[job] == nil {
				continue
			}
			for _, field := range structs[job].Fields.List {
				kind := types.ExprString(field.Type)
				if harmless.MatchString(kind) {
					continue
				}
				names := []string{}
				for _, name := range field.Names {
					names = append(names, name.Name+" ")
				}
				problems = append(problems, fmt.Sprintf("internal/modules/%s: %s holds %s%s, but a job may hold only IDs, numbers and times, because it stays in the database and its backups: read the rest when it runs. If the type cannot hold personal data, add it to harmless in boundaries_test.go",
					filepath.Base(dir), job, strings.Join(names, ""), kind))
			}
		}
	}
	return problems, nil
}

// parseGo reads the Go files of one folder, without its tests.
func parseGo(dir string, use func(*ast.File)) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return err
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			return err
		}
		use(file)
	}
	return nil
}

func modulePath(root string) (string, error) {
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(gomod)) {
		if name, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(name), nil
		}
	}
	return "", errors.New("go.mod names no module")
}

// moduleImports reads every Go file of the modules below root, and returns how
// many there are and which of their imports reach into another module.
func moduleImports(root string) (files int, problems []string, err error) {
	module, err := modulePath(root)
	if err != nil {
		return 0, nil, err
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
