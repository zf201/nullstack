package main

import (
	"fmt"
	"go/token"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// fieldKind is what null make module knows of one kind of field, in every layer. In
// the texts, col, json, Go and local after a $ are the names of the field, and pkg is
// the package of the module.
type fieldKind struct {
	sql      string // of the column, after its name
	goType   string // in the API; the generated queries know that of the column
	tag      string
	optional bool   // may be left out in a new record, which stores an empty text
	clean    string // the call that checks the input; without one it is stored as it is
	fromRow  string

	control string // of the form
	blank   string // its value in an empty form
	// If the control holds something else than the API: its type, and both ways.
	formType, toForm, toAPI string
	show                    string // in the list and on the page; the record is $it
	column                  string // more about the column of the list

	// For the tests: two values in Go, in JSON, in SQL and in TypeScript, what somebody
	// types to get the first one, and what the service, the API and the table refuse.
	one, other         string
	jsonOne, jsonOther string
	sqlOne, tsOne      string
	typed              string
	badInput, badJSON  string
	badSQL             []string
}

const text200 = `strings.Repeat("š", 201)`

// fieldKinds are few on purpose: everything else is a change by hand afterwards. One
// with a ? may be missing.
var fieldKinds = map[string]fieldKind{
	"string": {
		sql: "text NOT NULL CHECK (char_length($col) BETWEEN 1 AND 200)", goType: "string", tag: `minLength:"1" maxLength:"200"`,
		clean: `text.Line("$json", in.$Go, 1, 200)`, control: `<Input {...form.field("$json")} maxLength={200} />`, column: `, muted: true, hideBelow: "md"`,
		one: `"One"`, other: `"Other"`, sqlOne: "'One'", typed: "One",
		badInput: text200, badJSON: `""`, badSQL: []string{"$col = ''", "$col = repeat('š', 201)"},
	},
	"string?": {
		sql: "text NOT NULL DEFAULT '' CHECK (char_length($col) <= 200)", goType: "string", tag: `maxLength:"200"`, optional: true,
		clean: `text.Line("$json", in.$Go, 0, 200)`, control: `<Input {...form.field("$json")} maxLength={200} />`, column: `, muted: true, hideBelow: "md"`,
		one: `"One"`, other: `"Other"`, badInput: text200, badSQL: []string{"$col = repeat('š', 201)"},
	},
	"text": {
		sql: "text NOT NULL CHECK (char_length($col) BETWEEN 1 AND 2000)", goType: "string", tag: `minLength:"1" maxLength:"2000"`,
		clean: `text.Lines("$json", in.$Go, 1, 2000)`, control: `<Textarea {...form.field("$json")} maxLength={2000} />`,
		one: `"One\ntwo"`, other: `"changed"`, sqlOne: "'One'", typed: "One", tsOne: `"One"`,
		badInput: `strings.Repeat("š", 2001)`, badJSON: `""`, badSQL: []string{"$col = ''", "$col = repeat('š', 2001)"},
	},
	"text?": {
		sql: "text NOT NULL DEFAULT '' CHECK (char_length($col) <= 2000)", goType: "string", tag: `maxLength:"2000"`, optional: true,
		clean: `text.Lines("$json", in.$Go, 0, 2000)`, control: `<Textarea {...form.field("$json")} maxLength={2000} />`,
		one: `"One\ntwo"`, other: `"changed"`, tsOne: `"One"`,
		badInput: `strings.Repeat("š", 2001)`, badSQL: []string{"$col = repeat('š', 2001)"},
	},
	"email": {
		sql: "text NOT NULL CHECK (char_length($col) BETWEEN 1 AND 254)", goType: "string", tag: `format:"email" maxLength:"254"`,
		clean: `text.Email("$json", in.$Go)`, control: `<Input {...form.field("$json")} type="email" maxLength={254} />`,
		show: "<Link email={$it.$json} />", column: `, muted: true, hideBelow: "sm"`,
		one: `"ana@example.com"`, other: `"eva@example.com"`, sqlOne: "'ana@example.com'", typed: "ana@example.com",
		badInput: `"ana"`, badJSON: `"ana"`, badSQL: []string{"$col = ''", "$col = repeat('a', 255)"},
	},
	"email?": {
		sql: "text NOT NULL DEFAULT '' CHECK (char_length($col) <= 254)", goType: "string", tag: `maxLength:"254"`, optional: true,
		clean: `text.OptionalEmail("$json", in.$Go)`, control: `<Input {...form.field("$json")} type="email" maxLength={254} />`,
		show: "<Link email={$it.$json} />", column: `, muted: true, hideBelow: "sm"`,
		one: `"ana@example.com"`, other: `"eva@example.com"`, badInput: `"ana"`, badSQL: []string{"$col = repeat('a', 255)"},
	},
	"int": {
		sql: "integer NOT NULL", goType: "int32", tag: `minimum:"-1000000000" maximum:"1000000000"`, control: `<Input {...form.field("$json")} type="number" step={1} />`,
		formType: "string", toForm: "String($json)", toAPI: "Number(values.$json)", column: `, align: "end", hideBelow: "md", width: "w-24"`,
		one: "5", other: "7", jsonOne: "5.0", jsonOther: "7.0", sqlOne: "5", typed: "5", badJSON: "1000000001",
	},
	"int?": {
		sql: "integer", goType: "*int32", tag: `minimum:"-1000000000" maximum:"1000000000"`, control: `<Input {...form.field("$json")} type="number" step={1} />`,
		formType: "string", toForm: `String($json ?? "")`, toAPI: `values.$json === "" ? null : Number(values.$json)`, column: `, align: "end", hideBelow: "md", width: "w-24"`,
		one: "new(int32(5))", other: "nil", jsonOne: "5.0", tsOne: "5", badJSON: "1000000001",
	},
	"bool": {
		sql: "boolean NOT NULL", goType: "bool", control: `<Checkbox label="$label" error={form.errors.$json} {...form.field("$json")} />`, blank: "false",
		show: `$it.$json ? "Yes" : "No"`, column: `, hideBelow: "md", width: "w-24"`,
		one: "true", other: "false", sqlOne: "true", badJSON: `"maybe"`,
	},
	"date": {
		sql: "date NOT NULL", goType: "string", tag: `format:"date"`, clean: `day.Parse("$json", in.$Go)`, fromRow: "row.$Go.Format(time.DateOnly)",
		control: `<Input {...form.field("$json")} type="date" />`, show: "<Time value={$it.$json} />", column: `, hideBelow: "md", width: "w-30"`,
		one: `"2027-01-31"`, other: `"2028-02-29"`, sqlOne: "'2027-01-31'", typed: "2027-01-31", badInput: `"2027-02-29"`, badJSON: `"2027-02-29"`,
	},
	"date?": {
		sql: "date", goType: "*string", tag: `format:"date"`, clean: `day.ParseOptional("$json", in.$Go)`, fromRow: "day.FormatOptional(row.$Go)",
		control:  `<Input {...form.field("$json")} type="date" />`,
		formType: "string", toForm: `$json ?? ""`, toAPI: "values.$json || null", show: "<Time value={$it.$json} />", column: `, hideBelow: "md", width: "w-30"`,
		one: `new("2027-01-31")`, other: "nil", jsonOne: `"2027-01-31"`, tsOne: `"2027-01-31"`, badInput: `new("2027-02-29")`, badJSON: `"2027-02-29"`,
	},
	"money": {
		sql: "bigint NOT NULL CHECK ($col BETWEEN 0 AND 999999999999)", goType: "int64", tag: `minimum:"0" maximum:"999999999999" doc:"In the smallest unit of the currency, such as cents"`,
		control:  `<Input {...form.field("$json")} type="number" min={0} step="any" />`,
		formType: "string", toForm: "moneyText($json)", toAPI: "parseMoney(values.$json)", show: "formatMoney($it.$json)", column: `, align: "end", hideBelow: "sm", width: "w-32"`,
		one: "1250", other: "0", jsonOne: "1250.0", jsonOther: "0.0", sqlOne: "1250", typed: "12.50", badJSON: "-1", badSQL: []string{"$col = -1", "$col = 1000000000000"},
	},
	"money?": {
		sql: "bigint CHECK ($col BETWEEN 0 AND 999999999999)", goType: "*int64", tag: `minimum:"0" maximum:"999999999999" doc:"In the smallest unit of the currency, such as cents"`,
		control:  `<Input {...form.field("$json")} type="number" min={0} step="any" />`,
		formType: "string", toForm: `$json === null ? "" : moneyText($json)`, toAPI: `values.$json === "" ? null : parseMoney(values.$json)`,
		show: "formatMoney($it.$json)", column: `, align: "end", hideBelow: "sm", width: "w-32"`,
		one: "new(int64(1250))", other: "nil", jsonOne: "1250.0", tsOne: "1250", badJSON: "-1", badSQL: []string{"$col = -1", "$col = 1000000000000"},
	},
}

// choiceKind is the kind of open|active|done.
func choiceKind(values []string) fieldKind {
	width := "w-24"
	if slices.ContainsFunc(values, func(s string) bool { return len(s) > 8 }) {
		width = "w-32"
	}
	return fieldKind{
		sql:    "text NOT NULL CHECK ($col IN ('" + strings.Join(values, "', '") + "'))",
		goType: "$Go", tag: `enum:"` + strings.Join(values, ",") + `"`, clean: "", fromRow: "$Go(row.$Go)",
		control: `<Select {...form.field("$json")} options={$jsonOptions} />`, blank: `"` + values[0] + `"`,
		show: "<$GoBadge $json={$it.$json} />", column: `, width: "` + width + `"`,
		one: "$pkg.$Go" + pascal(words(values[0])), other: "$pkg.$Go" + pascal(words(values[1])),
		jsonOne: `"` + values[0] + `"`, jsonOther: `"` + values[1] + `"`, sqlOne: "'" + values[0] + "'", tsOne: `"` + values[0] + `"`,
		badJSON: `"?"`, badSQL: []string{"$col = '?'"},
	}
}

// field is one of --fields, or the name of a new module, in the spelling of each layer.
type field struct {
	Kind             string
	Column, JSON, Go string
	Label            string // due_on is "Due on"
	Choices          []choice
	names            *strings.Replacer
	fieldKind
}

type choice struct{ Value, Go, Label, Tone string }

var (
	fieldName   = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*(_[a-z0-9]+)*$`)
	choiceValue = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	capitals    = regexp.MustCompile(`[A-Z]`)
)

// parseFields reads --fields, such as "title:string status:open|done due_on:date?".
func parseFields(pkg, text string) (fields []field, err error) {
	for _, part := range strings.Fields(text) {
		name, kindName, _ := strings.Cut(part, ":")
		if !fieldName.MatchString(name) || len(name) > 40 {
			return nil, fmt.Errorf("%q: the name of a field is one like title or due_on, then : and its kind", part)
		}
		w := words(name)
		f := field{Kind: kindName, Column: strings.Join(w, "_"), JSON: camel(w), Go: pascal(w), Label: sentence(w)}
		if isReserved(f.Column) || isReserved(f.JSON) || slices.Contains(reservedInSQL, f.Column) || slices.Contains(ownColumns, f.Column) {
			return nil, fmt.Errorf("a field cannot be named %s, which SQL, Go, TypeScript or every module uses itself; choose another name", name)
		}
		if slices.ContainsFunc(fields, func(other field) bool { return other.Go == f.Go }) {
			return nil, fmt.Errorf("there are two fields %s", name)
		}
		if strings.Contains(kindName, "|") {
			if f.Choices, err = parseChoices(f, kindName); err != nil {
				return nil, err
			}
			f.fieldKind = choiceKind(strings.Split(kindName, "|"))
		} else {
			known := false
			if f.fieldKind, known = fieldKinds[kindName]; !known {
				return nil, fmt.Errorf("%s: there is no kind %q. There are: %s, and a choice such as open|active|done. A ? means that it may be empty",
					name, kindName, strings.Join(slices.Sorted(maps.Keys(fieldKinds)), ", "))
			}
		}
		f.names = strings.NewReplacer("$col", f.Column, "$json", f.JSON, "$Go", f.Go, "$label", f.Label, "$pkg", pkg)
		fields = append(fields, f)
	}
	return fields, nil
}

func parseChoices(f field, text string) (choices []choice, err error) {
	if strings.HasSuffix(text, "?") {
		return nil, fmt.Errorf("%s: a choice always has a value, so add one that means none instead of the ?", f.JSON)
	}
	tones := []string{"accent", "success"}
	for i, value := range strings.Split(text, "|") {
		if !choiceValue.MatchString(value) || slices.ContainsFunc(choices, func(c choice) bool { return c.Value == value }) {
			return nil, fmt.Errorf("%s: %q does not work as a choice: use different words such as open or in_progress", f.JSON, value)
		}
		c := choice{Value: value, Go: f.Go + pascal(words(value)), Label: sentence(words(value)), Tone: "neutral"}
		if i < len(tones) {
			c.Tone = tones[i]
		}
		choices = append(choices, c)
	}
	return choices, nil
}

// ownColumns are in every table, or are parameters of every list.
var ownColumns = []string{"id", "version", "created_at", "after", "search", "pattern", "max_rows", "after_id", "after_created_at"}

// These words cannot be names: of a variable, and of a column. Go's own are not listed.
var (
	reservedInCode = strings.Fields(`await case catch class const debugger default delete do else enum export extends false finally for function if
	implements import in instanceof interface let new null package private protected public return static super
	switch this throw true try typeof var void while with yield`)
	reservedInSQL = strings.Fields(`all analyse analyze and any array as asc asymmetric authorization binary both cast check collate collation
	column concurrently constraint create cross current_catalog current_date current_role current_schema
	current_time current_timestamp current_user deferrable desc distinct end except fetch foreign freeze from full
	grant group having ilike initially inner intersect into is isnull join lateral leading left like limit
	localtime localtimestamp natural not notnull offset on only or order outer overlaps placing primary references
	returning right select session_user similar some symmetric table tablesample then to trailing union unique
	user using variadic verbose when where window`)
)

// isReserved says whether Go or TypeScript keep a word for themselves.
func isReserved(word string) bool {
	return token.IsKeyword(word) || slices.Contains(reservedInCode, word)
}

// words splits dueOn, due_on and due-on.
func words(name string) []string {
	return strings.FieldsFunc(capitals.ReplaceAllStringFunc(name, func(s string) string { return "_" + strings.ToLower(s) }),
		func(r rune) bool { return r == '_' || r == '-' })
}

// pascal spells a name as sqlc does, so that both sides of a field have the same one.
func pascal(words []string) (name string) {
	for _, w := range words {
		if w == "id" {
			name += "ID"
		} else {
			name += strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return name
}

func camel(words []string) string {
	name := words[0]
	for _, w := range words[1:] {
		name += strings.ToUpper(w[:1]) + w[1:]
	}
	return name
}

func sentence(words []string) string {
	s := strings.Join(words, " ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// What the templates ask of a field.

func (f field) SQL() string      { return f.names.Replace(f.sql) }
func (f field) GoType() string   { return f.names.Replace(f.goType) }
func (f field) Clean() string    { return f.names.Replace(f.clean) }
func (f field) Control() string  { return f.names.Replace(f.control) }
func (f field) InColumn() string { return f.names.Replace(f.column) }
func (f field) IsOptional() bool { return strings.HasSuffix(f.Kind, "?") }
func (f field) IsRequired() bool { return f.sqlOne != "" }

// Tag is that of a saved record, of an edit or of a new record.
func (f field) Tag(of string) string {
	tag := `json:"` + f.JSON
	if of == "new" && f.optional {
		tag += ",omitempty"
	}
	tag += `"`
	more := f.tag
	if of == "saved" {
		more = strings.Join(slices.DeleteFunc(strings.SplitAfter(f.tag, `" `), func(s string) bool {
			return !strings.HasPrefix(s, "enum:") && !strings.HasPrefix(s, "doc:") && s != `format:"date"`
		}), "")
	}
	return "`" + strings.TrimSpace(tag+" "+more) + "`"
}

// Local is the name of the checked value, which must hide no package.
func (f field) Local() string {
	if slices.Contains([]string{"in", "db", "text", "day", "cmp", "string"}, f.JSON) {
		return f.JSON + "Value"
	}
	return f.JSON
}

// Stored is the value for the query, made of the input.
func (f field) Stored() string {
	switch {
	case f.clean != "":
		return f.Local()
	case f.Choices != nil:
		return "string(in." + f.Go + ")"
	}
	return "in." + f.Go
}

func (f field) FromRow() string { return f.names.Replace(or(f.fromRow, "row.$Go")) }

func (f field) Blank() string    { return or(f.blank, `""`) }
func (f field) FormType() string { return f.formType }
func (f field) ToForm() string   { return f.names.Replace(or(f.toForm, "$json")) }
func (f field) ToAPI() string    { return f.names.Replace(f.toAPI) }

// Show is an expression, for the record of this name.
func (f field) Show(record string) string {
	return strings.ReplaceAll(f.names.Replace(or(f.show, "$it.$json")), "$it", record)
}

// Cell is Show in a list, where a click anywhere opens the record.
func (f field) Cell(record string) string {
	if strings.HasPrefix(f.Kind, "email") {
		return record + "." + f.JSON
	}
	return f.Show(record)
}

func (f field) One() string       { return f.names.Replace(f.one) }
func (f field) Other() string     { return f.names.Replace(f.other) }
func (f field) JSONOne() string   { return or(f.jsonOne, f.one) }
func (f field) JSONOther() string { return or(f.jsonOther, f.other) }
func (f field) TSOne() string     { return or(f.tsOne, f.one) }
func (f field) Typed() string     { return f.typed }
func (f field) BadInput() string  { return f.badInput }
func (f field) BadJSON() string   { return f.badJSON }
func (f field) BadSQL() (changes []string) {
	for _, change := range f.badSQL {
		changes = append(changes, f.names.Replace(change))
	}
	return changes
}

// TSUntouched is what a form sends for a field that nobody filled in.
func (f field) TSUntouched() string {
	if f.IsOptional() && f.formType != "" {
		return "null"
	}
	return f.Blank()
}

func or(s, otherwise string) string {
	if s != "" {
		return s
	}
	return otherwise
}
