package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/google/uuid"
)

// The templates of null make module. They are the example, customers, with other
// names and fields: whoever improves a pattern there improves it here too.
//
//go:embed module
var moduleTemplates embed.FS

// moduleExample is in the help, and in the errors about how to call it.
const moduleExample = `null make module projects --owner everyone --belongs-to customers \
    --fields "title:string status:open|done due:date? total:money"`

// ownerChoices is the answer without --owner. Anyone can sign up, so a guess here would
// show somebody's data to the world, or hide it from their colleagues.
const ownerChoices = `say who may see and change %s, with --owner:
  user       only the user who made one; for everybody else it does not exist
  everyone   everybody who signs in, and anyone can sign up
so run one of these:
  %s --owner user
  %[2]s --owner everyone`

// module is what the templates know. A name is there in each spelling: order lines
// are the table order_lines, the package orderlines and the type OrderLine.
type module struct {
	Package, Table, Path string
	Plural, Title, Types string // order lines, Order lines, OrderLines
	One, OnePath, Code   string // order line, order-line, order_line
	Type, Var            string // OrderLine, orderLine
	Row                  string // the type of a row, as sqlc calls it
	Fields               []field
	Label                field // what a record is called in lists: the first string
	Parent               *parent
	OfUser               bool // each record belongs to the user who made it
	Icon                 string
}

// makeModule writes a module through every layer. It tries everything in a copy of
// the project, so that a failure leaves nothing behind.
func makeModule(ctx context.Context, t *tool, args []string) error {
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	fields := flags.String("fields", "", "")
	singular := flags.String("singular", "", "")
	belongsTo := flags.String("belongs-to", "", "")
	owner := flags.String("owner", "", "")
	icon := flags.String("icon", "package", "")
	dryRun := flags.Bool("dry-run", false, "")
	name, all := "", args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%w, see: null make module --help", err)
	}
	if name == "" || *fields == "" || flags.NArg() > 0 {
		return errors.New("give one name in the plural, and the fields in quotes, such as:\n  " + moduleExample)
	}
	var above *parent
	if *belongsTo != "" {
		var err error
		if above, err = findParent(*belongsTo); err != nil {
			return err
		}
	}
	m, err := newModule(name, *singular, *fields, above)
	if err != nil {
		return err
	}
	if m.Parent != nil {
		if slices.ContainsFunc(m.Fields, func(f field) bool { return f.JSON == m.Parent.JSON || f.JSON == m.Parent.NameJSON }) {
			return fmt.Errorf("--belongs-to makes the fields %s and %s itself: leave them out of --fields", m.Parent.JSON, m.Parent.NameJSON)
		}
	}
	switch *owner {
	case "":
		return fmt.Errorf(ownerChoices, m.Plural, "null make module "+quoted(all))
	case "user", "everyone":
		m.OfUser = *owner == "user"
	default:
		return fmt.Errorf("--owner %q does not work: it is user or everyone", *owner)
	}
	if m.OfUser && slices.Contains(m.Columns(), "user_id") {
		return errors.New("--owner user makes the column user_id itself: leave it out of --fields")
	}
	if m.Parent != nil && m.Parent.OfUser && !m.OfUser {
		return fmt.Errorf("each of the %s belongs to a user, so what belongs to one does too, or everybody would see whose it is: use --owner user", m.Parent.Plural)
	}
	m.Icon = *icon
	if err := checkIcon(m.Icon); err != nil {
		return err
	}
	files := m.files()
	for _, p := range m.newPaths(files) {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("%s is there already, and this command overwrites nothing", p)
		}
	}
	edits, err := m.edits()
	if err != nil {
		return err
	}

	if !*dryRun {
		if err := nodeModules(); err != nil {
			return err
		}
		done := during(t.out, "writing and compiling it in a copy of the project")
		changes, err := m.try(ctx, files, edits)
		done()
		if err != nil {
			return fmt.Errorf("%w\nNothing was changed. If the errors are in new files, a name probably means something else\nthere already: try another name for the field or the module, or another --singular", err)
		}
		if err := writeAll(changes); err != nil {
			return err
		}
	}
	for _, f := range files {
		fmt.Fprintln(t.out, paint(t.out, green, "new     "), f.path)
	}
	edited := ""
	for _, e := range edits {
		fmt.Fprintln(t.out, paint(t.out, amber, "changed "), e.path)
		edited += " " + e.path
	}
	fmt.Fprintf(t.out, "\nOne of them is %s %s. If that is wrong, use --singular.\n", article(m.One), m.One)
	if *dryRun {
		fmt.Fprintln(t.out, "Nothing was written. null gen will also change the generated files.")
		return nil
	}
	fmt.Fprintln(t.out, "To take it back, if you had committed before:")
	for _, command := range []string{"git restore" + edited, "rm -r " + strings.Join(m.newPaths(files), " "), "null gen"} {
		fmt.Fprintln(t.out, " ", paint(t.out, cyan, command))
	}
	if isFile(seedFile) {
		fmt.Fprintf(t.out, "Its samples are at the end of %s: make them yours, and add them with: %s\n", seedFile, paint(t.out, cyan, "null db seed"))
	}
	if m.Parent != nil && !m.isLinked(edits) {
		fmt.Fprintf(t.out, "The page of %s has no usual list of details, so link to /%s?%s=… there yourself.\n",
			article(m.Parent.One)+" "+m.Parent.One, m.Path, m.Parent.JSON)
	}
	if m.OfUser {
		fmt.Fprintf(t.out, "Who deletes their account also deletes their %s: say so in web/src/lib/texts.ts.\n", m.Plural)
	}
	if m.OfUser && m.Parent != nil && !m.Parent.OfUser {
		fmt.Fprintf(t.out, "All users share the %s. Whoever tries to delete one that has %s learns that it has some,\nbut not whose.\n", m.Parent.Plural, m.Plural)
	}
	fmt.Fprintf(t.out, "Next: null check, and look at /%s while null dev runs. Then write its rules, in\n%s, each with a test.\n", m.Path, files[0].path)
	return nil
}

