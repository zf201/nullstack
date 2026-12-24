package main

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %q: %v: %s", args, err, out)
	}
}

// repository makes a git repository with a Go project in its folder sub.
func repository(t *testing.T, sub string) (project string) {
	t.Helper()
	root := t.TempDir()
	project = root + "/" + sub
	write(t, project, "go.mod", "module x\n\ngo 1.27\n")
	write(t, project, "sqlc.yaml", "")
	write(t, project, "base/base.go", "package base\n")
	write(t, project, "middle/middle.go", "package middle\n\nimport _ \"x/base\"\n")
	write(t, project, "top/top.go", "package top\n\nimport _ \"x/middle\"\n")
	write(t, project, "tested/tested.go", "package tested\n")
	write(t, project, "tested/tested_test.go", "package tested\n\nimport _ \"x/middle\"\n")
	write(t, project, "above/above.go", "package above\n\nimport _ \"x/tested\"\n")
	write(t, project, "files/files.go", "package files\n\nimport _ \"embed\"\n\n//go:embed sql\nvar S string\n")
	write(t, project, "files/sql", "")
	write(t, project, "web/app.ts", "")
	write(t, root, "outside.go", "package outside\n")
	git(t, root, "init", "-q", "-b", "main")
	t.Chdir(project)
	return project
}

func TestFastRunsWhatAChangeCanBreak(t *testing.T) {
	project := repository(t, "app")
	got, err := findChanges(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.packages, []string{"./..."}) || !got.web {
		t.Errorf("before the first commit = %+v, want everything", got)
	}
	git(t, project, "add", "-A")
	git(t, project, "commit", "-q", "-m", "one")

	for _, c := range []struct {
		name, file, content string
		packages            string
		web                 bool
	}{
		{"nothing", "", "", "", false},
		{"a package, its importers and those whose tests import them", "base/base.go", "package base\n\nvar X int\n", "x/base x/middle x/tested x/top", false},
		{"a new file", "top/new.go", "package top\n", "x/top", false},
		{"only a test", "tested/tested_test.go", "package tested\n", "x/tested x/above", false},
		{"a file beside the code", "files/sql", "select 1", "x/files", false},
		{"test data", "middle/testdata/x y.txt", "", "x/middle x/tested x/top", false},
		{"text as test data", "middle/testdata/x.md", "", "x/middle x/tested x/top", false},
		{"a file of no package", "sqlc.yaml", "version: 2", "./...", false},
		{"the module", "go.mod", "module x\n\ngo 1.27.5\n", "./...", false},
		{"web", "web/app.ts", "x", "", true},
		{"the API", "api/openapi.json", "{}", "./...", true},
		{"only text", "README.md", "x", "", false},
		{"outside the project", "../outside.go", "package outside\n\nvar X int\n", "", false},
	} {
		if c.file != "" {
			write(t, project, c.file, c.content)
		}
		got, err := findChanges(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got.packages)
		want := strings.Fields(c.packages)
		slices.Sort(want)
		if !slices.Equal(got.packages, want) || got.web != c.web {
			t.Errorf("%s: changes = %+v, want %q and web %t", c.name, got, want, c.web)
		}
		git(t, project, "stash", "-q", "-u")
	}

	git(t, project, "rm", "-q", "-r", "above")
	if got, err := findChanges(t.Context()); err != nil || !slices.Equal(got.packages, []string{"./..."}) {
		t.Errorf("a removed package = %+v, %v; want everything", got, err)
	}
}

func TestFastWithoutGitRunsEverything(t *testing.T) {
	t.Setenv("GIT_CEILING_DIRECTORIES", "/")
	t.Chdir(t.TempDir())
	got, err := findChanges(t.Context())
	if err != nil || !slices.Equal(got.packages, []string{"./..."}) || !got.web {
		t.Errorf("changes = %+v, %v; want everything", got, err)
	}
}

func TestMainBranchLockfile(t *testing.T) {
	project := repository(t, "app")
	if base := mainLockfile(t.Context()); base != nil {
		t.Errorf("before the first commit = %q, want none", base)
	}
	write(t, project, "web/package-lock.json", "one")
	git(t, project, "add", "-A")
	git(t, project, "commit", "-q", "-m", "one")
	git(t, project, "checkout", "-q", "-b", "feature")
	write(t, project, "web/package-lock.json", "two")
	git(t, project, "commit", "-q", "-a", "-m", "two")
	if base := mainLockfile(t.Context()); string(base) != "one" {
		t.Errorf("lockfile of the main branch = %q, want the one before the change", base)
	}
	git(t, project, "branch", "-m", "main", "trunk")
	if base := mainLockfile(t.Context()); base != nil {
		t.Errorf("without a main branch = %q, want none", base)
	}
}

// The boundary test reads packages without importing them, so no import shows
// that a change concerns it.
func TestFastRunsTheBoundaryTestAfterAGoChange(t *testing.T) {
	project := repository(t, "app")
	write(t, project, "internal/platform/boundaries_test.go", "package platform_test\n")
	git(t, project, "add", "-A")
	git(t, project, "commit", "-q", "-m", "one")

	for _, c := range []struct {
		file, content, packages string
	}{
		{"above/above.go", "package above\n", "x/above x/internal/platform"},
		{"middle/testdata/x.txt", "", "x/middle x/tested x/top"},
		{"web/app.ts", "x", ""},
	} {
		write(t, project, c.file, c.content)
		got, err := findChanges(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got.packages)
		want := strings.Fields(c.packages)
		slices.Sort(want)
		if !slices.Equal(got.packages, want) {
			t.Errorf("%s: packages = %q, want %q", c.file, got.packages, want)
		}
		git(t, project, "stash", "-q", "-u")
	}
}
