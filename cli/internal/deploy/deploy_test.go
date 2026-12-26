package deploy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, root, name, content string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func inGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_COMMITTER_DATE=2026-12-24T23:30:00-05:00")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

const lockfile = `{"packages": {"": {"version": "1"}, "node_modules/a": {"version": "1.0.0", "integrity": "x"}, "node_modules/other-system": {"version": "1.0.0", "optional": true}}}`

// newRepo makes a repository with a project in a folder of it.
func newRepo(t *testing.T) (top string, r Repo) {
	t.Helper()
	top = t.TempDir()
	root := filepath.Join(top, "shop")
	write(t, root, "go.mod", "module shop\n\ngo 1.26.0\n")
	write(t, root, "cmd/app/main.go", "package main\n\nimport \"shop/web\"\n\nvar version string\n\nfunc main() { panic(version + web.Page) }\n")
	write(t, root, "web/web.go", "package web\n\nimport _ \"embed\"\n\n//go:embed dist/page\nvar Page string\n")
	write(t, root, "web/package.json", "{}")
	write(t, root, "web/package-lock.json", lockfile)
	write(t, root, "web/source", "one")
	write(t, root, "db/migrations/00001_a.sql", "SELECT 1;\n")
	write(t, root, "db/migrations/00002_b.sql", "-- +goose Up\n--  SAFE: nobody reads \x1b[2Jit\nDROP TABLE b;\n-- safe: <why>\n")
	write(t, top, ".gitignore", "node_modules\ndist\nlocal*\n")
	write(t, top, ".gitattributes", "source export-ignore\n") // git archive would leave it out
	inGit(t, top, "init", "-q", "-b", "main")
	inGit(t, top, "add", "-A")
	inGit(t, top, "commit", "-q", "-m", "First")
	write(t, root, "web/node_modules/.package-lock.json", `{"packages": {"node_modules/a": {"version": "1.0.0", "integrity": "x"}}}`)
	return top, Repo{root}
}

func TestCommit(t *testing.T) {
	top, r := newRepo(t)
	ctx := t.Context()
	first, err := r.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := "20261225-043000-" + inGit(t, top, "rev-parse", "HEAD")[:12]; first.Version() != want || !versionForm.MatchString(want) {
		t.Errorf("version %s, want %s", first.Version(), want)
	}
	if files, err := r.Changes(ctx); err != nil || len(files) != 0 {
		t.Errorf("changes = %q, %v", files, err)
	}
	write(t, r.Root, "new", "")
	if files, err := r.Changes(ctx); err != nil || len(files) != 1 {
		t.Errorf("a new file: changes = %q, %v", files, err)
	}
	inGit(t, top, "add", "-A")
	inGit(t, top, "commit", "-q", "-m", "Second \x1b[2J")
	second, err := r.Head(ctx)
	if err != nil || strings.Contains(second.Subject, "\x1b") {
		t.Errorf("Head = %+v, %v", second, err)
	}
	if news, err := r.Between(ctx, first, second); err != nil || len(news) != 1 || news[0] != second {
		t.Errorf("between = %+v, %v", news, err)
	}
	if found, ok := r.Of(ctx, first.Version()); !ok || found != first {
		t.Errorf("Of = %+v, %t", found, ok)
	}
	for _, version := range []string{"", "20260101-000000-abcdef1", "--help"} {
		if _, ok := r.Of(ctx, version); ok {
			t.Errorf("Of(%q) finds a commit", version)
		}
	}
	if pushed, err := r.Pushed(ctx, first); err != nil || pushed {
		t.Errorf("pushed = %t, %v, without a remote repository", pushed, err)
	}
	inGit(t, top, "update-ref", "refs/remotes/origin/main", first.Hash)
	one, _ := r.Pushed(ctx, first)
	two, _ := r.Pushed(ctx, second)
	if !one || two {
		t.Errorf("pushed = %t and %t, want only the first", one, two)
	}

	names, err := r.Migrations(ctx, second)
	if err != nil || !slices.Equal(names, []string{"00001_a.sql", "00002_b.sql"}) {
		t.Errorf("migrations = %q, %v", names, err)
	}
	if reasons, err := r.Safe(ctx, second, "00002_b.sql"); err != nil || !slices.Equal(reasons, []string{"nobody reads [2Jit"}) {
		t.Errorf("safe = %q, %v", reasons, err)
	}
	if _, err := (Repo{t.TempDir()}).Head(ctx); err == nil || !strings.Contains(err.Error(), "git init") {
		t.Errorf("without git: %v", err)
	}
}

