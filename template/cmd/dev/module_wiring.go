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
	labelGo, service       string

	// For the tests: how to make its service, and rows of it and of what it belongs to.
	New, Insert, Sample string
	Inserts             []string
	imports             []string
}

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
		return fmt.Errorf("--belongs-to %s: %s; make the module without --belongs-to, and connect it as nullstack's docs/structure.md says", name, what)
	}
	if found, err := tableExists(p.Table); err != nil || !found {
		return nil, errors.Join(err, unlike("no migration makes the table "+p.Table))
	}
	if p.Type = code.recordType(); p.Type == "" {
		return nil, unlike("its service has no method Get that returns one")
	}
	one := words(strings.ToLower(p.Type[:1]) + p.Type[1:])
	p.One, p.Label, p.Var, p.Code = strings.Join(one, " "), sentence(one), camel(one), strings.Join(one, "_")
	p.Column, p.JSON, p.Go = p.Code+"_id", p.Var+"Id", p.Type+"ID"
	p.NameJSON, p.NameGo, p.JSONGo = p.Var+"Name", p.Type+"Name", p.Var+"ID"

	for _, f := range code.fields("New" + p.Type) {
		if p.LabelJSON == "" && f.isText() {
			p.LabelJSON, p.labelGo = f.json, f.name
		}
		p.HasEmail = p.HasEmail || f.json == "email" && p.LabelJSON == "name"
	}
	if p.LabelJSON == "" {
		return nil, unlike("New" + p.Type + " has no text that could name one")
	}
	p.hasNames = code.methods["Names"] != nil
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
	services := newServices(wiring)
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
	for _, f := range code.fields("New" + p.Type) {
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
		default:
			return nil, fmt.Errorf("the field %s of New%s is a %s, which this command cannot fill in for the tests", f.name, p.Type, f.goType)
		}
		columns, values = append(columns, column), append(values, value)
	}
	p.Insert = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", p.Table, strings.Join(columns, ", "), strings.Join(values, ", "))
	return before, nil
}

// moduleCode is what the Go files of a module declare.
type moduleCode struct {
	structs map[string]*ast.StructType
	methods map[string]*ast.FuncDecl // of Service
}