// quoted are the arguments as somebody types them.
func quoted(args []string) string {
	typed := slices.Clone(args)
	for i, arg := range typed {
		if strings.ContainsAny(arg, " |?*") {
			typed[i] = `"` + arg + `"`
		}
	}
	return strings.Join(typed, " ")
}

var moduleName = regexp.MustCompile(`^[a-z][a-z0-9]*([_-][a-z0-9]+)*$`)

// newModule makes every spelling of the name, and refuses what would not compile or what
// Postgres would not take. To say so here is clearer than the errors that would follow.
func newModule(name, singular, fields string, above *parent) (*module, error) {
	if !moduleName.MatchString(name) || len(name) > 40 {
		return nil, fmt.Errorf("the name %q does not work: use lower-case letters, digits and single -, such as projects or order-lines", name)
	}
	many := words(name)
	one := slices.Clone(many)
	if singular != "" {
		if !moduleName.MatchString(singular) || len(singular) > 40 {
			return nil, fmt.Errorf("--singular %q does not work: use lower-case letters, digits and single -, such as project", singular)
		}
		one = words(singular)
	} else if one[len(one)-1] = singularOf(many[len(many)-1]); one[len(one)-1] == "" {
		return nil, fmt.Errorf("%s is not the plural of a word that this command knows: use the plural, or add --singular", name)
	}
	m := &module{
		Package: strings.Join(many, ""), Table: strings.Join(many, "_"), Path: strings.Join(many, "-"),
		Plural: strings.Join(many, " "), Title: sentence(many), Types: pascal(many),
		One: strings.Join(one, " "), OnePath: strings.Join(one, "-"), Code: strings.Join(one, "_"),
		Type: pascal(one), Var: camel(one), Parent: above,
	}
	if m.Type == m.Types {
		return nil, fmt.Errorf("%s would be the name of one and of many: give another one with --singular", name)
	}
	for _, word := range []string{m.Package, m.Table, m.Var} {
		if isReserved(word) || word == m.Table && slices.Contains(reservedInSQL, word) || slices.Contains(takenPackages, word) {
			return nil, fmt.Errorf("%s cannot be used as a name here, because Go, SQL, TypeScript or a package of the project uses it", word)
		}
	}
	var err error
	if m.Fields, err = parseFields(m.Package, fields); err != nil {
		return nil, err
	}
	types := []string{m.Type}
	for _, f := range m.ChoiceFields() {
		types = append(types, f.Go)
	}
	for i, name := range types {
		if slices.Contains(takenTypes, name) || slices.Contains(types[:i], name) {
			return nil, fmt.Errorf("%s cannot be the name of a type here, because the code of a module has one: use another name, or --singular", name)
		}
	}
	for _, column := range m.Columns() {
		// Postgres would shorten it, and the code would not know the name in the error.
		if constraint := m.Table + "_" + column + "_check"; len(constraint) > maxNameInPostgres {
			return nil, fmt.Errorf("%s and %s together are too long: Postgres allows %d characters for the name %s, so choose a shorter name for one of them",
				m.Table, column, maxNameInPostgres, constraint)
		}
	}
	i := slices.IndexFunc(m.Fields, func(f field) bool { return f.Kind == "string" })
	if i < 0 {
		return nil, errors.New("one field must be a string that is not optional: it names the record in lists and links")
	}
	m.Fields[i].names = m.Fields[i].replacer(m.Package, "One") // by which the web tests find it
	m.Label = m.Fields[i]
	return m, nil
}

