package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
		failed = RunSteps(t.Context(), &b, only)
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
	all := []string{"go test", "go vet", "go lint", "gofmt", "web types", "web tests", "web lint", "web format"}
	if got := names(everything); !slices.Equal(got, all) {
		t.Errorf("steps for everything = %q, want %q", got, all)
	}
	if got, want := names(changes{}), []string{"go vet", "gofmt"}; !slices.Equal(got, want) {
		t.Errorf("steps without changes = %q, want %q", got, want)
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
func TestGoLintFixSaysWhatItCanDo(t *testing.T) {
	steps := slices.DeleteFunc(checkSteps(nil), func(s Step) bool { return s.Name != "go lint" })
	if len(steps) != 1 || !strings.Contains(steps[0].Fix, "what each message above says") || !strings.Contains(steps[0].Fix, "only some") {
		t.Errorf("fix = %+v, want the messages first, and that --fix repairs only some", steps)
	}
}
