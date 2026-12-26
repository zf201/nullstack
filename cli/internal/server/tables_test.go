package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMissingTables(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	has := func(names string) { s.t.Helper(); s.Shell(`echo "$2" > "$1/tables-of-test"`, s.base, names) }
	want := func(what string, names ...string) {
		s.t.Helper()
		if got := s.status().MissingTables; !slices.Equal(got, names) {
			t.Errorf("%s: missing %q, want %q", what, got, names)
		}
	}
	has("")
	s.put(first, "")
	s.want(0, "applied", nil, "migrate "+first) // no version is live, so the database may be empty
	has("customers goose_db_version river_job")
	s.want(0, "live: "+first, nil, "activate "+first)
	want("after the first deploy")

	has("goose_db_version river_job")
	want("one is gone", "customers")
	s.want(0, "live: "+first, nil, "activate "+first)
	want("after a restart", "customers")
	s.put(second, "")
	s.want(0, "applied", nil, "migrate "+second)
	want("after a deploy", "customers")

	has("")
	want("all are gone", "goose_db_version", "river_job", "customers")
	if stderr := s.failing(2, "migrate "+second); !strings.Contains(stderr, "null restore") {
		t.Errorf("migrate says\n%s", stderr)
	}
	s.want(0, "live: "+first, nil, "activate "+first)
	want("after another restart", "goose_db_version", "river_job", "customers")

	has("customers goose_db_version river_job")
	want("they are back")
	s.want(0, "applied", nil, "migrate "+second)
	s.Shell(`mv "$1/tables" "$1/tables.old"`, s.base)
	want("nobody knows")
	s.want(0, "live: "+second, nil, "activate "+second)
	has("goose_db_version")
	want("after the file was deleted", "customers", "river_job")
}

// The app gives the names as SQL needs them, so "order" has its quotes.
func TestOddNamesOfTables(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	has := func(names string) { s.t.Helper(); s.Shell(`echo "$2" > "$1/tables-of-test"`, s.base, names) }
	const odd = `"order" "a],b\c" "Kunden_č"`
	v := version(1)
	has("goose_db_version customers " + odd)
	s.goLive(v)
	if got := s.status().MissingTables; len(got) != 0 {
		t.Errorf("nothing is gone, but %q", got)
	}
	has("goose_db_version customers")
	if got := s.status().MissingTables; !slices.Equal(got, strings.Fields(odd)) {
		t.Errorf("missing %q, want %s", got, odd)
	}
	has("")
	if got := s.status().MissingTables; !slices.Contains(got, `"order"`) || !slices.Contains(got, "goose_db_version") {
		t.Errorf("missing %q, want all", got)
	}
}

// What is known without the file: a version was live, and its table of migrations is gone.
func TestLostWithoutTheFile(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	s.goLive(first)
	s.put(second, "")
	s.Shell(`cd "$1" && rm -f tables && echo customers > tables-of-test`, s.base)
	if got := s.status().MissingTables; !slices.Equal(got, []string{"goose_db_version"}) {
		t.Errorf("missing %q", got)
	}
	if stderr := s.failing(2, "migrate "+second); !strings.Contains(stderr, "null restore") {
		t.Errorf("migrate says\n%s", stderr)
	}
	s.want(0, "live: "+first, nil, "activate "+first)
	if got := s.Shell(`cat "$1/tables" 2>/dev/null || true`, s.base); got != "" {
		t.Errorf("a database without migrations was written down: %s", got)
	}
	// One from before the file is healthy.
	s.Shell(`cd "$1" && rm -f tables tables-of-test`, s.base)
	s.want(0, "applied", nil, "migrate "+second)
}

