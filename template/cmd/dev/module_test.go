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
	write(t, root, iconFile, "export const icons = {\n  package: (\n    <path />\n  ),\n  \"arrow-left\": <path />,\n  users: <path />,\n};\n")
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
		{"sprockets/--fields/name:string user_id:int/--owner/user", "makes the column user_id itself"},
		{"sprockets/--fields/name:string done:bool", "\n  null make module sprockets --fields \"name:string done:bool\" --owner user\n"},
		{"sprockets/--fields/name:string/--owner/me", "user or everyone"},
		{"sprockets/--fields/name:string/--owner/everyone/--icon/rocket", "among: package, arrow-left, users"},
		{"sprockets/--fields/name:string/--belongs-to/nosprockets", "no module internal/modules/nosprockets"},
		{"widgets/--owner/everyone/--fields/name:string done:bool", "is there already"},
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
	code, stdout, stderr := runIn(t, root, "make", "module", "sprocket-orders", "--fields", "name:string state:on|off", "--owner", "user", "--dry-run")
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

// The page of the parent leads to what belongs to it, unless somebody has rewritten it.
func TestParentLinksToTheModule(t *testing.T) {
	m, err := newModule("sprockets", "", "name:string", &parent{JSON: "machineId", One: "machine"})
	if err != nil {
		t.Fatal(err)
	}
	const line = "  { label: \"Added\", value: <Time value={it.createdAt} /> },\n"
	if got, err := m.linkFrom("[\n" + line + "]"); err != nil || !strings.Contains(got, "`/sprockets?machineId=${it.id}`") || !strings.HasSuffix(got, line+"]") {
		t.Errorf("page = %s, %v; want a link above the last line", got, err)
	}
	if got, err := m.linkFrom("[{ label: \"Sprockets\" },\n" + line + "]"); err != nil || !strings.Contains(got, "{ label: \"Sprockets of this machine\", value: <a") {
		t.Errorf("page = %s, %v; want another label than that of the field", got, err)
	}
	if got, err := m.linkFrom("other"); err != nil || got != "other" {
		t.Errorf("page = %q, %v; want no change", got, err)
	}
}

