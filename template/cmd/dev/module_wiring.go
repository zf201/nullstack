package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// parent is the module that a new one belongs to, as its code describes it.
type parent struct {
	Package, Table, Path   string
	One, Plural, Label     string // customer, customers, Customer
	Type, Types, Var       string
	Code, Column, JSON, Go string // customer, customer_id, customerId, CustomerID
	NameJSON, NameGo       string // customerName, CustomerName
	JSONGo                 string // customerID, a variable in Go
	LabelJSON              string // the field that names one, such as name
	HasEmail, hasNames     bool
	OfUser                 bool // each of its records belongs to a user
	labelGo, service       string

	// For the tests: how to make its service, and rows of it and of what it belongs to.
	New, Insert, Sample string
	Inserts             []string
	imports             []string
}

// parentSample is the name of the parent in the tests.
const parentSample = "Ana"

// findParent reads the module named by --belongs-to. It has to be like the example.
func findParent(name string) (*parent, error) {
	if !moduleName.MatchString(name) {
		return nil, fmt.Errorf("--belongs-to %q is not the name of a module", name)
	}
	many := words(name)
	p := &parent{
		Package: strings.Join(many, ""), Table: strings.Join(many, "_"), Path: strings.Join(many, "-"),
		Plural: strings.Join(many, " "), Types: pascal(many), Sample: parentSample,
	}
	code, err := parseModule(p.Package)
	if err != nil {
		return nil, fmt.Errorf("--belongs-to %s: %w", name, err)
	}
	unlike := func(what string) error {
		return fmt.Errorf("--belongs-to %s: %s; make the module without --belongs-to, and connect it by hand, see AGENTS.md", name, what)
	}
	if p.Type = code.recordType(); p.Type == "" {
		return nil, unlike("its service has no method Get that returns one")
	}
	if p.OfUser = code.isOfUser(); !p.OfUser && code.methods["Get"].Type.Params.NumFields() != 2 {
		return nil, unlike("its Get takes more than an ID, and it is not a userID")
	}
	one := words(strings.ToLower(p.Type[:1]) + p.Type[1:])
	p.One, p.Label, p.Var, p.Code = strings.Join(one, " "), sentence(one), camel(one), strings.Join(one, "_")
	p.Column, p.JSON, p.Go = p.Code+"_id", p.Var+"Id", p.Type+"ID"
	p.NameJSON, p.NameGo, p.JSONGo = p.Var+"Name", p.Type+"Name", p.Var+"ID"

	for _, f := range slices.Concat(code.fields("New"+p.Type), code.given(p.Type)) {
		if p.LabelJSON == "" && f.isText() {
			p.LabelJSON, p.labelGo = f.json, f.name
		}
		p.HasEmail = p.HasEmail || f.json == "email" && p.LabelJSON == "name"
	}
	if p.LabelJSON == "" {
		return nil, unlike(p.Type + " has no text that could name one")
	}
	if names := code.methods["Names"]; names != nil {
		p.hasNames = true
		if p.OfUser && names.Type.Params.NumFields() != 3 {
			return nil, unlike("its Names must take the userID, or it gives away what belongs to others")
		}
	}
	document, err := os.ReadFile("api/openapi.json")
	if err != nil {
		return nil, err
	}
	if !strings.Contains(string(document), `"list-`+p.Path+`"`) {
		return nil, unlike("there is no operation list-" + p.Path + " to choose one from")
	}

	wiring, err := os.ReadFile(appFile)
	if err != nil {
		return nil, err
	}
	_, addModules, err := parseApp(wiring)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", appFile, err)
	}
	services := newServices(addModules)
	service, ok := services[p.Package]
	if !ok {
		return nil, unlike(appFile + " does not make its service with NewService")
	}
	p.service = service.name
	if p.New, p.imports, err = services.forTests(p.Package); err != nil {
		return nil, unlike(err.Error())
	}
	if p.Inserts, err = p.insert(code, 0); err != nil {
		return nil, unlike(err.Error())
	}
	return p, nil
}