func TestTablesAfterAFailedMigration(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	has := func(names string) { s.t.Helper(); s.Shell(`echo "$2" > "$1/tables-of-test"`, s.base, names) }
	record := func() string { return s.Shell(`cat "$1/tables"`, s.base) }
	first, second, third := version(1), version(2), version(3)
	has("customers goose_db_version orders")
	s.goLive(first)
	s.put(second, "rename-and-fail")
	s.put(third, "")

	s.failing(1, "migrate "+second)
	if got := s.status().MissingTables; len(got) != 0 {
		t.Errorf("a renamed table counts as lost: %q", got)
	}
	s.want(0, "applied", nil, "migrate "+third)
	if got := s.status().MissingTables; len(got) != 0 {
		t.Errorf("after the next deploy, a renamed table counts as lost: %q", got)
	}

	t.Log("a real loss before a migration that fails is not forgotten")
	has("customers goose_db_version")
	s.failing(1, "migrate "+second)
	if got := s.status().MissingTables; !slices.Equal(got, []string{"orders"}) {
		t.Errorf("missing %q, want orders", got)
	}
	before := record()
	has("")
	s.failing(2, "migrate "+second)
	if record() != before {
		t.Errorf("a refused migration has changed what is written down:\n%s", record())
	}
}

// Without an answer nobody knows what is there, so nothing changes and nothing is forgotten.
func TestMigrateWithoutAnAnswer(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	s.Shell(`cd "$1" && touch database-is-silent`, s.base)
	s.put(first, "")
	s.want(0, "applied", nil, "migrate "+first) // no version was live, so there is nothing to compare
	s.Shell(`cd "$1" && rm database-is-silent && echo 'goose_db_version customers orders' > tables-of-test`, s.base)
	s.want(0, "live: "+first, nil, "activate "+first)
	s.Shell(`cd "$1" && echo 'goose_db_version orders' > tables-of-test && touch database-is-silent`, s.base)
	s.put(second, "")
	record := func() string { return s.Shell(`cat "$1/tables"`, s.base) }
	before := record()
	if stderr := s.failing(2, "migrate "+second); !strings.Contains(stderr, "the database does not answer") || strings.Contains(stderr, "null restore") {
		t.Errorf("migrate says\n%s", stderr)
	}
	if got := s.Shell(`cat "$1/database.txt"`, s.base); strings.Contains(got, second) || record() != before {
		t.Errorf("something has changed: %s%s", got, record())
	}
	s.Shell(`rm "$1/database-is-silent"`, s.base)
	if got := s.status().MissingTables; !slices.Equal(got, []string{"customers"}) {
		t.Errorf("missing %q", got)
	}
}

// Another app had its tables in the same database. Only a person can know that they are gone
// on purpose, and the text says how to tell it.
func TestMigrateAfterAnotherAppIsGone(t *testing.T) {
	s := newSite(t, "/home/site/my app", quick)
	first, second := version(1), version(2)
	s.Shell(`cd "$1" && echo 'goose_db_version blog.goose_db_version customers' > tables-of-test`, s.base)
	s.goLive(first)
	s.want(0, "applied", nil, "migrate "+first)
	s.Shell(`cd "$1" && echo 'goose_db_version customers' > tables-of-test`, s.base)
	s.put(second, "")
	stderr := s.failing(2, "migrate "+second)
	remove := `rm '/home/site/my app/tables'`
	if !strings.Contains(stderr, remove) || !strings.Contains(stderr, "Only if you know that nothing of this app is missing") || !strings.Contains(stderr, "null restore") {
		t.Fatalf("migrate says\n%s", stderr)
	}
	s.Shell(remove)
	s.want(0, "applied", nil, "migrate "+second)
}

func TestNamesOfTheTableOfMigrations(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	s.goLive(version(1))
	for names, there := range map[string]bool{
		"goose_db_version": true, "ana.goose_db_version": true, `"an-A".goose_db_version`: true, `"a.b\c""d".goose_db_version`: true,
		"old_goose_db_version": false, "ana.old_goose_db_version": false, `"ana.goose_db_version"`: false, `"x.goose_db_version".customers`: false,
	} {
		s.Shell(`cd "$1" && rm -f tables && echo "$2" > tables-of-test`, s.base, names)
		if got := s.status().MissingTables; (len(got) == 0) != there {
			t.Errorf("%s: missing %q, want that it counts: %t", names, got, there)
		}
	}
}