// maxNameInPostgres is in bytes. Postgres cuts off the rest without an error.
const maxNameInPostgres = 63

// takenTypes are those that the code of a module declares or imports.
var takenTypes = strings.Fields(`Badge Button Checkbox Confirmer Date Details DetailPage Error Field Form FormDialog Input Link
	ListPage Map Promise Request Response SearchPicker Select Service Set String Textarea Time Toaster Values`)

// takenPackages are what the code of a module imports, and its own names.
var takenPackages = strings.Fields(`apperr cmp context data db day errors http httpx huma id jobs list pgx pgxpool
	platformdb search settings text time uuid values`)

// irregular has "" for words that are the same for one and for many. They need
// --singular.
var irregular = map[string]string{"people": "person", "children": "child", "men": "man", "women": "woman", "statuses": "status", "movies": "movie", "news": "", "series": "",
	"shelves": "shelf", "knives": "knife", "leaves": "leaf", "halves": "half", "potatoes": "potato", "heroes": "hero"}

// singularOf returns "" for what does not look like a plural.
func singularOf(word string) string {
	if one, ok := irregular[word]; ok {
		return one
	}
	if len(word) > 4 && strings.HasSuffix(word, "ies") {
		return strings.TrimSuffix(word, "ies") + "y"
	}
	if strings.HasSuffix(word, "us") || strings.HasSuffix(word, "is") {
		return "" // such as status
	}
	for _, end := range []string{"sses", "xes", "ches", "shes", "zes"} {
		if strings.HasSuffix(word, end) {
			return strings.TrimSuffix(word, "es")
		}
	}
	if one, ok := strings.CutSuffix(word, "s"); ok && one != "" && !strings.HasSuffix(one, "s") {
		return one
	}
	return ""
}

// pluralOf is right for most words.
func pluralOf(word string) string {
	for _, end := range []string{"s", "x", "z", "ch", "sh"} {
		if strings.HasSuffix(word, end) {
			return word + "es"
		}
	}
	if one, ok := strings.CutSuffix(word, "y"); ok && !strings.ContainsAny(word[max(0, len(one)-1):len(one)], "aeiou") {
		return one + "ies"
	}
	return word + "s"
}

const iconFile = "web/src/ui/icons.tsx"