// insert sets the SQL that saves one record, and returns that for what it belongs to
// itself. Going through the services would need all of their parts.
func (p *parent) insert(code *moduleCode, depth int) (before []string, err error) {
	columns, values := []string{"id"}, []string{"$1"}
	for _, f := range slices.Concat(code.fields("New"+p.Type), code.given(p.Type)) {
		if strings.Contains(f.tag.Get("json"), ",omitempty") || strings.HasPrefix(f.goType, "*") {
			continue
		}
		column := strings.Join(words(f.json), "_")
		value := ""
		switch {
		case f.tag.Get("enum") != "":
			first, _, _ := strings.Cut(f.tag.Get("enum"), ",")
			value = "'" + first + "'"
		case f.tag.Get("format") == "email":
			value = "'ana@example.com'"
		case f.tag.Get("format") == "date":
			value = "'2027-01-31'"
		case f.goType == "string":
			value = "'" + parentSample + "'"
		case strings.HasPrefix(f.goType, "int"):
			value = "1"
		case f.goType == "bool":
			value = "true"
		case f.goType == "uuid.UUID" && depth < 5:
			table, err := referenced(column)
			if err != nil {
				return nil, err
			}
			above := &parent{Package: strings.ReplaceAll(table, "_", ""), Table: table}
			aboveCode, err := parseModule(above.Package)
			if err != nil {
				return nil, err
			}
			above.Type = aboveCode.recordType()
			more, err := above.insert(aboveCode, depth+1)
			if err != nil {
				return nil, err
			}
			before = append(before, more...)
			before = append(before, strings.Replace(above.Insert, "$1", "gen_random_uuid()", 1))
			value = "(SELECT id FROM " + table + ")"
		case f.isGiven: // and probably has a default, such as a time
			continue
		default:
			return nil, fmt.Errorf("the field %s of %s is a %s, which this command cannot fill in for the tests", f.name, p.Type, f.goType)
		}
		columns, values = append(columns, column), append(values, value)
	}
	if code.isOfUser() { // the one user in the database of the test
		columns, values = append(columns, "user_id"), append(values, "(SELECT id FROM users)")
	}
	p.Insert = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", p.Table, strings.Join(columns, ", "), strings.Join(values, ", "))
	return before, nil
}

// moduleCode is what the Go files of a module declare.
type moduleCode struct {
	structs map[string]*ast.StructType
	methods map[string]*ast.FuncDecl // of Service
	columns map[string]bool          // of its tables, as sqlc spells them in Go
}

// parseModule reads the code without compiling it, so it does not matter whether the
// project builds. The columns come from what null gen has made.
func parseModule(pkg string) (*moduleCode, error) {
	files, err := filepath.Glob("internal/modules/" + pkg + "/*.go")
	if err != nil || len(files) == 0 {
		return nil, errors.Join(err, fmt.Errorf("there is no module internal/modules/%s", pkg))
	}
	code := &moduleCode{map[string]*ast.StructType{}, map[string]*ast.FuncDecl{}, map[string]bool{}}
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			return nil, err
		}
		for _, declaration := range file.Decls {
			switch d := declaration.(type) {
			case *ast.FuncDecl:
				if d.Recv != nil && typeText(d.Recv.List[0].Type) == "*Service" {
					code.methods[d.Name.Name] = d
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if s, ok := spec.(*ast.TypeSpec); ok {
						if fields, ok := s.Type.(*ast.StructType); ok {
							code.structs[s.Name.Name] = fields
						}
					}
				}
			}
		}
	}
	models, err := parser.ParseFile(token.NewFileSet(), "internal/modules/"+pkg+"/internal/db/models.go", nil, 0)
	if err != nil {
		return nil, err
	}
	ast.Inspect(models, func(n ast.Node) bool {
		if f, ok := n.(*ast.Field); ok && len(f.Names) == 1 {
			code.columns[f.Names[0].Name] = true
		}
		return true
	})
	return code, nil
}