// A list has no room for everything: amounts and days are what people look for in it.
func TestShownInTheList(t *testing.T) {
	for fields, want := range map[string]string{
		"name:string": "",
		"name:string code:string? email:email notes:text":                                         "code email",
		"name:string code:string? issued_on:date due_on:date? seats:int total:money state:on|off": "issuedOn dueOn total state",
	} {
		m, err := newModule("sprockets", "", fields, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range m.Shown() {
			got = append(got, f.JSON)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s shows %q, want %q", fields, got, want)
		}
	}
}

// On a phone the line below the name says what somebody chooses a record by.
func TestShownOnAPhone(t *testing.T) {
	for fields, want := range map[string]string{
		"name:string":                                                           "it.machineName",
		"name:string email:email notes:text":                                    "it.machineName, it.email",
		"name:string state:on|off due:date? paid:bool":                          "<StateBadge state={it.state} />, it.due !== null && <Time value={it.due} />, it.paid && \"Paid\"",
		"name:string total:money discount:money due:date":                       "<Time value={it.due} />, formatMoney(it.total), it.machineName", // a day that has no column
		"name:string total:money? issuedOn:date dueOn:date state:on|off b:bool": "<StateBadge state={it.state} />, <Time value={it.issuedOn} />, it.total !== null && formatMoney(it.total)",
	} {
		m, err := newModule("sprockets", "", fields, &parent{JSON: "machineId", NameJSON: "machineName"})
		if err != nil {
			t.Fatal(err)
		}
		m.Var = "it"
		if got := strings.Join(m.Secondary(), ", "); got != want {
			t.Errorf("%s shows %s, want %s", fields, got, want)
		}
	}
}

// The line below the name ends where the columns for tablets begin. More columns than it
// has facts would leave no room for the name there.
func TestATabletHasColumnsForWhatAPhoneShows(t *testing.T) {
	for fields, want := range map[string]string{
		"title:string dueOn:date? done:bool":                                    "dueOn done machine",
		"title:string startOn:date dueOn:date done:bool n:int":                  "startOn done machine",
		"title:string label:string other:string":                                "label machine",
		"title:string state:on|off total:money due:date b:bool":                 "state total due",
		"title:string state:on|off kind:a|b total:money? due:date other:string": "state total", // no room for the day, on any screen
	} {
		m, err := newModule("sprockets", "", fields, &parent{JSON: "machine", NameJSON: "machineName"})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range m.Shown() {
			if strings.Contains(m.InColumn(f), `hideBelow: "sm"`) {
				got = append(got, f.JSON)
			}
		}
		if m.HideBelow("") == "sm" {
			got = append(got, "machine")
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s has %q from 640 px on, want %q", fields, got, want)
		}
	}
}

// machines is a module as somebody has changed it: the app gives the number.
func machines(t *testing.T, root, get string) {
	t.Helper()
	const dir = "internal/modules/machines/"
	write(t, root, dir+"machines.go", `package machines
type Machine struct {
	ID uuid.UUID `+"`json:\"id\"`"+`
	OwnerName string `+"`json:\"ownerName\"`"+`
	Number string `+"`json:\"number\"`"+`
	Weight int64 `+"`json:\"weight\"`"+`
}
type NewMachine struct {
	Weight int64 `+"`json:\"weight\"`"+`
}
func (s *Service) Get(`+get+`) (Machine, error) { return Machine{}, nil }
`)
	write(t, root, dir+"internal/db/models.go", "package db\ntype Machine struct {\n\tID uuid.UUID\n\tNumber string\n\tWeight int64\n}\n")
	write(t, root, appFile, strings.Replace(moduleApp, "p parts) {\n", "p parts) {\n\tmachineService := machines.NewService(p.pool)\n", 1))
	write(t, root, "api/openapi.json", `{"operationId":"list-machines"}`)
}

func TestParentWithANumberOfTheApp(t *testing.T) {
	root := moduleProject(t)
	t.Chdir(root)
	machines(t, root, "ctx context.Context, id uuid.UUID")
	p, err := findParent("machines")
	if err != nil {
		t.Fatal(err)
	}
	if want := "INSERT INTO machines (id, weight, number) VALUES ($1, 1, 'Ana')"; p.LabelJSON != "number" || p.Insert != want {
		t.Errorf("label %q, insert %q; want number and %q", p.LabelJSON, p.Insert, want)
	}
}

// Its names would show what belongs to somebody else.
func TestParentThatBelongsToAUser(t *testing.T) {
	root := moduleProject(t)
	t.Chdir(root)
	machines(t, root, "ctx context.Context, userID, id uuid.UUID")
	code, _, stderr := runIn(t, root, "make", "module", "sprockets", "--belongs-to", "machines", "--fields", "name:string", "--owner", "everyone")
	if code == 0 || !strings.Contains(stderr, "use --owner user") {
		t.Errorf("a module of everyone = %d, %q; want a refusal", code, stderr)
	}
	p, err := findParent("machines")
	if err != nil {
		t.Fatal(err)
	}
	if !p.OfUser || !strings.Contains(p.Insert, "user_id") || !strings.Contains(p.namesQuery(), "AND user_id = @user_id") || !strings.Contains(p.namesMethod(), "userID uuid.UUID, ids") {
		t.Errorf("parent = %+v; want the user in all of it", p)
	}

	// Its migration adds an index to the table of the parent, which null check must take.
	m, err := newModule("sprockets", "", "name:string", p)
	if err != nil {
		t.Fatal(err)
	}
	m.OfUser = true
	files := m.files()
	sql, err := files[len(files)-1].render()
	if err != nil {
		t.Fatal(err)
	}
	if lines, texts := unsafeLines(t, string(sql)); len(lines) > 0 || !strings.Contains(string(sql), "CREATE UNIQUE INDEX") {
		t.Errorf("the migration is unsafe in lines %v: %s\n%s", lines, texts, sql)
	}

	// Its names, written by hand, forget the user.
	write(t, root, "internal/modules/machines/names.go", "package machines\nfunc (s *Service) Names(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) { return nil, nil }\n")
	if _, err := findParent("machines"); err == nil || !strings.Contains(err.Error(), "must take the userID") {
		t.Errorf("error = %v, want a refusal", err)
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
