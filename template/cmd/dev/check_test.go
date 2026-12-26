package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

func TestPrerequisites(t *testing.T) {
	const noServer = "postgres://app:s3cret@127.0.0.1:1/app?sslmode=disable"
	server := testkit.ServerURL()
	root := t.TempDir()
	t.Chdir(root)

	t.Setenv("TEST_DATABASE_URL", noServer)
	err := prerequisites(t.Context(), true)
	if err == nil || !strings.Contains(err.Error(), "npm ci --prefix web") || !strings.Contains(err.Error(), "null db up") {
		t.Errorf("error = %v, want both that are missing, with their commands", err)
	}
	if err != nil && strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error shows the password: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "web/node_modules/.bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prerequisites(t.Context(), true); err == nil || !strings.Contains(err.Error(), "TEST_DATABASE_URL") || strings.Contains(err.Error(), "npm ci") {
		t.Errorf("error = %v, want only the database, and the setting", err)
	}
	if err := prerequisites(t.Context(), false); err != nil {
		t.Errorf("error = %v without Go tests to run", err)
	}
	t.Setenv("TEST_DATABASE_URL", server)
	if err := prerequisites(t.Context(), true); err != nil {
		t.Errorf("error = %v with everything there", err)
	}
}

func TestGofmt(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	run := func() (failed int, out string) {
		var b strings.Builder
		only := slices.DeleteFunc(checkSteps(nil), func(s Step) bool { return s.Name != "gofmt" })
		failed, _ = RunSteps(t.Context(), &b, only)
		return failed, b.String()
	}
	write(t, root, "good.go", "package a\n")
	write(t, root, "web/node_modules/p/x.go", "package  a\n")
	if failed, out := run(); failed != 0 {
		t.Fatalf("failed = %d, %s; want 0", failed, out)
	}

	write(t, root, "a/bad.go", "package  a\n")
	write(t, root, "a/testdata/it's bad.go", "package  a\n") // go fmt skips testdata
	failed, out := run()
	if want := `fix: gofmt -w a/bad.go 'a/testdata/it'\''s bad.go'` + "\n"; failed != 1 || !strings.Contains(out, want) {
		t.Errorf("failed = %d, %s; want %s", failed, out, want)
	}

	write(t, root, "broken.go", "package a\nfunc {\n")
	if failed, out := run(); failed != 1 || !strings.Contains(out, "broken.go:2:") || strings.Contains(out, "gofmt -w broken.go") {
		t.Errorf("failed = %d, %s; want the place of the error, and no fix that cannot work", failed, out)
	}
}

func TestChecksOfWhatDidNotChangeAreSkipped(t *testing.T) {
	names := func(c changes) (names []string) {
		for _, s := range stepsFor(c) {
			names = append(names, s.Name)
		}
		return names
	}
	all := []string{"go build", "gofmt", "migrations", "web types", "go vet", "generated files", "go test", "go lint", "web tests", "web lint", "web format", "web build"}
	if got := names(everything); !slices.Equal(got, all) {
		t.Errorf("steps for everything = %q, want %q", got, all)
	}
	if got, want := names(changes{}), []string{"go build", "gofmt", "migrations", "go vet", "generated files"}; !slices.Equal(got, want) {
		t.Errorf("steps without changes = %q, want %q", got, want)
	}
}

func TestOnlyGoChecksNeedTheBuild(t *testing.T) {
	var needy []string
	for _, s := range checkSteps(nil) {
		if s.NeedsBuild {
			needy = append(needy, s.Name)
		}
	}
	if want := []string{"go vet", "generated files", "go test", "go lint"}; !slices.Equal(needy, want) {
		t.Errorf("a broken build leaves out %q, want %q", needy, want)
	}
}