// recordType is what Get of the service returns.
func (c *moduleCode) recordType() string {
	get := c.methods["Get"]
	if get == nil || get.Type.Results == nil || c.structs[typeText(get.Type.Results.List[0].Type)] == nil {
		return ""
	}
	return typeText(get.Type.Results.List[0].Type)
}

// isOfUser reports whether Get of the service asks for the user to whom a record belongs.
func (c *moduleCode) isOfUser() bool {
	get := c.methods["Get"]
	return get != nil && slices.ContainsFunc(get.Type.Params.List, func(p *ast.Field) bool {
		return slices.ContainsFunc(p.Names, func(name *ast.Ident) bool { return name.Name == "userID" })
	})
}

// codeField is a field of a type of the API. isGiven says that the app fills it in: see
// given.
type codeField struct {
	name, json, goType string
	tag                reflect.StructTag
	isGiven            bool
}

// isText reports whether it is a text that is never empty: one that people must type, or
// one that the app gives.
func (f codeField) isText() bool {
	return f.goType == "string" && f.tag.Get("enum") == "" && f.tag.Get("format") == "" && (f.tag.Get("minLength") != "" || f.isGiven)
}

// given are the columns that the app fills in by itself, such as the number of an
// invoice: a record has them, and the input does not.
func (c *moduleCode) given(record string) (fields []codeField) {
	input := c.fields("New" + record)
	for _, f := range c.fields(record) {
		isInput := slices.ContainsFunc(input, func(other codeField) bool { return other.json == f.json })
		if !isInput && c.columns[f.name] && !slices.Contains([]string{"id", "version", "createdAt"}, f.json) {
			f.isGiven = true
			fields = append(fields, f)
		}
	}
	return fields
}

func (c *moduleCode) fields(name string) (fields []codeField) {
	if c.structs[name] == nil {
		return nil
	}
	for _, f := range c.structs[name].Fields.List {
		if f.Tag == nil || len(f.Names) != 1 {
			continue
		}
		text, _ := strconv.Unquote(f.Tag.Value)
		tag := reflect.StructTag(text)
		json, _, _ := strings.Cut(tag.Get("json"), ",")
		fields = append(fields, codeField{f.Names[0].Name, json, typeText(f.Type), tag, false})
	}
	return fields
}

func typeText(e ast.Expr) string {
	var out strings.Builder
	_ = format.Node(&out, token.NewFileSet(), e)
	return out.String()
}

// services are the lines of addModules that make a service, by package.
type services map[string]madeService

type madeService struct {
	name string // of the variable
	args []string
}

// newServices looks for lines such as this one: customerService :=
// customers.NewService(p.pool, p.jobs)
func newServices(addModules *ast.FuncDecl) services {
	made := services{}
	for _, statement := range addModules.Body.List {
		assign, ok := statement.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			continue
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok {
			continue
		}
		if pkg, isNew := strings.CutSuffix(typeText(call.Fun), ".NewService"); isNew {
			service := madeService{name: typeText(assign.Lhs[0])}
			for _, arg := range call.Args {
				service.args = append(service.args, typeText(arg))
			}
			made[pkg] = service
		}
	}
	return made
}

// parseApp returns what app.go imports, and its function addModules. Their positions
// are offsets in the file, counted from 1.
func parseApp(app []byte) ([]*ast.ImportSpec, *ast.FuncDecl, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "", app, 0)
	if err != nil {
		return nil, nil, err
	}
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == "addModules" && f.Body != nil {
			return file.Imports, f, nil
		}
	}
	return nil, nil, errors.New("there is no function addModules to connect modules in")
}