// realApp is the app of the template, as null deploy would build it, without its web app.
func realApp(t *testing.T, version string) []byte {
	t.Helper()
	root, err := filepath.Abs("../../../template")
	must(t, err)
	settings := filepath.Join(root, "internal/settings/settings.go")
	content, err := os.ReadFile(settings)
	must(t, err)
	text := strings.ReplaceAll(string(content), "@example.com", "@shop.test")
	text = strings.Replace(text, "UsesBackups = true", "UsesBackups = false", 1)
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "settings.go"), []byte(text), 0o600))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{settings: filepath.Join(dir, "settings.go")}})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "overlay.json"), overlay, 0o600))
	arch, err := exec.Command("docker", "version", "--format", "{{.Server.Arch}}").Output()
	must(t, err)
	cmd := exec.Command("go", "build", "-overlay", filepath.Join(dir, "overlay.json"), "-ldflags", "-s -w -X main.version="+version, "-o", filepath.Join(dir, "app"), "./cmd/app")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+strings.TrimSpace(string(arch)))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	app, err := os.ReadFile(filepath.Join(dir, "app"))
	must(t, err)
	return app
}

// The real app and a real Postgres, where the tables are not in the schema public.
func TestTablesInAnotherSchema(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	query := s.Postgres("postgres:17-alpine", "5433")
	query("postgres", "CREATE ROLE ana LOGIN PASSWORD 'secret'")
	first, second := version(1), version(2)
	apps := map[string][]byte{first: realApp(t, first), second: realApp(t, second)}
	env := s.Shell(`cat "$1/.env"`, s.base)
	for _, c := range []struct{ database, schema, options string }{
		{"own", "ana", ""}, // Postgres takes the schema with the name of the user by itself
		{"path", "app", "?search_path=app"},
	} {
		query("postgres", "CREATE DATABASE "+c.database+" OWNER ana")
		query(c.database, "CREATE SCHEMA "+c.schema+" AUTHORIZATION ana")
		s.Shell(`cd "$1" && bash remote.sh person; pkill -f "[r]un.sh clean"; pkill -xf './app serve'; rm -rf app previous tables stopped releases`, s.base)
		s.Write(s.base+"/.env", env+"DATABASE_URL=postgres://ana:secret@127.0.0.1:5433/"+c.database+c.options+"\nBASE_URL=https://shop.test\nSMTP_URL=smtp://127.0.0.1:25\n"+
			"APP_KEY=MDEyMzQ1Njc4OWFiY2RlZmdoaWprbG1ub3BxcnN0dXY=\n", "600")
		for _, v := range []string{first, second} {
			s.want(0, "uploaded", apps[v], putCommand(v, apps[v]))
			s.want(0, "", nil, "migrate "+v)
			s.want(0, "live: "+v, nil, "activate "+v)
			if st := s.status(); st.App == nil || len(st.MissingTables) != 0 {
				t.Errorf("%s, %s: missing %q", c.database, v, st.MissingTables)
			}
		}
		if got := s.Shell(`cat "$1/tables"`, s.base); !strings.Contains(got, `"`+c.schema+`.goose_db_version"`) {
			t.Errorf("%s: the names are\n%s", c.database, got)
		}
		query(c.database, "DROP TABLE "+c.schema+".customers CASCADE")
		if got := s.status().MissingTables; !slices.Contains(got, c.schema+".customers") || slices.Contains(got, c.schema+".goose_db_version") {
			t.Errorf("%s: missing %q", c.database, got)
		}
		query(c.database, "DROP SCHEMA "+c.schema+" CASCADE; CREATE SCHEMA "+c.schema+" AUTHORIZATION ana")
		if got := s.status().MissingTables; !slices.Contains(got, c.schema+".goose_db_version") || slices.Contains(got, "goose_db_version") {
			t.Errorf("%s: missing %q", c.database, got)
		}
		if stderr := s.failing(2, "migrate "+second); !strings.Contains(stderr, "null restore") {
			t.Errorf("%s: migrate says\n%s", c.database, stderr)
		}
	}
}