// checkIcon reads the names from the code, so that it can list those there are.
func checkIcon(name string) error {
	code, err := os.ReadFile(iconFile)
	if err != nil {
		return err
	}
	var names []string
	for _, found := range regexp.MustCompile(`(?m)^  "?([a-z][a-z0-9-]*)"?: `).FindAllSubmatch(code, -1) {
		names = append(names, string(found[1]))
	}
	if !slices.Contains(names, name) {
		return fmt.Errorf("there is no icon %q in %s, whose first lines say how to add one. Choose with --icon among: %s", name, iconFile, strings.Join(names, ", "))
	}
	return nil
}

// article is right for most words.
func article(word string) string {
	if strings.ContainsRune("aeio", rune(word[0])) {
		return "an"
	}
	return "a"
}

// newFile is a file of the module, and the template it is made of.
type newFile struct {
	path, template string
	data           any
}

func (m *module) files() (files []newFile) {
	code := "internal/modules/" + m.Package + "/"
	web := "web/src/features/" + m.Path + "/" + m.Type
	files = []newFile{
		{code + "service.go", "service.go", m},
		{code + m.Package + ".go", "types.go", m},
		{code + "http.go", "http.go", m},
		{code + "queries.sql", "queries.sql", m},
		{code + m.Package + "_test.go", "module_test.go", m},
		{code + "service_test.go", "service_test.go", m},
		{code + "http_test.go", "http_test.go", m},
		{web + "List.tsx", "List.tsx", m},
		{web + "List.test.tsx", "List.test.tsx", m},
		{web + "Form.tsx", "Form.tsx", m},
		{web + "Form.test.tsx", "Form.test.tsx", m},
		{web + "Details.tsx", "Details.tsx", m},
		{web + "Details.test.tsx", "Details.test.tsx", m},
		{path.Dir(web) + "/useDelete" + m.Type + ".ts", "useDelete.ts", m},
		{"web/src/pages/" + m.Types + "Page.tsx", "PluralPage.tsx", m},
		{"web/src/pages/" + m.Type + "Page.tsx", "Page.tsx", m},
	}
	for _, f := range m.ChoiceFields() {
		files = append(files, newFile{path.Dir(web) + "/" + f.Go + "Badge.tsx", "Badge.tsx", struct {
			Module *module
			Field  field
		}{m, f}})
	}
	// Last, because null dev applies it as soon as it is there.
	return append(files, newFile{nextMigration(m.Table), "migration.sql", m})
}

// newPaths are the folders of the module, and its files elsewhere.
func (m *module) newPaths(files []newFile) []string {
	paths := []string{"internal/modules/" + m.Package, "web/src/features/" + m.Path}
	for _, f := range files {
		if !strings.HasPrefix(f.path, paths[0]+"/") && !strings.HasPrefix(f.path, paths[1]+"/") {
			paths = append(paths, f.path)
		}
	}
	return paths
}

// render fills in the template. Its marks are [[ ]], because {{ }} is common in the code
// of the web app.
func (f newFile) render() ([]byte, error) {
	name := f.template + ".tmpl"
	functions := template.FuncMap{"join": strings.Join, "newID": uuid.NewString, "a": func(word string) string { return article(word) + " " + word }}
	parsed, err := template.New(name).Delims("[[", "]]").Funcs(functions).ParseFS(moduleTemplates, "module/"+name)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := parsed.Execute(&out, f.data); err != nil {
		return nil, err
	}
	if path.Ext(f.path) != ".go" {
		return out.Bytes(), nil
	}
	code, err := format.Source(out.Bytes())
	if err != nil {
		return nil, fmt.Errorf("%s: %w\n%s", f.path, err, out.Bytes())
	}
	return code, nil
}

// change is a file of the project before and after.
type change struct {
	path      string
	old, want []byte // old is nil if there is none
}