// forTests returns the call that makes a service which is only asked for names, and
// the modules that it needs.
func (s services) forTests(pkg string) (call string, imports []string, err error) {
	imports = []string{pkg}
	var args []string
	for _, arg := range s[pkg].args {
		of := ""
		for other, made := range s {
			if made.name == arg && other != pkg {
				of = other
			}
		}
		switch {
		case arg == "p.pool":
			args = append(args, "pool")
		case of != "":
			inner, more, err := s.forTests(of)
			if err != nil {
				return "", nil, err
			}
			args, imports = append(args, inner), append(imports, more...)
		case slices.Contains([]string{"p.jobs", "p.sender", "p.cache", "p.log"}, arg):
			args = append(args, "nil")
		default:
			return "", nil, fmt.Errorf("its NewService takes %s, which this command cannot give it in the tests", arg)
		}
	}
	return pkg + ".NewService(" + strings.Join(args, ", ") + ")", imports, nil
}

// referenced returns the table to which a column such as customer_id refers.
func referenced(column string) (string, error) {
	reference := regexp.MustCompile(`(?i)\b` + column + `(?:\s+uuid[^,;]*|\)\s*)REFERENCES\s+(\w+)`)
	files, err := filepath.Glob("db/migrations/*.sql")
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		if found := reference.FindSubmatch(content); found != nil {
			return string(found[1]), nil
		}
	}
	return "", errors.Join(err, fmt.Errorf("no migration says to which table %s refers", column))
}

const (
	appFile = "cmd/app/app.go"
	webApp  = "web/src/App.tsx"
	webNav  = "web/src/nav.ts"
)

// edits are the changes of files that are there. They are found by their usual lines,
// and it is an error if those are gone.
func (m *module) edits() (edits []change, err error) {
	edit := func(file string, how func(string) (string, error)) error {
		old, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		want, err := how(string(old))
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if want != string(old) {
			edits = append(edits, change{file, old, []byte(want)})
		}
		return nil
	}
	app := m.connect
	routes := func(s string) (string, error) {
		s, err := insertBefore(s, `(?m)^\s*<Route\b[^>]*(\spath="/dev/|\sdefault\b)`, `<Route default component={NotFoundPage} />`,
			fmt.Sprintf("<Route path=\"/%s\" component={%sPage} />\n<Route path=\"/%s/:id\" component={%sPage} />\n", m.Path, m.Types, m.Path, m.Type))
		if err != nil {
			return "", err
		}
		return insertAfter(s, `(?m)^import .* from "\./pages/\w+";\n`, `import { NotFoundPage } from "./pages/NotFoundPage";`,
			fmt.Sprintf("import { %sPage } from \"./pages/%sPage\";\nimport { %sPage } from \"./pages/%sPage\";\n", m.Type, m.Type, m.Types, m.Types))
	}
	nav := func(s string) (string, error) {
		return insertBefore(s, `(?m)^\s*\.\.\.\(import\.meta\.env\.DEV|^\];`, `];`,
			fmt.Sprintf("  { href: \"/%s\", label: \"%s\", icon: %q },\n", m.Path, m.Title, m.Icon))
	}
	if err := errors.Join(edit(appFile, app), edit(webApp, routes), edit(webNav, nav)); err != nil {
		return nil, err
	}
	if isFile(seedFile) {
		samples, err := newFile{seedFile, "seed.sql", m}.render()
		if err := errors.Join(err, edit(seedFile, func(s string) (string, error) { return s + string(samples), nil })); err != nil {
			return nil, err
		}
	}
	if m.Parent != nil && isFile(m.Parent.page()) {
		err = edit(m.Parent.page(), m.linkFrom)
	}
	if p := m.Parent; p != nil && !p.hasNames {
		err = errors.Join(err,
			edit("internal/modules/"+p.Package+"/queries.sql", func(s string) (string, error) { return s + p.namesQuery(), nil }),
			edit("internal/modules/"+p.Package+"/service.go", func(s string) (string, error) { return s + p.namesMethod(), nil }))
	}
	return edits, err
}

// page is what shows one record of the parent.
func (p *parent) page() string {
	return "web/src/features/" + p.Path + "/" + p.Type + "Details.tsx"
}

