package httpx

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
)

// unfit finds what only a programmer understands, and mistakes in a format.
var unfit = regexp.MustCompile(`(?i)expected|RFC|pattern|schema|invalid|required (query|path)|%`)

func wantMessage(t *testing.T, got FieldError, field, message string) {
	t.Helper()
	if got.Field != field || got.Message != message {
		t.Errorf("got %q %q, want %q %q", got.Field, got.Message, field, message)
	}
	if unfit.MatchString(got.Message) {
		t.Errorf("%q is not for people", got.Message)
	}
}

func TestValidationMessages(t *testing.T) {
	text := func(change func(*huma.Schema)) *huma.Schema {
		s := &huma.Schema{Type: "string"}
		change(s)
		return s
	}
	format := func(name string) *huma.Schema { return text(func(s *huma.Schema) { s.Format = name }) }
	number := func(change func(*huma.Schema)) *huma.Schema {
		s := &huma.Schema{Type: "number"}
		change(s)
		return s
	}
	list := func(change func(*huma.Schema)) *huma.Schema {
		s := &huma.Schema{Type: "array", Items: &huma.Schema{Type: "string"}}
		change(s)
		return s
	}
	object := func(change func(*huma.Schema)) *huma.Schema {
		s := &huma.Schema{Type: "object", Properties: map[string]*huma.Schema{}, AdditionalProperties: true}
		change(s)
		return s
	}
	of := func(types ...string) (all []*huma.Schema) {
		for _, name := range types {
			all = append(all, &huma.Schema{Type: name})
		}
		return all
	}
	type data = map[string]any

	for name, c := range map[string]struct {
		schema *huma.Schema
		value  any
		field  string
		want   string
	}{
		"date-time":      {format("date-time"), "x", "f", "must be a date and time, such as 2026-01-31T09:30:00Z"},
		"date-time-http": {format("date-time-http"), "x", "f", "must be a date and time, such as Sat, 31 Jan 2026 09:30:00 GMT"},
		"date":           {format("date"), "x", "f", "must be a date, such as 2026-01-31"},
		"time":           {format("time"), "x", "f", "must be a time, such as 09:30:00"},
		"duration":       {format("duration"), "x", "f", "must be a length of time, such as 1h30m"},
		"email":          {format("email"), "ana", "f", "must be an email address, such as ana@example.com"},
		"empty email":    {format("email"), "", "f", "must be an email address, such as ana@example.com"},
		"email and name": {format("email"), "Ana <ana@example.com>", "f", "must be an email address, such as ana@example.com"},
		"hostname":       {format("hostname"), "-", "f", "must be a host name, such as www.example.com"},
		"ipv4":           {format("ipv4"), "x", "f", "must be an IPv4 address, such as 192.0.2.1"},
		"ipv6":           {format("ipv6"), "x", "f", "must be an IPv6 address, such as 2001:db8::1"},
		"ip":             {format("ip"), "x", "f", "must be an IP address, such as 192.0.2.1"},
		"uri":            {format("uri"), "://", "f", "must be a web address, such as https://example.com"},
		"relative uri":   {format("uri"), "/a", "f", "must be a complete address, such as https://example.com"},
		"uri-template":   {format("uri-template"), "a{", "f", "must be an address template, such as /items/{id}"},
		"uuid":           {format("uuid"), "x", "f", "must be an ID, such as 123e4567-e89b-12d3-a456-426614174000"},
		"json-pointer":   {format("json-pointer"), "a", "f", "must be a JSON pointer, such as /items/0"},
		"relative-json":  {format("relative-json-pointer"), "/a", "f", "must be a relative JSON pointer, such as 1/name"},
		"regex":          {format("regex"), "(", "f", "must be a regular expression"},
		"base64":         {text(func(s *huma.Schema) { s.ContentEncoding = "base64" }), "?", "f", "must be base64 text"},

		"shape":           {text(func(s *huma.Schema) { s.Pattern = "^[A-Z]+$" }), "a", "f", "has the wrong format"},
		"described shape": {text(func(s *huma.Schema) { s.Pattern, s.PatternDescription = "^[A-Z]+$", "capital letters" }), "a", "f", "must be capital letters"},
		"empty":           {text(func(s *huma.Schema) { s.MinLength = new(1) }), "", "f", "must not be empty"},
		"short":           {text(func(s *huma.Schema) { s.MinLength = new(3) }), "ab", "f", "must have at least 3 characters"},
		"long, one":       {text(func(s *huma.Schema) { s.MaxLength = new(1) }), "ab", "f", "must have at most 1 character"},
		"long":            {text(func(s *huma.Schema) { s.MaxLength = new(2) }), "abc", "f", "must have at most 2 characters"},
		"choice":          {text(func(s *huma.Schema) { s.Enum = []any{"new", "paid"} }), "x", "f", "must be one of: new, paid"},
		"constant":        {text(func(s *huma.Schema) { s.Const = "yes" }), "x", "f", "must be yes"},

		"minimum":           {number(func(s *huma.Schema) { s.Minimum = new(1.0) }), 0.0, "f", "must be at least 1"},
		"large minimum":     {number(func(s *huma.Schema) { s.Minimum = new(2500000.5) }), 0.0, "f", "must be at least 2500000.5"},
		"exclusive minimum": {number(func(s *huma.Schema) { s.ExclusiveMinimum = new(0.0) }), 0.0, "f", "must be more than 0"},
		"maximum":           {number(func(s *huma.Schema) { s.Maximum = new(30000000.0) }), 4e7, "f", "must be at most 30000000"},
		"exclusive maximum": {number(func(s *huma.Schema) { s.ExclusiveMaximum = new(1.0) }), 1.0, "f", "must be less than 1"},
		"multiple":          {number(func(s *huma.Schema) { s.MultipleOf = new(0.5) }), 0.7, "f", "must be a multiple of 0.5"},

		"no text":    {of("string")[0], 1.0, "f", "must be text"},
		"no number":  {of("number")[0], "x", "f", "must be a number"},
		"no integer": {of("integer")[0], 1.5, "f", "must be a whole number"},
		"no boolean": {of("boolean")[0], "x", "f", "must be true or false"},
		"no list":    {list(func(*huma.Schema) {}), "x", "f", "must be a list"},
		"no object":  {object(func(*huma.Schema) {}), "x", "f", "must be an object"},
		"not null":   {of("null")[0], "x", "f", "must be null"},

		"no items":   {list(func(s *huma.Schema) { s.MinItems = new(1) }), []any{}, "f", "must not be empty"},
		"few items":  {list(func(s *huma.Schema) { s.MinItems = new(2) }), []any{"a"}, "f", "must have at least 2 entries"},
		"one item":   {list(func(s *huma.Schema) { s.MaxItems = new(1) }), []any{"a", "b"}, "f", "must have at most 1 entry"},
		"many items": {list(func(s *huma.Schema) { s.MaxItems = new(2) }), []any{"a", "b", "c"}, "f", "must have at most 2 entries"},
		"twice":      {list(func(s *huma.Schema) { s.UniqueItems = true }), []any{"a", "a"}, "f", "must not have the same entry twice"},

		"no fields":   {object(func(s *huma.Schema) { s.MinProperties = new(1) }), data{}, "f", "must not be empty"},
		"few fields":  {object(func(s *huma.Schema) { s.MinProperties = new(2) }), data{"a": 1}, "f", "must have at least 2 fields"},
		"one field":   {object(func(s *huma.Schema) { s.MaxProperties = new(1) }), data{"a": 1, "b": 1}, "f", "must have at most 1 field"},
		"many fields": {object(func(s *huma.Schema) { s.MaxProperties = new(2) }), data{"a": 1, "b": 1, "c": 1}, "f", "must have at most 2 fields"},
		"unknown":     {object(func(s *huma.Schema) { s.AdditionalProperties = false }), data{"a": 1}, "f.a", "is not a known field"},
		"missing": {object(func(s *huma.Schema) {
			s.Properties["name"], s.Required = &huma.Schema{Type: "string"}, []string{"name"}
		}), data{}, "f.name", "is required"},
		"missing beside another": {object(func(s *huma.Schema) {
			s.Properties["card"], s.Properties["name"] = &huma.Schema{Type: "string"}, &huma.Schema{Type: "string"}
			s.DependentRequired = map[string][]string{"card": {"name"}}
		}), data{"card": "1"}, "f.name", "is required together with card"},
		"bad reference": {object(func(s *huma.Schema) { s.Properties["a"] = &huma.Schema{Ref: "#/components/schemas/Gone"} }),
			data{"a": 1}, "f.a", "cannot be checked"},

		"any of":           {&huma.Schema{AnyOf: of("string", "null")}, 1.0, "f", "has none of the allowed forms"},
		"one of":           {&huma.Schema{OneOf: of("string", "null")}, 1.0, "f", "has none of the allowed forms"},
		"more than one of": {&huma.Schema{OneOf: of("string", "string")}, "x", "f", "has more than one of the allowed forms"},
		"not":              {&huma.Schema{Not: of("string")[0]}, "x", "f", "has a value that is not allowed"},
		"kind": {&huma.Schema{
			OneOf:         []*huma.Schema{object(func(*huma.Schema) {})},
			Discriminator: &huma.Discriminator{PropertyName: "kind", Mapping: map[string]string{"a": "#/components/schemas/A"}},
		}, data{}, "f.kind", "is required"},
	} {
		t.Run(name, func(t *testing.T) {
			precompute(c.schema)
			registry := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
			path := huma.NewPathBuffer([]byte{}, 0)
			path.Push("body")
			path.Push("f")
			var result huma.ValidateResult
			huma.Validate(registry, c.schema, path, huma.ModeWriteToServer, c.value, &result)
			if len(result.Errors) != 1 {
				t.Fatalf("errors = %v, want one", result.Errors)
			}
			got, ok := fieldError(result.Errors[0])
			if !ok {
				t.Fatalf("%v is hidden", result.Errors[0])
			}
			wantMessage(t, got, c.field, c.want)
		})
	}
}