// try makes the module in a copy of the project, generates what follows from it, and
// compiles everything. It returns what has to change in the project.
func (m *module) try(ctx context.Context, files []newFile, edits []change) (changes []change, err error) {
	project, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	copied, err := os.MkdirTemp("", "module-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(copied)
	if err := copyProject(project, copied); err != nil {
		return nil, err
	}
	// As all commands, gen works in the current folder.
	if err := os.Chdir(copied); err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.Chdir(project)) }()

	write := func(f newFile) error {
		content, err := f.render()
		if err != nil {
			return err
		}
		return writeFile(f.path, content)
	}
	for _, e := range edits {
		if err := writeFile(e.path, e.want); err != nil {
			return nil, err
		}
	}
	for _, f := range files {
		if path.Ext(f.path) == ".sql" {
			if err := write(f); err != nil {
				return nil, err
			}
		}
	}
	if m.Row, err = rowType(ctx, m); err != nil {
		return nil, err
	}
	for _, f := range files {
		if err := write(f); err != nil {
			return nil, err
		}
	}
	if err := gen(ctx, &tool{out: io.Discard, err: io.Discard}, nil); err != nil {
		return nil, err
	}

	var web []string // to format
	for _, f := range files {
		if inWeb, ok := strings.CutPrefix(f.path, "web/"); ok {
			web = append(web, inWeb)
		}
	}
	for _, e := range edits {
		if inWeb, ok := strings.CutPrefix(e.path, "web/"); ok {
			web = append(web, inWeb)
		}
	}
	for _, command := range [][]string{
		append([]string{"web", "node_modules/.bin/prettier", "--write"}, web...),
		{"web", "node_modules/.bin/tsc", "--noEmit"},
		{"", "go", "vet", "./cmd/app", "./internal/modules/" + m.Package},
	} {
		if _, err := output(ctx, command[0], command[1:]...); err != nil {
			return nil, err
		}
	}

	for _, kind := range generatedKinds {
		differences, err := compare(project, copied, kind)
		if err != nil {
			return nil, err
		}
		for _, d := range differences {
			if d.want == nil {
				continue // was there before, and is for null gen to remove
			}
			old, err := os.ReadFile(filepath.Join(project, d.file))
			if err != nil && !d.missing {
				return nil, err
			}
			changes = append(changes, change{d.file, old, d.want})
		}
	}
	for _, e := range edits {
		if e.want, err = os.ReadFile(e.path); err != nil {
			return nil, err
		}
		changes = append(changes, e)
	}
	for _, f := range files {
		want, err := os.ReadFile(f.path)
		if err != nil {
			return nil, err
		}
		changes = append(changes, change{f.path, nil, want})
	}
	return changes, ctx.Err()
}

// rowType asks sqlc how it calls a row of the table, because its singular of a word
// may be another one.
func rowType(ctx context.Context, m *module) (string, error) {
	fresh, err := os.MkdirTemp("", "row-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(fresh)
	if err := makeDatabaseCode(ctx, fresh); err != nil {
		return "", err
	}
	models, err := os.ReadFile(filepath.Join(fresh, "internal/modules", m.Package, "internal/db/models.go"))
	if err != nil {
		return "", err
	}
	found := regexp.MustCompile(`(?m)^type (\w+) struct`).FindSubmatch(models)
	if found == nil {
		return "", errors.New("sqlc made no type for a row of " + m.Table)
	}
	return string(found[1]), nil
}

// copyProject copies what is needed to generate and compile, without secrets. The
// packages of the web app are only linked.
func copyProject(from, to string) error {
	err := walkProject(from, func(file string, entry os.DirEntry) error {
		if !entry.Type().IsRegular() || strings.HasPrefix(path.Base(file), ".env") {
			return nil
		}
		content, err := os.ReadFile(filepath.Join(from, file))
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(to, file), content)
	})
	return errors.Join(err,
		writeFile(filepath.Join(to, "web/dist/.gitkeep"), nil), // the app embeds this folder
		os.Symlink(filepath.Join(from, "web/node_modules"), filepath.Join(to, "web/node_modules")))
}