// linkFrom adds a link to the records that belong to the parent, above the day on which
// it was added. A page that has no such line stays as it is.
func (m *module) linkFrom(s string) (string, error) {
	at := regexp.MustCompile(`(?m)^\s*\{ label: "Added", value: <Time value=\{(\w+)\.createdAt\} />`).FindStringSubmatchIndex(s)
	if at == nil {
		return s, nil
	}
	record := s[at[2]:at[3]]
	label := m.Title
	if strings.Contains(s, fmt.Sprintf("label: %q", label)) { // customers have a text of this name
		label += " of this " + m.Parent.One
	}
	return s[:at[0]] + fmt.Sprintf(`{ label: %q, value: <a href={`+"`/%s?%s=${%s.id}`"+`} class="underline decoration-line-strong underline-offset-2 hover:decoration-current">%s of this %s</a> },
`, label, m.Path, m.Parent.JSON, record, m.Title, m.Parent.One) + s[at[0]:], nil
}

func (m *module) isLinked(edits []change) bool {
	return slices.ContainsFunc(edits, func(e change) bool { return e.path == m.Parent.page() })
}

// connect adds the module to the end of addModules, and its import to the others.
func (m *module) connect(s string) (string, error) {
	imports, addModules, err := parseApp([]byte(s))
	if err != nil {
		return "", err
	}
	service, name := m.Var+"Service", ""
	if m.Parent != nil {
		name = ", " + m.Parent.service
	}
	i := slices.IndexFunc(imports, func(i *ast.ImportSpec) bool { return strings.Contains(i.Path.Value, "/internal/") })
	if i < 0 {
		return "", errors.New("it imports nothing of internal/, so it is not clear where the module belongs")
	}
	start, end := int(imports[i].Pos())-1, int(addModules.Body.Rbrace)-1
	s = s[:start] + fmt.Sprintf("%q\n\t", "example.com/app/internal/modules/"+m.Package) + s[start:end] +
		fmt.Sprintf("\n\t%s := %s.NewService(p.pool%s)\n\t%s.RegisterHTTP(api, %s)\n", service, m.Package, name, m.Package, service) + s[end:]
	code, err := format.Source([]byte(s)) // also sorts the imports
	return string(code), err
}

// namesQuery and namesMethod are for a parent that nothing belonged to so far. They have
// a name of each record, for a list of what belongs to them.
func (p *parent) namesQuery() string {
	column, ofUser := strings.Join(words(p.LabelJSON), "_"), ""
	if p.OfUser {
		ofUser = " AND user_id = @user_id"
	}
	return fmt.Sprintf(`
-- name: List%sNames :many
SELECT id, %s FROM %s WHERE id = ANY(@ids::uuid[])%s;
`, p.Type, column, p.Table, ofUser)
}

func (p *parent) namesMethod() string {
	unknown, user, arguments := "An unknown one", "", "ids"
	if p.OfUser {
		unknown, user, arguments = "One of somebody else", "userID uuid.UUID, ", "db.List"+p.Type+"NamesParams{Ids: ids, UserID: userID}"
	}
	return fmt.Sprintf(`
// Names returns the names of the %s with these IDs, for lists of what belongs to
// them. %s has none.
func (s *Service) Names(ctx context.Context, %sids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := db.New(s.pool).List%sNames(ctx, %s)
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.%s
	}
	return names, err
}
`, p.Plural, unknown, user, p.Type, arguments, p.labelGo)
}

// insertAfter inserts after the last line of this kind.
func insertAfter(s, line, example, text string) (string, error) {
	all := regexp.MustCompile(line).FindAllStringIndex(s, -1)
	if len(all) == 0 {
		return "", fmt.Errorf("the module belongs after a line such as this one, and there is none: %s", example)
	}
	at := all[len(all)-1][1]
	return s[:at] + text + s[at:], nil
}

func insertBefore(s, line, example, text string) (string, error) {
	at := regexp.MustCompile(line).FindStringIndex(s)
	if at == nil {
		return "", fmt.Errorf("the module belongs before a line such as this one, and there is none: %s", example)
	}
	return s[:at[0]] + text + s[at[0]:], nil
}