func parseModule(pkg string) (*moduleCode, error) {
	files, err := filepath.Glob("internal/modules/" + pkg + "/*.go")
	if err != nil || len(files) == 0 {
		return nil, errors.Join(err, fmt.Errorf("there is no module internal/modules/%s", pkg))
	}
	code := &moduleCode{map[string]*ast.StructType{}, map[string]*ast.FuncDecl{}}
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

type codeField struct {
	name, json, goType string
	tag                reflect.StructTag
}

// isText reports whether it is a short text that people type.
func (f codeField) isText() bool {
	return f.goType == "string" && f.tag.Get("enum") == "" && f.tag.Get("format") == "" && f.tag.Get("minLength") != ""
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
		fields = append(fields, codeField{f.Names[0].Name, json, typeText(f.Type), tag})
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

var newService = regexp.MustCompile(`(?m)^\t(\w+) := (\w+)\.NewService\(([^()]*)\)$`)

func newServices(app []byte) services {
	made := services{}
	for _, found := range newService.FindAllStringSubmatch(string(app), -1) {
		made[found[2]] = madeService{found[1], strings.Split(found[3], ", ")}
	}
	return made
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

// migrationText returns the text of all migrations.
func migrationText() (string, error) {
	files, err := filepath.Glob("db/migrations/*.sql")
	if err != nil {
		return "", err
	}
	var all strings.Builder
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		all.Write(content)
	}
	return all.String(), nil
}

func tableExists(table string) (bool, error) {
	all, err := migrationText()
	return regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(IF\s+NOT\s+EXISTS\s+)?` + table + `\b`).MatchString(all), err
}

// referenced returns the table to which a column such as customer_id refers.
func referenced(column string) (string, error) {
	all, err := migrationText()
	if err != nil {
		return "", err
	}
	found := regexp.MustCompile(`(?i)\b` + column + `\s+uuid[^,;]*REFERENCES\s+(\w+)`).FindStringSubmatch(all)
	if found == nil {
		return "", fmt.Errorf("no migration says to which table %s refers", column)
	}
	return found[1], nil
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
		edits = append(edits, change{file, old, []byte(want)})
		return nil
	}
	app := func(s string) (string, error) { return m.connect(s) }
	routes := func(s string) (string, error) {
		s, err := insertBefore(s, `(?m)^\s*<Route (path="/dev/|default)`,
			fmt.Sprintf("<Route path=\"/%s\" component={%sPage} />\n<Route path=\"/%s/:id\" component={%sPage} />\n", m.Path, m.Types, m.Path, m.Type))
		if err != nil {
			return "", err
		}
		return insertAfter(s, `(?m)^import .* from "\./pages/\w+";\n`,
			fmt.Sprintf("import { %sPage } from \"./pages/%sPage\";\nimport { %sPage } from \"./pages/%sPage\";\n", m.Type, m.Type, m.Types, m.Types))
	}
	nav := func(s string) (string, error) {
		return insertBefore(s, `(?m)^\s*\.\.\.\(import\.meta\.env\.DEV|^\];`,
			fmt.Sprintf("  { href: \"/%s\", label: \"%s\", icon: \"package\" },\n", m.Path, m.Title))
	}
	if err := errors.Join(edit(appFile, app), edit(webApp, routes), edit(webNav, nav)); err != nil {
		return nil, err
	}
	if p := m.Parent; p != nil && !p.hasNames {
		err = errors.Join(
			edit("internal/modules/"+p.Package+"/queries.sql", func(s string) (string, error) { return s + p.namesQuery(), nil }),
			edit("internal/modules/"+p.Package+"/service.go", func(s string) (string, error) { return s + p.namesMethod(), nil }))
	}
	return edits, err
}

// connect adds the module to the end of addModules.
func (m *module) connect(s string) (string, error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "", s, 0)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(file.Decls, func(d ast.Decl) bool {
		f, ok := d.(*ast.FuncDecl)
		return ok && f.Name.Name == "addModules"
	})
	if i < 0 {
		return "", errors.New("there is no function addModules to connect the module in")
	}
	service, name := m.Var+"Service", ""
	if m.Parent != nil {
		name = ", " + m.Parent.service
	}
	end := files.Position(file.Decls[i].(*ast.FuncDecl).Body.Rbrace).Offset
	s = s[:end] + fmt.Sprintf("\n\t%s := %s.NewService(p.pool%s)\n\t%s.RegisterHTTP(api, %s)\n", service, m.Package, name, m.Package, service) + s[end:]
	s, err = insertBefore(s, `(?m)^\t"example\.com/app/internal/platform/`, fmt.Sprintf("\t%q\n", "example.com/app/internal/modules/"+m.Package))
	if err != nil {
		return "", err
	}
	code, err := format.Source([]byte(s)) // also sorts the imports
	return string(code), err
}

func (p *parent) namesQuery() string {
	column := strings.Join(words(p.LabelJSON), "_")
	return fmt.Sprintf(`
-- name: List%sNames :many
SELECT id, %s FROM %s WHERE id = ANY(@ids::uuid[]);
`, p.Type, column, p.Table)
}

func (p *parent) namesMethod() string {
	return fmt.Sprintf(`
// Names returns the names of the %s with these IDs, for lists of what belongs to
// them. An unknown one has none.
func (s *Service) Names(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := db.New(s.pool).List%sNames(ctx, ids)
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.%s
	}
	return names, err
}
`, p.Plural, p.Type, p.labelGo)
}

// insertAfter inserts after the last line of this kind.
func insertAfter(s, line, text string) (string, error) {
	all := regexp.MustCompile(line).FindAllStringIndex(s, -1)
	if len(all) == 0 {
		return "", fmt.Errorf("the lines after which the module belongs are gone; they look like this: %s", line)
	}
	at := all[len(all)-1][1]
	return s[:at] + text + s[at:], nil
}

func insertBefore(s, line, text string) (string, error) {
	at := regexp.MustCompile(line).FindStringIndex(s)
	if at == nil {
		return "", fmt.Errorf("the line before which the module belongs is gone; it starts like this: %s", line)
	}
	return s[:at[0]] + text + s[at[0]:], nil
}