// writeAll makes all changes or none. A file that somebody changed in the meantime,
// or a new one that is there by now, is a failure.
func writeAll(changes []change) (err error) {
	done := 0
	defer func() {
		if err == nil {
			return
		}
		for _, c := range changes[:done] {
			if c.old == nil {
				err = errors.Join(err, os.Remove(c.path))
				for dir := filepath.Dir(c.path); os.Remove(dir) == nil; dir = filepath.Dir(dir) {
					// removes the folders made for it, and none that holds something
				}
			} else {
				err = errors.Join(err, writeFile(c.path, c.old))
			}
		}
	}()
	for _, c := range changes {
		if c.old == nil {
			err = createFile(c.path, c.want, 0o644)
		} else {
			var now []byte
			if now, err = os.ReadFile(c.path); err == nil && !bytes.Equal(now, c.old) {
				err = fmt.Errorf("%s was changed in the meantime: try again", c.path)
			}
			if err == nil {
				err = writeFile(c.path, c.want)
			}
		}
		if err != nil {
			return err
		}
		done++
	}
	return nil
}

// What the templates ask of a module.

// only returns the fields that pass.
func only(fields []field, pass func(field) bool) (found []field) {
	for _, f := range fields {
		if pass(f) {
			found = append(found, f)
		}
	}
	return found
}

func isChoice(f field) bool { return f.Choices != nil }

// The next ones are the fields of which something is special: they are a choice, their
// input is checked, the API refuses some values by itself, or the form holds them as
// another type than the API.
func (m *module) ChoiceFields() []field { return only(m.Fields, isChoice) }
func (m *module) Cleaned() []field {
	return only(m.Fields, func(f field) bool { return f.clean != "" })
}
func (m *module) Refused() []field {
	return only(m.Fields, func(f field) bool { return f.badJSON != "" })
}
func (m *module) Converted() []field {
	return only(m.Fields, func(f field) bool { return f.formType != "" })
}
func (m *module) Converts() bool { return m.Parent != nil || len(m.Converted()) > 0 }

// Uses reports whether there is a field of this kind, optional or not.
func (m *module) Uses(kind string) bool { return uses(m.Fields, kind) }

func uses(fields []field, kind string) bool {
	return slices.ContainsFunc(fields, func(f field) bool { return strings.TrimSuffix(f.Kind, "?") == kind })
}

// Searched are the short texts.
func (m *module) Searched() []field {
	return only(m.Fields, func(f field) bool {
		kind := strings.TrimSuffix(f.Kind, "?")
		return kind == "string" || kind == "email"
	})
}

func (m *module) SearchedNames() string {
	var names []string
	for _, f := range m.Searched() {
		names = append(names, strings.ToLower(f.Label))
	}
	return strings.Join(names, " or ")
}

// Columns are those that people fill in.
func (m *module) Columns() (columns []string) {
	if m.Parent != nil {
		columns = append(columns, m.Parent.Column)
	}
	for _, f := range m.Fields {
		columns = append(columns, f.Column)
	}
	return columns
}

// Inserted are the columns of a new record that have no default.
func (m *module) Inserted() []string {
	if m.OfUser {
		return append([]string{"user_id"}, m.Columns()...)
	}
	return m.Columns()
}

// IsSingle says that sqlc takes the one value of a new record as it is, not in a struct.
func (m *module) IsSingle() bool { return len(m.Inserted()) == 1 }

// Gos are Columns in Go.
func (m *module) Gos() (names []string) {
	if m.Parent != nil {
		names = append(names, m.Parent.Go)
	}
	for _, f := range m.Fields {
		names = append(names, f.Go)
	}
	return names
}

// Emptied are those that may be empty.
func (m *module) Emptied() []field {
	return only(m.Fields, func(f field) bool { return f.empty != "" })
}

// SearchedToo are the searched ones after the label.
func (m *module) SearchedToo() []field {
	return only(m.Searched(), func(f field) bool { return f.JSON != m.Label.JSON })
}

// Longest are the fields with the longest texts.
func (m *module) Longest() []field {
	return only(m.Fields, func(f field) bool { return f.Kind == "text" || f.Kind == "text?" })
}

