package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/app/internal/platform/testkit"
)

// aboutGo stands in for Go: go mod edit, go env and go run ./cmd/app routes.
const aboutGo = `case "$1" in
mod) echo '{"Module": {"Path": "example.com/shop"}, "Require": [{"Path": "example.com/lib", "Version": "v1.2.3"}, {"Path": "example.com/other", "Version": "v1.0.0", "Indirect": true}]}';;
env) echo go1.27.5;;
run) echo "GET /a"; echo "POST /b";;
esac`

func aboutJSON(t *testing.T, h healthy) (facts map[string]any, text string) {
	t.Helper()
	code, stdout, stderr := runIn(t, h.root, "about", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("about --json = %d, %q, %q", code, stdout, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &facts); err != nil {
		t.Fatalf("about --json: %v in %s", err, stdout)
	}
	return facts, stdout
}

func TestAbout(t *testing.T) {
	h := newHealthy(t)
	program(t, h.bin, "go", aboutGo)
	write(t, h.root, ".nullstack-version", "v1.2.3\n")
	h.setting(t, "REDIS_URL", "redis://:s3cret@127.0.0.1:1")
	facts, _ := aboutJSON(t, h)
	database := facts["database"].(map[string]any)
	versions := facts["versions"].(map[string]any)
	if versions["postgres"] == nil || !strings.Contains(database["name"].(string), " on 127.0.0.1:") {
		t.Errorf("database = %v, versions = %v; want both known", database, versions)
	}
	delete(versions, "postgres") // that of the server for the tests
	delete(database, "name")
	got, err := json.Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"database":{"pendingMigrations":[],"problem":null},"environment":"development",` +
		`"libraries":{"go":{"example.com/lib":"1.2.3"},"web":{"preact":"11.3.0"}},` +
		`"module":"example.com/shop","modules":["orders"],"name":"Bits \u0026 Bobs","nullstack":"v1.2.3","operations":2,` +
		`"settings":{"APP_KEY":true,"BASE_URL":true,"DATABASE_URL":true,"ENV":true,"PORT":true,"REDIS_URL":true,"SMTP_URL":false,"WEB_PORT":true},` +
		`"versions":{"go":"1.27.5","node":"24.16.0"}}`
	if string(got) != want {
		t.Errorf("facts = %s\nwant    %s", got, want)
	}

	code, stdout, stderr := runIn(t, h.root, "about")
	for _, want := range []string{"Bits & Bobs\n", "v1.2.3\n", "example.com/shop\n", "1: orders\n", "none\n", "  SMTP_URL\n"} {
		if code != 0 || !strings.Contains(stdout, want) {
			t.Errorf("about = %d, %q; want %q in\n%s", code, stderr, want, stdout)
		}
	}
	if strings.Contains(stdout, "s3cret") {
		t.Errorf("about shows the value of a setting:\n%s", stdout)
	}
}

func TestAboutSaysWhatIsNotKnown(t *testing.T) {
	h := newHealthy(t)
	program(t, h.bin, "go", strings.Replace(aboutGo, `run) `, `run) exit 1;; no) `, 1))
	os.Remove(filepath.Join(h.bin, "node"))
	h.setting(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/shop")
	h.setting(t, "ENV", "s3cret") // no value that ENV can have
	facts, text := aboutJSON(t, h)
	versions, database := facts["versions"].(map[string]any), facts["database"].(map[string]any)
	for name, value := range map[string]any{
		"node": versions["node"], "postgres": versions["postgres"], "operations": facts["operations"], "pendingMigrations": database["pendingMigrations"],
	} {
		if value != nil || !strings.Contains(text, `"`+name+`": null`) {
			t.Errorf("%s = %v, want null", name, value)
		}
	}
	if facts["nullstack"] != "unknown" || facts["environment"] != "unknown" || database["problem"] != "nothing answers on 127.0.0.1:1" || strings.Contains(text, "s3cret") {
		t.Errorf("facts = %s, want an unknown version, the problem of the database and no password", text)
	}
	if _, stdout, _ := runIn(t, h.root, "about"); strings.Count(stdout, "unknown") != 5 || strings.Contains(stdout, "s3cret") {
		t.Errorf("about does not say what is unknown:\n%s", stdout)
	}
}

func TestAboutWithoutSettings(t *testing.T) {
	h := newHealthy(t)
	program(t, h.bin, "go", aboutGo)
	write(t, h.root, ".env", h.env+"s3cret\n")
	facts, text := aboutJSON(t, h)
	problem, _ := facts["database"].(map[string]any)["problem"].(string)
	if facts["settings"] != nil || facts["environment"] != "unknown" || facts["operations"] != 2.0 || !strings.Contains(problem, "line 9") || strings.Contains(text, "s3cret") {
		t.Errorf("broken .env: facts = %s", text)
	}

	write(t, h.root, ".env", h.env)
	h.remove(t, ".env.example")
	if facts, text = aboutJSON(t, h); facts["settings"] != nil || facts["environment"] != "development" {
		t.Errorf("no .env.example: facts = %s", text)
	}
	if _, stdout, _ := runIn(t, h.root, "about"); !strings.Contains(stdout, "  not set   unknown\n") {
		t.Errorf("about does not say that the settings are unknown:\n%s", stdout)
	}
}

func TestAboutListsPendingMigrations(t *testing.T) {
	h := newHealthy(t)
	program(t, h.bin, "go", aboutGo)
	h.setting(t, "DATABASE_URL", testkit.EmptyDatabase(t))
	facts, _ := aboutJSON(t, h)
	if pending, _ := facts["database"].(map[string]any)["pendingMigrations"].([]any); len(pending) < 2 || pending[0] != "00001_base.sql" {
		t.Errorf("pending = %v, want the migrations", pending)
	}
}