// precompute makes the messages of a schema, as registering an operation does.
func precompute(s *huma.Schema) {
	s.PrecomputeMessages()
	for _, sub := range slices.Concat(s.AnyOf, s.OneOf) {
		precompute(sub)
	}
	for _, sub := range s.Properties {
		precompute(sub)
	}
}

// Huma has further texts for parameters, which no variable holds.
func TestParameterMessages(t *testing.T) {
	type input struct {
		ID       uuid.UUID   `path:"id"`
		Must     string      `query:"must" required:"true"`
		Whole    int         `query:"whole"`
		Positive uint        `query:"positive"`
		Numbers  []float64   `query:"numbers"`
		Number   float64     `query:"number"`
		Yes      bool        `query:"yes"`
		Address  url.URL     `query:"address"`
		IDs      []uuid.UUID `query:"ids"`
	}
	const id = "123e4567-e89b-12d3-a456-426614174000"
	mux := http.NewServeMux()
	api := NewAPI(mux, "v1", nil, nobody{}, slog.New(slog.DiscardHandler))
	Register(api, Public(), huma.Operation{OperationID: "x", Method: "GET", Path: "/api/x/{id}"},
		func(context.Context, *input) (*struct{}, error) { return nil, nil })
	for path, want := range map[string]FieldError{
		id:                             {"must", "is required"},
		"x?must=1":                     {"id", "has the wrong format"},
		id + "?must=1&whole=x":         {"whole", "must be a whole number"},
		id + "?must=1&positive=-1":     {"positive", "must be a whole number"},
		id + "?must=1&numbers=1,x":     {"numbers", "must be a number"},
		id + "?must=1&number=x":        {"number", "must be a number"},
		id + "?must=1&yes=x":           {"yes", "must be true or false"},
		id + "?must=1&address=%3A%2F":  {"address", "must be a web address, such as https://example.com"},
		id + "?must=1&ids=" + id + ",": {"ids", "has the wrong format"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/x/"+path, nil))
		var p Problem
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || len(p.Errors) != 1 {
			t.Errorf("%s: %s, want one error", path, rec.Body)
			continue
		}
		wantMessage(t, p.Errors[0], want.Field, want.Message)
	}
}

type nobody struct{}

func (nobody) User(*http.Request) (*User, error) { return nil, nil }

// A new version of Huma may add a text. It then needs one here, and a line in the
// table above.
func TestEveryTextOfHumaIsReplaced(t *testing.T) {
	const pkg = "github.com/danielgtaylor/huma/v2/validation"
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-f", "{{.Dir}}", pkg).Output()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(strings.TrimSpace(string(dir)), "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no files of %s, %v", pkg, err)
	}
	inspect := func(file string, visit func(ast.Node)) {
		t.Helper()
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool { visit(n); return true })
	}
	replaced := map[string]bool{
		// fieldError reads the name of the field in these, and replaces them.
		"MsgExpectedRequiredProperty":          true,
		"MsgExpectedDependentRequiredProperty": true,
	}
	inspect("messages.go", func(n ast.Node) {
		if assignment, ok := n.(*ast.AssignStmt); ok {
			if name, ok := assignment.Lhs[0].(*ast.SelectorExpr); ok {
				replaced[name.Sel.Name] = true
			}
		}
	})
	found := 0
	for _, file := range files {
		inspect(file, func(n ast.Node) {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return
			}
			for _, name := range spec.Names {
				if found++; name.IsExported() && !replaced[name.Name] {
					t.Errorf("messages.go has no text for validation.%s", name.Name)
				}
			}
		})
	}
	if found < 40 {
		t.Errorf("found only %d texts in %s: the test no longer understands it", found, pkg)
	}
}