// Samples are numbered from 0. The last one lacks what may be empty.
func (m *module) Samples() []int { return []int{0, 1, 2} }

func (m *module) LabelSample(n int) string { return "'" + ordinals[n] + " " + m.One + "'" }

func (m *module) LabelLocal() string { return m.Label.Local() }

// TestImports are the modules that the tests need: this one, and those that its parent
// is made of.
func (m *module) TestImports() []string {
	packages := []string{m.Package}
	if m.Parent != nil {
		packages = append(packages, m.Parent.imports...)
	}
	slices.Sort(packages)
	return slices.Compact(packages)
}

// Counted are the fields of which the tests make another value for each record. The
// label is not among them, because each test chooses it.
func (m *module) Counted() []field {
	return only(m.Fields, func(f field) bool { return f.each != "" && f.JSON != m.Label.JSON })
}

// Counts reports whether one of Counted needs this package.
func (m *module) Counts(with string) bool {
	return slices.ContainsFunc(m.Counted(), func(f field) bool { return strings.Contains(f.each, with+".") })
}

// RequiredColumns are those without which the tests cannot save a row in SQL.
func (m *module) RequiredColumns() (columns []string) {
	if m.Parent != nil {
		columns = append(columns, m.Parent.Column)
	}
	for _, f := range only(m.Fields, field.IsRequired) {
		columns = append(columns, f.Column)
	}
	if m.OfUser {
		columns = append(columns, "user_id")
	}
	return columns
}

// RequiredSQL are the values of RequiredColumns for the row n.
func (m *module) RequiredSQL() string {
	var values []string
	if m.Parent != nil {
		values = append(values, "$2")
	}
	for _, f := range only(m.Fields, field.IsRequired) {
		values = append(values, or(f.sqlEach, f.sqlOne))
	}
	if m.OfUser && m.Parent != nil {
		values = append(values, "$3")
	} else if m.OfUser {
		values = append(values, "$2")
	}
	return strings.Join(values, ", ")
}

// maxColumns keeps a list readable: the page of the record has the rest.
const maxColumns = 4

// Shown are the fields in the list, after the label and the parent: every choice, and
// as long as there is room amounts, then days, then others.
func (m *module) Shown() []field {
	room := maxColumns - len(m.ChoiceFields())
	if m.Parent != nil {
		room--
	}
	var chosen []string
	choose := func(pass func(kind string) bool) {
		for _, f := range m.Fields {
			if room > 0 && !isChoice(f) && f.JSON != m.Label.JSON && !slices.Contains(chosen, f.JSON) && pass(strings.TrimSuffix(f.Kind, "?")) {
				chosen = append(chosen, f.JSON)
				room--
			}
		}
	}
	choose(func(kind string) bool { return kind == "money" })
	choose(func(kind string) bool { return kind == "date" })
	choose(func(kind string) bool { return kind != "text" })
	return only(m.Fields, func(f field) bool { return isChoice(f) || slices.Contains(chosen, f.JSON) })
}

func (m *module) ShowsDays() bool { return uses(m.Details(), "date") }

// ListsMoney reports whether the list shows an amount, in a column or on a phone.
func (m *module) ListsMoney() bool {
	return uses(m.Shown(), "money") || strings.Contains(strings.Join(m.Secondary(), " "), "formatMoney")
}

// maxSecondary is how many facts fit below the name on a phone, on one line or two.
const maxSecondary = 3

// fact is one part of the line below the label on a phone. The field is empty for the
// name of the parent.
type fact struct{ field, show string }