// fakeNPM puts what it would build together from the source and what must not count.
func fakeNPM(t *testing.T) {
	bin := t.TempDir()
	write(t, bin, "npm", "#!/bin/sh\nmkdir -p web/dist && echo \"$(cat web/source) $(cat web/local* 2>/dev/null) $VITE_SECRET $NODE_ENV\" > web/dist/page\n")
	if err := os.Chmod(filepath.Join(bin, "npm"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func TestTheSameCommitGivesTheSameBytes(t *testing.T) {
	fakeNPM(t)
	top, r := newRepo(t)
	c, err := r.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	one, err := r.Build(t.Context(), c, "amd64", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Another clone, on another day, with files that are not in the commit.
	clone := filepath.Join(t.TempDir(), "elsewhere")
	inGit(t, top, "clone", "-q", top, clone)
	other := Repo{filepath.Join(clone, "shop")}
	write(t, other.Root, "web/node_modules/.package-lock.json", `{"packages": {"node_modules/a": {"version": "1.0.0", "integrity": "x"}}}`)
	write(t, other.Root, "web/local.env", "ignored by git")
	write(t, other.Root, "cmd/app/local.go", "package main\n\nfunc init() { panic(1) }\n")
	write(t, other.Root, "web/source", "changed while the build runs")
	old := time.Now().Add(-1000 * time.Hour)
	_ = os.Chtimes(filepath.Join(other.Root, "cmd/app/main.go"), old, old)
	t.Setenv("VITE_SECRET", "of this computer")
	t.Setenv("NODE_ENV", "development")
	t.Setenv("GOFLAGS", "-ldflags=-X=main.version=other")
	two, err := other.Build(t.Context(), c, "amd64", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if one.Sum != two.Sum || one.Size == 0 {
		t.Errorf("two builds of a commit differ: %+v and %+v", one, two)
	}
	content, err := os.ReadFile(one.File)
	if err != nil || !strings.Contains(string(content), c.Version()) || strings.Contains(string(content), top) {
		t.Errorf("the binary lacks its version, or has a path of this computer: %v", err)
	}
	if inGit(t, top, "status", "--porcelain") != "" {
		t.Error("the build changed the repository")
	}
}

// With the real web app, where its packages are installed. In CI they are not.
func TestTheTemplateGivesTheSameBytes(t *testing.T) {
	template, err := filepath.Abs("../../../template")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(template, "web/node_modules/.package-lock.json")); err != nil {
		t.Skip("needs npm ci --prefix template/web")
	}
	if testing.Short() {
		t.Skip("takes long")
	}
	r := Repo{template}
	c, err := r.Head(t.Context())
	if err != nil {
		t.Skip(err)
	}
	var sums []string
	for range 2 {
		b, err := r.Build(t.Context(), c, "arm64", t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		sums = append(sums, b.Sum)
	}
	if sums[0] != sums[1] {
		t.Error("two builds of the template differ")
	}
}

func TestBuildFails(t *testing.T) {
	fakeNPM(t)
	top, r := newRepo(t)
	write(t, r.Root, "cmd/app/main.go", "package main\n\nfunc main() { oops() }\n")
	inGit(t, top, "commit", "-q", "-a", "-m", "Bad")
	c, _ := r.Head(t.Context())
	if _, err := r.Build(t.Context(), c, "amd64", t.TempDir()); err == nil || !strings.Contains(err.Error(), "undefined: oops") {
		t.Errorf("err = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Build(ctx, c, "amd64", t.TempDir()); err != context.Canceled {
		t.Errorf("stopped: %v", err)
	}
	for name, installed := range map[string]string{
		"another version": `{"packages": {"node_modules/a": {"version": "0.9.0", "integrity": "x"}}}`,
		"one too many":    `{"packages": {"node_modules/a": {"version": "1.0.0", "integrity": "x"}, "node_modules/b": {}}}`,
		"one missing":     `{"packages": {}}`,
		"none":            ``,
	} {
		write(t, r.Root, "web/node_modules/.package-lock.json", installed)
		if _, err := r.Build(t.Context(), c, "amd64", t.TempDir()); err == nil || !strings.Contains(err.Error(), "npm ci --prefix web") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// What is not in the commit must not get into its version.
func TestOnlyTheCommitIsBuilt(t *testing.T) {
	fakeNPM(t)
	top, r := newRepo(t)
	build := func(subject string) error {
		t.Helper()
		inGit(t, top, "add", "-A")
		inGit(t, top, "commit", "-q", "--allow-empty", "-m", subject)
		c, err := r.Head(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.Build(t.Context(), c, "amd64", t.TempDir())
		return err
	}
	outside := t.TempDir()
	write(t, outside, "go.mod", "module other\n")
	write(t, top, "lib/go.mod", "module lib\n\ngo 1.26.0\n")
	const module = "module shop\n\ngo 1.26.0\n"
	for name, c := range map[string]struct {
		mod, work string
		refused   bool
	}{
		"a folder of the repository": {module + "replace lib => ../lib\n", "", false},
		"a published version":        {module + "replace a.test/b => a.test/c v1.0.0\n", "", false},
		"a folder above it":          {module + "replace other => ../../other\n", "", true},
		"an absolute folder":         {module + "replace other => " + outside + "\n", "", true},
		"a workspace":                {module, "go 1.26.0\n\nuse (\n\t./shop\n\t./lib\n)\n", false},
		"a workspace that leaves":    {module, "go 1.26.0\n\nuse (\n\t./shop\n\t../other\n)\n", true},
		"its replace":                {module, "go 1.26.0\n\nuse ./shop\n\nreplace other => ../other\n", true},
	} {
		write(t, r.Root, "go.mod", c.mod)
		os.Remove(filepath.Join(top, "go.work"))
		if c.work != "" {
			write(t, top, "go.work", c.work)
		}
		err := build(name)
		if c.refused != (err != nil && strings.Contains(err.Error(), "outside of this repository")) || !c.refused && err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	os.Remove(filepath.Join(top, "go.work"))
	write(t, r.Root, "go.mod", module)
	if err := os.Symlink(outside, filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	write(t, r.Root, "go.mod", module+"replace other => ../link\n")
	if err := build("a link"); err == nil || !strings.Contains(err.Error(), "outside of this repository") {
		t.Errorf("a link that leads out: %v", err)
	}

	os.Remove(filepath.Join(top, "link"))
	write(t, r.Root, "go.mod", module)

	// A link in the commit has only the name of what it leads to.
	write(t, outside, "file.go", "package main\n")
	link := filepath.Join(r.Root, "cmd/app/link.go")
	for target, refused := range map[string]bool{
		filepath.Join(outside, "file.go"): true, "../../../../file.go": true, "../../db/../../../x": true,
		filepath.Join(r.Root, "go.mod"): true, "other.txt": false, "../../go.mod": false,
	} {
		os.Remove(link)
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		err := build("a link to " + target)
		if got := err != nil && strings.Contains(err.Error(), "outside of this repository"); got != refused {
			t.Errorf("a link to %s: %v", target, err)
		}
	}
	os.Remove(link)

	// And so has a package that npm has linked.
	installed := filepath.Join(r.Root, "web/node_modules/a")
	for name, c := range map[string]struct {
		lock, target string
		refused      bool
	}{
		"in the lock file":      {`{"packages": {"node_modules/a": {"resolved": "../../../lib", "link": true}}}`, "", true},
		"a workspace":           {`{"packages": {"node_modules/a": {"resolved": "../../lib", "link": true}}}`, "../../../lib", false},
		"only on this computer": {lockfile, outside, true},
		"into the repository":   {lockfile, "../../../lib", false},
	} {
		write(t, r.Root, "web/package-lock.json", c.lock)
		write(t, r.Root, "web/node_modules/.package-lock.json", c.lock)
		os.Remove(installed)
		if c.target != "" {
			if err := os.Symlink(c.target, installed); err != nil {
				t.Fatal(err)
			}
		}
		if err := build("package " + name); c.refused != (err != nil && strings.Contains(err.Error(), "outside of this repository")) || !c.refused && err != nil {
			t.Errorf("a linked package, %s: %v", name, err)
		}
	}

	// git replace shows other content under the same hash.
	write(t, r.Root, "db/migrations/00003_c.sql", "SELECT 3;\n")
	inGit(t, top, "add", "-A")
	inGit(t, top, "commit", "-q", "-m", "Real")
	c, _ := r.Head(t.Context())
	inGit(t, top, "replace", "HEAD", "HEAD~1")
	if now, err := r.Head(t.Context()); err != nil || now != c {
		t.Errorf("replaced: %+v, %v; want %+v", now, err, c)
	}
	if names, err := r.Migrations(t.Context(), c); err != nil || len(names) != 3 {
		t.Errorf("migrations of the real commit: %q, %v", names, err)
	}
	inGit(t, top, "replace", "-d", "HEAD")

	if folders, err := r.Submodules(t.Context(), c); err != nil || len(folders) != 0 {
		t.Errorf("submodules: %q, %v", folders, err)
	}
	inGit(t, top, "update-index", "--add", "--cacheinfo", "160000,"+c.Hash+",vendored/lib")
	inGit(t, top, "commit", "-q", "-m", "Submodule")
	c, _ = r.Head(t.Context())
	if folders, err := r.Submodules(t.Context(), c); err != nil || !slices.Equal(folders, []string{"vendored/lib"}) {
		t.Errorf("submodules: %q, %v", folders, err)
	}
}

func TestParseState(t *testing.T) {
	st, err := ParseState(`{"app": {"version": "v", "database": "ok\u001b[2J", "pendingMigrations": null}, "running": true, "live": "v", "previous": null, "releases": ["v"], "alsoRunning": []}`)
	if err != nil || !st.Works("v") || st.Works("w") || st.Previous != "" || st.App.Database != "ok[2J" {
		t.Errorf("state = %+v, %v", st, err)
	}
	if out, _ := json.Marshal(st); !strings.Contains(string(out), `"pendingMigrations":[]`) {
		t.Errorf("a list is null: %s", out)
	}
	if st.AlsoRunning = []string{"w"}; st.Works("v") {
		t.Error("it works with two versions")
	}
	if _, err := ParseState("Welcome!"); err == nil {
		t.Error("accepts something else")
	}
}

func TestVisit(t *testing.T) {
	var status int
	var body, location, page string
	var ofApp bool
	front := http.StatusOK
	content, err := os.ReadFile("../../../template/internal/platform/httpx/proxy.go")
	if err != nil || !strings.Contains(string(content), Refusal) {
		t.Errorf("the template does not say %q: %v", Refusal, err)
	}
	const good, noSecret = `{"ok":true,"version":"v"}`, "This app " + Refusal + "."
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			if ofApp {
				w.Header().Set("Content-Security-Policy", "default-src 'self'")
			}
			w.WriteHeader(front)
			_, _ = w.Write([]byte(page))
			return
		}
		if location != "" {
			w.Header().Set("Location", location)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer site.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for name, c := range map[string]struct {
		status         int
		body, location string
		front          int
		want           Sight
		says           string
		ofApp          bool
		page           string
	}{
		"the version":        {200, good, "", 200, Shown, "", false, ""},
		"another version":    {200, `{"ok":true,"version":"w"}`, "", 200, Broken, "version w", false, ""},
		"another secret":     {200, good, "", 403, Broken, "PROXY_SECRET", false, noSecret},
		"the app wants 401":  {200, good, "", 401, Shown, "", true, ""},
		"the app wants 403":  {200, good, "", 403, Shown, "", true, ""},
		"a server wants 401": {200, good, "", 401, Odd, "/ answers 401", false, ""},
		"a server says 403":  {200, good, "", 403, Odd, "/ answers 403", false, ""},
		"no first page":      {200, good, "", 404, Odd, "/ answers 404", true, ""},
		"a broken page":      {200, good, "", 500, Odd, "/ answers 500", true, ""},
		"the page of null":   {503, "<p>Starting, one moment.</p>", "", 200, Starting, "does not reach", false, ""},
		"an old site":        {404, "not found", "", 200, Elsewhere, "answers 404", false, ""},
		"a redirect":         {301, "", "https://www.example.com/", 200, Elsewhere, "https://www.example.com/", false, ""},
	} {
		status, body, location, front, ofApp, page = c.status, c.body, c.location, c.front, c.ofApp, c.page
		if got, why := Visit(t.Context(), client, site.URL, "v"); got != c.want || !strings.Contains(why, c.says) {
			t.Errorf("%s: %d, %q", name, got, why)
		}
	}
	site.Close()
	if got, why := Visit(t.Context(), client, site.URL, "v"); got != Elsewhere || !strings.Contains(why, "does not answer") {
		t.Errorf("no server: %d, %q", got, why)
	}
}

func TestNewer(t *testing.T) {
	var log []string
	for i := range 100 {
		log = append(log, strings.Repeat("x", i%7)+string(rune('a'+i%26)))
	}
	for name, c := range map[string]struct {
		before, now, want []string
		found             bool
	}{
		"nothing new":        {log[:50], log[:50], []string{}, true},
		"three more":         {log[:50], log[10:53], log[50:53], true},
		"only a few are old": {log[:50], log[47:90], log[50:90], true},
		"too many":           {log[:50], log[60:90], log[60:90], false},
		"the first":          {nil, log[:3], log[:3], true},
		"few lines":          {log[:2], log[:5], log[2:5], true},
	} {
		if got, found := Newer(c.before, c.now); !slices.Equal(got, c.want) || found != c.found {
			t.Errorf("%s: %q, %t", name, got, found)
		}
	}
}

func TestLostDatabase(t *testing.T) {
	for table, want := range map[string]bool{
		"goose_db_version": true, "ana.goose_db_version": true, `"an-A".goose_db_version`: true,
		"old_goose_db_version": false, `"ana.goose_db_version"`: false, "customers": false,
	} {
		if got := (State{Live: "x", MissingTables: []string{"a", table}}).LostDatabase(); got != want {
			t.Errorf("%s: %t, want %t", table, got, want)
		}
	}
}
