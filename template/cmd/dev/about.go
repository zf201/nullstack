package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
)

// projectFacts is what null about prints. Programs read the names in the JSON, so
// they stay as they are. What is not known is null.
type projectFacts struct {
	Name        string `json:"name"`
	Module      string `json:"module"`
	MadeFrom    string `json:"nullstack"` // its version, or unknown
	Environment string `json:"environment"`
	Versions    struct {
		Go       *string `json:"go"`
		Node     *string `json:"node"`
		Postgres *string `json:"postgres"`
	} `json:"versions"`
	Libraries struct {
		Go  map[string]string `json:"go"`
		Web map[string]string `json:"web"`
	} `json:"libraries"`
	Database struct {
		Name    *string  `json:"name"`
		Pending []string `json:"pendingMigrations"`
		Problem *string  `json:"problem"`
	} `json:"database"`
	Settings   map[string]bool `json:"settings"` // whether they are set
	Operations *int            `json:"operations"`
	Modules    []string        `json:"modules"`
}

// about shows what this project is made of. It is for a report of a problem, and for
// agents that see the project for the first time.
func about(ctx context.Context, t *tool, args []string) error {
	facts, err := findProject(ctx)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !slices.Contains(args, "--json") {
		return facts.write(t.out)
	}
	out := json.NewEncoder(t.out)
	out.SetEscapeHTML(false)
	out.SetIndent("", "  ")
	return out.Encode(facts)
}

// findProject collects the facts. What cannot be found out stays nil, so that about also
// works in a project that does not build.
func findProject(ctx context.Context) (p projectFacts, err error) {
	if err := p.readGoMod(ctx); err != nil {
		return p, err
	}
	manifest, err := os.ReadFile("web/package.json")
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(manifest, &struct {
		Dependencies *map[string]string
	}{&p.Libraries.Web}); err != nil {
		return p, fmt.Errorf("web/package.json: %w", err)
	}
	p.Name = pageTitle()
	p.MadeFrom = madeFrom()
	if p.Modules, err = moduleNames(); err != nil {
		return p, err
	}

	settings := findSettings()
	p.Environment = "unknown"
	if settings.err == nil {
		p.readSettings(settings.getenv)
	}

	database := findDatabase(ctx, settings)
	p.Database.Name, p.Database.Problem = known(database.name), known(database.problem)
	if p.Versions.Postgres = known(database.version); database.problem == "" {
		p.Database.Pending = append([]string{}, database.pending...)
	}
	if v, err := askVersion(ctx, "go", "env", "GOVERSION"); err == nil {
		p.Versions.Go = &v
	}
	if v, err := askVersion(ctx, "node", "--version"); err == nil {
		p.Versions.Node = &v
	}
	// The app knows best, but it may not build.
	if operations, err := offline(ctx, "run", "./cmd/app", "routes"); err == nil {
		n := bytes.Count(operations, []byte("\n"))
		p.Operations = &n
	}
	return p, nil
}

// readSettings only notes which are set, because a value can be a secret.
func (p *projectFacts) readSettings(getenv func(string) string) {
	if env := getenv("ENV"); slices.Contains([]string{"development", "test", "production"}, env) {
		p.Environment = env
	}
	names, err := settingNames()
	if err != nil || len(names) == 0 {
		return // without the example nobody knows which there are
	}
	p.Settings = map[string]bool{}
	for _, name := range names {
		p.Settings[name] = getenv(name) != ""
	}
}

// known returns nil for an empty text, which is null in the JSON.
func known(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// readGoMod finds the module and the libraries that the code uses directly.
func (p *projectFacts) readGoMod(ctx context.Context) error {
	out, err := output(ctx, "", "go", "mod", "edit", "-json")
	if err != nil {
		return err
	}
	var mod struct {
		Module  struct{ Path string }
		Require []struct {
			Path, Version string
			Indirect      bool
		}
	}
	if err := json.Unmarshal(out, &mod); err != nil {
		return err
	}
	p.Module, p.Libraries.Go = mod.Module.Path, map[string]string{}
	for _, r := range mod.Require {
		if !r.Indirect {
			p.Libraries.Go[r.Path] = strings.TrimPrefix(r.Version, "v")
		}
	}
	return nil
}

// madeFrom returns the version of the starter, which null new writes down.
func madeFrom() string {
	content, err := os.ReadFile(".nullstack-version")
	if version := strings.TrimSpace(string(content)); err == nil && version != "" {
		return version
	}
	return "unknown"
}

// pageTitle is what the app calls itself, or else the name of its folder.
func pageTitle() string {
	page, _ := os.ReadFile("web/index.html")
	if found := regexp.MustCompile(`<title>([^<]+)</title>`).FindSubmatch(page); found != nil {
		return strings.TrimSpace(html.UnescapeString(string(found[1])))
	}
	folder, _ := os.Getwd()
	return filepath.Base(folder)
}

// moduleNames are the folders of the modules. The list is never nil, which would be null
// in the JSON.
func moduleNames() (names []string, err error) {
	entries, err := os.ReadDir("internal/modules")
	names = []string{}
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names, err
}

func (p projectFacts) write(w io.Writer) error {
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	row := func(name, value string) { fmt.Fprintf(table, "  %s\t%s\n", name, value) }
	heading := func(name string) { fmt.Fprintf(table, "\n%s\n", paint(w, bold, name)) }
	orUnknown := func(s *string) string {
		if s == nil {
			return "unknown"
		}
		return *s
	}
	list := func(names []string) string {
		if len(names) == 0 {
			return "none"
		}
		return strings.Join(names, ", ")
	}

	fmt.Fprintln(table, paint(w, bold, p.Name))
	row("module", p.Module)
	row("nullstack", p.MadeFrom)
	row("environment", p.Environment)
	operations := "unknown, because the app does not build here; see null doctor"
	if p.Operations != nil {
		operations = fmt.Sprint(*p.Operations)
	}
	row("operations", operations)
	row("modules", fmt.Sprintf("%d: %s", len(p.Modules), list(p.Modules)))

	heading("Versions")
	row("Go", orUnknown(p.Versions.Go))
	row("Node.js", orUnknown(p.Versions.Node))
	row("Postgres", orUnknown(p.Versions.Postgres))
	for _, libraries := range []map[string]string{p.Libraries.Go, p.Libraries.Web} {
		for _, name := range slices.Sorted(maps.Keys(libraries)) {
			row(strings.TrimPrefix(name, "github.com/"), libraries[name])
		}
	}

	heading("Settings")
	names := func(set bool) string {
		if p.Settings == nil {
			return "unknown"
		}
		var names []string
		for _, name := range slices.Sorted(maps.Keys(p.Settings)) {
			if p.Settings[name] == set {
				names = append(names, name)
			}
		}
		return list(names)
	}
	row("set", names(true))
	row("not set", names(false))

	heading("Database")
	if p.Database.Problem != nil {
		row("problem", *p.Database.Problem)
	}
	if p.Database.Name != nil {
		row("name", *p.Database.Name)
	}
	if p.Database.Pending != nil {
		row("pending migrations", list(p.Database.Pending))
	}
	return table.Flush()
}