// facts are what a phone shows below the label, where there is no room for columns: the
// first choice, day, amount and yes or no, then what the record belongs to, and another
// text. They need not be among the columns.
func (m *module) facts() (facts []fact) {
	add := func(field, show string) {
		if len(facts) < maxSecondary {
			facts = append(facts, fact{field, show})
		}
	}
	first := func(show func(f field) string, kinds ...string) {
		for _, f := range m.Fields {
			if f.JSON != m.Label.JSON && slices.Contains(kinds, strings.TrimSuffix(f.Kind, "?")) {
				add(f.JSON, show(f))
				return
			}
		}
	}
	if choices := m.ChoiceFields(); len(choices) > 0 {
		add(choices[0].JSON, choices[0].Cell(m.Var))
	}
	// Without a heading, "–" would say nothing, and neither would "No".
	filled := func(f field) string {
		if !f.IsOptional() {
			return f.Cell(m.Var)
		}
		return m.Var + "." + f.JSON + " !== null && " + f.Cell(m.Var)
	}
	first(filled, "date")
	first(filled, "money")
	first(func(f field) string { return fmt.Sprintf("%s.%s && %q", m.Var, f.JSON, f.Label) }, "bool")
	if m.Parent != nil {
		add("", m.Var+"."+m.Parent.NameJSON)
	}
	first(func(f field) string { return f.Cell(m.Var) }, "email", "string")
	return facts
}

// Secondary are the facts as expressions.
func (m *module) Secondary() (parts []string) {
	for _, f := range m.facts() {
		parts = append(parts, f.show)
	}
	return parts
}

// InColumn is the rest of the column of a field.
func (m *module) InColumn(f field) string {
	return strings.Replace(f.names.Replace(f.column), "$below", m.HideBelow(f.JSON), 1)
}

// HideBelow is where a column leaves; the one of the parent has no field. What a phone
// shows below the label has its column, if there is one, from where that line ends, or it
// would be nowhere in between. All others wait for more room, so that the label keeps enough.
func (m *module) HideBelow(field string) string {
	if slices.ContainsFunc(m.facts(), func(f fact) bool { return f.field == field }) {
		return "sm"
	}
	return "md"
}

// Note is the choice shown next to the title, and Details are the fields below it.
func (m *module) Note() *field {
	if choices := m.ChoiceFields(); len(choices) > 0 {
		return &choices[0]
	}
	return nil
}

func (m *module) Details() []field {
	return only(m.Fields, func(f field) bool {
		return f.JSON != m.Label.JSON && (m.Note() == nil || f.JSON != m.Note().JSON)
	})
}

// Removed is what useDelete takes: the ID and the name.
func (m *module) Removed() string {
	if m.Label.JSON == "name" {
		return m.Var
	}
	return fmt.Sprintf("{ id: %s.id, name: %s.%s }", m.Var, m.Var, m.Label.JSON)
}

// Values is the type of what the form holds: that of the API, or one of its own if a
// control holds something else.
func (m *module) Values() string {
	if m.Converts() {
		return "Values"
	}
	return m.Type + "Edit"
}

func (m *module) ConvertedNames() string {
	var names []string
	if m.Parent != nil {
		names = append(names, `"`+m.Parent.JSON+`"`)
	}
	for _, f := range m.Converted() {
		names = append(names, `"`+f.JSON+`"`)
	}
	return strings.Join(names, " | ")
}

// TSSample is a record for the tests of the web app.
func (m *module) TSSample(version int) string {
	values := []string{`id: "1"`}
	if m.Parent != nil {
		values = append(values, m.Parent.JSON+`: "7"`, fmt.Sprintf("%s: %q", m.Parent.NameJSON, m.Parent.Sample))
	}
	for _, f := range m.Fields {
		values = append(values, f.JSON+": "+f.TSOne())
	}
	return fmt.Sprintf(`{ %s, version: %d, createdAt: "2026-01-01T02:00:00Z" }`, strings.Join(values, ", "), version)
}

// Pad fills up the name of a column, so that their types stand below each other.
func (m *module) Pad(column string) string {
	width := len("created_at")
	for _, c := range m.Inserted() {
		width = max(width, len(c))
	}
	return fmt.Sprintf("%-*s", width, column)
}

// EnumTag, All and Lower are for the filter of a choice.
func (f field) EnumTag() string { return f.tag }
func (f field) All() string     { return "All " + pluralOf(strings.ToLower(f.Label)) }
func (f field) Lower() string   { return strings.ToLower(f.Label) }
