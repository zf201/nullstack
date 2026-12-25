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

func TestQueriesAskForTheUser(t *testing.T) {
	problems, err := queriesOfAllUsers("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range problems {
		t.Error(problem)
	}
}

func TestQueryOfAllUsersIsReported(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"db/migrations/00001_notes.sql": `-- +goose Up
CREATE TABLE notes (
    id      uuid PRIMARY KEY, -- not a list; of anything
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE
);
CREATE TABLE customers (id uuid PRIMARY KEY, notes text);
CREATE TABLE tags (id uuid PRIMARY KEY);
CREATE TABLE prices (id uuid PRIMARY KEY); -- without a user_id uuid
`,
		"db/migrations/00002_tags.sql": "-- +goose Up\nALTER TABLE tags\n    ADD COLUMN name text,\n    ADD COLUMN user_id uuid REFERENCES users;\n",
		"internal/modules/notes/queries.sql": `-- name: GetNote :one
SELECT * FROM notes WHERE id = @id AND user_id = @user_id;

-- name: AddNote :one
INSERT INTO notes (id, user_id) VALUES (@id, @user_id) RETURNING *;

-- name: AddNoteOfNobody :exec
INSERT INTO notes (id) VALUES (@id);

-- name: CountNotes :one
-- Counts them, whatever their user_id = @user_id is.
SELECT count(*) FROM notes;

-- name: ShowOwner :one
SELECT id, user_id FROM notes AS n WHERE n.id = @id;

-- name: GiveAway :exec
UPDATE notes SET user_id = @user_id WHERE id = @id;

-- name: ListWithNames :many
SELECT users.name FROM users JOIN notes ON users.id = notes.user_id;

-- name: ListWithTags :many
SELECT notes.id FROM customers, notes JOIN tags ON tags.user_id = notes.user_id WHERE notes.user_id = @user_id;

-- name: ListPairs :many
SELECT 1 FROM customers c, tags;

-- name: DeleteOld :exec
-- All users: the daily job removes them.
DELETE FROM notes WHERE id < @id;

-- name: DeleteOlder :exec
-- All users:
DELETE FROM notes WHERE id < @id;
`,
		"internal/modules/customers/queries.sql": "-- name: ListCustomers :many\nSELECT id, notes FROM customers ORDER BY notes;\n",
	})
	problems, err := queriesOfAllUsers(root)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, problem := range problems {
		found = append(found, strings.Join(strings.Fields(problem)[:5], " "))
	}
	want := []string{
		"internal/modules/notes/queries.sql: AddNoteOfNobody saves notes without",
		"internal/modules/notes/queries.sql: CountNotes uses notes of",
		"internal/modules/notes/queries.sql: ShowOwner uses notes of",
		"internal/modules/notes/queries.sql: GiveAway uses notes of",
		"internal/modules/notes/queries.sql: ListWithNames uses notes of",
		"internal/modules/notes/queries.sql: ListPairs uses tags of",
		"internal/modules/notes/queries.sql: DeleteOlder uses notes of",
	}
	if !slices.Equal(found, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(problems, "\n"), strings.Join(want, "\n"))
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

var (
	sqlComment = regexp.MustCompile(`--.*`)
	ownedTable = regexp.MustCompile(`(?is)\b(?:CREATE\s+TABLE|ALTER\s+TABLE)\s+(?:IF\s+(?:NOT\s+)?EXISTS\s+)?(\w+)\b.*?(?:[(,]|\bADD(?:\s+COLUMN)?(?:\s+IF\s+NOT\s+EXISTS)?)\s*user_id\s+uuid\b`)
	// usedTables has the names after such a word, also "notes n, tags".
	usedTables = regexp.MustCompile(`(?i)\b(FROM|JOIN|INTO|UPDATE|USING)\s+((?:\w+(?:\s+(?:AS\s+)?\w+)?\s*,\s*)*\w+)`)
	allUsers   = regexp.MustCompile(`(?m)^-- All users: *\S`)
	newValues  = regexp.MustCompile(`(?is)\bSET\b.*?(\bWHERE\b|$)`)
	savesUser  = regexp.MustCompile(`(?is)\bINTO\s+\w+(?:\s+AS\s+\w+)?\s*\([^)]*\buser_id\b`)
	asksUser   = regexp.MustCompile(`(?i)\buser_id\s*=\s*(@|sqlc\.)`)
)

// queriesOfAllUsers returns the queries that use a table with a user_id, and neither
// compare it with a parameter nor say why not. It reads words and not SQL, so it finds
// what somebody forgot, but it is no proof.
func queriesOfAllUsers(root string) (problems []string, err error) {
	migrations, err := filepath.Glob(filepath.Join(root, "db", "migrations", "*.sql"))
	if err != nil {
		return nil, err
	}
	owned := map[string]bool{}
	for _, file := range migrations {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		for statement := range strings.SplitSeq(sqlComment.ReplaceAllString(string(content), ""), ";") {
			if table := ownedTable.FindStringSubmatch(statement); table != nil {
				owned[table[1]] = true
			}
		}
	}

	files, err := filepath.Glob(filepath.Join(root, "internal", "modules", "*", "queries.sql"))
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		for _, query := range strings.Split(string(content), "-- name: ")[1:] {
			if allUsers.MatchString(query) {
				continue
			}
			name, _, _ := strings.Cut(query, " ")
			_, query, _ = strings.Cut(query, "\n")
			sql := sqlComment.ReplaceAllString(query, "")
			where := fmt.Sprintf("internal/modules/%s/queries.sql: %s", filepath.Base(filepath.Dir(file)), name)
			for _, used := range usedTables.FindAllStringSubmatch(sql, -1) {
				problem := ""
				for part := range strings.SplitSeq(used[2], ",") {
					table := strings.Fields(part)[0]
					switch {
					case !owned[table]:
					case strings.EqualFold(used[1], "INTO"):
						if !savesUser.MatchString(sql) {
							problem = where + " saves " + table + " without their user: add the column user_id, from httpx.CurrentUser(ctx).ID in http.go"
						}
					case !asksUser.MatchString(newValues.ReplaceAllString(sql, "$1")):
						problem = where + " uses " + table + " of all users: add user_id = @user_id to its WHERE, from httpx.CurrentUser(ctx).ID in http.go. " +
							"Only if it is really for all, such as in a daily job, say why in a line below its name: -- All users: <why>"
					}
				}
				if problem != "" {
					problems = append(problems, problem)
					break
				}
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
