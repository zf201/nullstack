package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// The CI of the template makes modules in a new project and runs null check. These
// tests are about what comes before. Their names are ones that no project has.

const moduleApp = `package main

import (
	"errors"

	"github.com/ana/shop/internal/platform/httpx"
)

func addModules(api *httpx.API, p parts) {
}
`

// moduleProject is as much of a project as a module is connected to. It is no copy of
// this one, or Go would run all tests here again after each change of any file.
func moduleProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, appFile, moduleApp)
	write(t, root, webNav, "export const nav = [\n];\n")
	write(t, root, webApp, "import { NotFoundPage } from \"./pages/NotFoundPage\";\n  <Route default component={NotFoundPage} />\n")
	write(t, root, seedFile, "-- samples\n")
	return root
}

func TestMakeModuleRefuses(t *testing.T) {
	root := moduleProject(t)
	write(t, root, "internal/modules/widgets/widgets.go", "package widgets\n")
	for _, c := range []struct {
		args string // separated by /
		want string
	}{
		{"sprockets", moduleExample},
		{"--fields/name:string", moduleExample},
		{"sprockets/more/--fields/name:string", moduleExample},
		{"sprockets/--fields/name:string/--force", "--help"},
		{"Things/--fields/name:string done:bool", "lower-case"},
		{"sprocket/--fields/name:string done:bool", "--singular"},
		{"types/--fields/name:string done:bool", "type cannot be used"},
		{"analyse/--singular/analysis/--fields/name:string done:bool", "analyse cannot be used"},
		{"sprockets/--fields/name:string done:maybe", "bool, date, email"},
		{"sprockets/--fields/name:string done:bool?", `no kind "bool?"`},
		{"sprockets/--fields/name:string order:int", "cannot be named order"},
		{"sprockets/--fields/name:string version:int", "cannot be named version"},
		{"sprockets/--fields/name:string dueOn:date due_on:date", "two fields due_on"},
		{"sprockets/--fields/name:string state:on|on", `"on" does not work`},
		{"sprockets/--fields/name:string state:on|off?", "always has a value"},
		{"sprockets/--fields/note:text done:bool", "must be a string"},
		{"sprockets/--fields/name:string", "two fields"},
		{"sprockets/--fields/name:string/--belongs-to/nosprockets", "no module internal/modules/nosprockets"},
		{"widgets/--fields/name:string done:bool", "is there already"},
		{"services/--fields/name:string done:bool", "Service cannot be the name of a type"},
		{"sprockets/--fields/name:string input:on|off", "Input cannot be the name of a type"},
		{"sprockets/--fields/name:string sprocket:on|off", "Sprocket cannot be the name of a type"},
		{"sprockets-of-the-old-factory-in-town/--singular/x/--fields/name:string day_of_the_last_inspection:date", "Postgres allows 63"},
	} {
		code, stdout, stderr := runIn(t, root, append([]string{"make", "module"}, strings.Split(c.args, "/")...)...)
		if code == 0 || stdout != "" || !strings.Contains(stderr, c.want) {
			t.Errorf("make module %s = %d, %q, %q; want a refusal with %q", c.args, code, stdout, stderr, c.want)
		}
	}
}

func TestMakeModuleDryRun(t *testing.T) {
	root := moduleProject(t)
	before := read(t, root, appFile)
	code, stdout, stderr := runIn(t, root, "make", "module", "sprocket-orders", "--fields", "name:string state:on|off", "--dry-run")
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr)
	}
	for _, want := range []string{
		"internal/modules/sprocketorders/service.go", "_sprocket_orders.sql", "features/sprocket-orders/SprocketOrderList.tsx", "features/sprocket-orders/StateBadge.tsx",
		"changed  " + appFile, "changed  " + seedFile, "One of them is a sprocket order",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output lacks %s: %s", want, stdout)
		}
	}
	if _, err := os.Stat("internal/modules/sprocketorders"); err == nil || read(t, root, appFile) != before {
		t.Error("--dry-run changed the project")
	}
}

// A project has another module path than the template, and may write its code differently.
func TestModuleIsConnected(t *testing.T) {
	m, err := newModule("sprockets", "", "name:string done:bool", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.connect(moduleApp)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\t\"example.com/app/internal/modules/sprockets\"\n",
		"\tsprocketService := sprockets.NewService(p.pool)\n\tsprockets.RegisterHTTP(api, sprocketService)\n}\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("app.go lacks %q:\n%s", want, got)
		}
	}
	if _, err := m.connect("package main"); err == nil || !strings.Contains(err.Error(), "no function addModules") {
		t.Errorf("error = %v; want what is missing", err)
	}
	for route, isKnown := range map[string]bool{
		"<Route default component={NotFoundPage} />": true, "<Route component={NotFoundPage} default />": true, "<Route path=\"/\" component={Start} />": false,
	} {
		root := moduleProject(t)
		t.Chdir(root)
		write(t, root, webApp, "import { NotFoundPage } from \"./pages/NotFoundPage\";\n  "+route+"\n")
		if _, err := m.edits(); isKnown != (err == nil) || err != nil && !strings.Contains(err.Error(), "component={NotFoundPage}") {
			t.Errorf("%s: error = %v", route, err)
		}
	}
}

func TestSingular(t *testing.T) {
	for word, want := range map[string]string{
		"projects": "project", "companies": "company", "addresses": "address", "boxes": "box", "branches": "branch",
		"invoices": "invoice", "people": "person", "ties": "tie", "news": "", "status": "", "orders": "order", "shelves": "shelf", "archives": "archive", "potatoes": "potato", "shoes": "shoe", "address": "", "sheep": "", "s": "",
	} {
		if got := singularOf(word); got != want {
			t.Errorf("singular of %s = %q, want %q", word, got, want)
		}
	}
}

func TestWriteAllOrNothing(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	write(t, root, "old", "before")
	write(t, root, "there", "mine")
	changes := []change{{"old", []byte("before"), []byte("after")}, {"new/file", nil, []byte("new")}, {"there", nil, []byte("other")}}
	if err := writeAll(changes); err == nil {
		t.Error("a file that is there was accepted")
	}
	if _, err := os.Stat("new"); err == nil || read(t, root, "old") != "before" || read(t, root, "there") != "mine" {
		t.Error("a failure left changes behind")
	}
	if err := writeAll([]change{{"old", []byte("something else"), []byte("after")}}); err == nil || read(t, root, "old") != "before" {
		t.Errorf("error = %v; want a file that was changed in the meantime to be kept", err)
	}
	if err := writeAll(changes[:2]); err != nil || read(t, root, "old") != "after" || read(t, root, "new/file") != "new" {
		t.Errorf("error = %v; want both files written", err)
	}
}

func TestFieldNames(t *testing.T) {
	fields, err := parseFields("sprockets", "dueOn:date customer_id_2:string")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fields {
		got = append(got, f.Column, f.JSON, f.Go, f.Label)
	}
	// As sqlc spells them in Go, or the generated code would not fit.
	if want := []string{"due_on", "dueOn", "DueOn", "Due on", "customer_id_2", "customerId2", "CustomerID2", "Customer id 2"}; !slices.Equal(got, want) {
		t.Errorf("names = %q, want %q", got, want)
	}
}