// The build that goes live is not touched, because it may be in use.
func TestWebBuildGoesToATemporaryFolder(t *testing.T) {
	root, tmp := t.TempDir(), t.TempDir()
	t.Chdir(root)
	t.Setenv("TMPDIR", tmp)
	write(t, root, "web/dist/index.html", "live")
	vite := filepath.Join(root, "web/node_modules/.bin/vite")
	run := func(script string) (failed int, out string) {
		write(t, root, "web/node_modules/.bin/vite", "#!/bin/sh\n"+script)
		if err := os.Chmod(vite, 0o700); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		only := slices.DeleteFunc(checkSteps(nil), func(s Step) bool { return s.Name != "web build" })
		failed, _ = RunSteps(t.Context(), &b, only)
		return failed, b.String()
	}

	failed, out := run(`echo "$PWD $*" > "$TMPDIR/called"` + "\n")
	called := read(t, tmp, "called")
	if failed != 0 || !strings.Contains(called, "/web build ") || !strings.Contains(called, "--outDir "+tmp+"/") {
		t.Errorf("failed = %d, %s; called with %q, want a build in web/ into %s", failed, out, called, tmp)
	}
	if err := os.Remove(filepath.Join(tmp, "called")); err != nil {
		t.Fatal(err)
	}
	if failed, out := run("echo 'cannot resolve ./gone' >&2; exit 1\n"); failed != 1 || !strings.Contains(out, "cannot resolve ./gone") {
		t.Errorf("failed = %d, %s; want what Vite says", failed, out)
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) > 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
	if got := read(t, root, "web/dist/index.html"); got != "live" {
		t.Errorf("web/dist/index.html = %q, want it untouched", got)
	}
}

func TestEveryLinterStepNamesItsFix(t *testing.T) {
	for _, s := range checkSteps(nil) {
		if (s.Name == "go lint" || s.Name == "web lint" || s.Name == "web format") && s.Fix == "" {
			t.Errorf("%s names no command that repairs it", s.Name)
		}
	}
}

// --fix repairs few of the findings, so the line must not promise more.
func TestLintFixesSayWhatTheyCanDo(t *testing.T) {
	for _, s := range checkSteps(nil) {
		if strings.HasSuffix(s.Name, " lint") && (!strings.Contains(s.Fix, "what each message above says") || !strings.Contains(s.Fix, "only some")) {
			t.Errorf("%s: fix = %q, want the messages first, and that --fix repairs only some", s.Name, s.Fix)
		}
	}
}

// The main branch does not say in CI what is new, so all packages are checked.
func TestPackageAgeInCI(t *testing.T) {
	project := repository(t, "app")
	write(t, project, "web/package-lock.json", "{}")
	git(t, project, "add", "-A")
	git(t, project, "commit", "-q", "-m", "one")
	for ci, want := range map[string]int{"": 0, "true": 1} {
		t.Setenv("CI", ci)
		if steps, err := packageAgeStep(t.Context()); err != nil || len(steps) != want {
			t.Errorf("CI=%s: %d steps, %v; want %d", ci, len(steps), err, want)
		}
	}
}

// The whole command, for a change that needs few checks.
func TestCheckFast(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	project := repository(t, "app")
	write(t, project, "web/package-lock.json", "{}")
	program(t, filepath.Join(project, "web/node_modules/.bin"), "vite", "")
	git(t, project, "add", "-A")
	git(t, project, "commit", "-q", "-m", "one")
	git(t, project, "checkout", "-q", "-b", "feature")
	write(t, project, "README.md", "")
	if code, stdout, stderr := runIn(t, project, "db", "migrate"); code != 0 {
		t.Fatalf("migrate = %d, %q, %q", code, stdout, stderr)
	}
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	testkit.Exec(t, pool, "UPDATE null_dev_migrations SET sum = 'x' WHERE version = 1")
	kinds := generatedKinds
	defer func() { generatedKinds = kinds }()
	generatedKinds = nil

	code, stdout, stderr := runIn(t, project, "check", "--fast")
	if code != 0 || !strings.HasPrefix(stdout, "changes since ") || !strings.Contains(stdout, "00001_base.sql changed after it was applied") {
		t.Errorf("check = %d, %q, %q; want 0, first what it compared with, and a word about the migration", code, stdout, stderr)
	}
}
