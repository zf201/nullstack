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
	if got, err := findChanges(t.Context()); err != nil || !slices.Equal(got.packages, []string{"./..."}) || !got.web {
		t.Errorf("after the first commit = %+v, %v; want everything, which it brought", got, err)
	}
	write(t, project, "NOTES.md", "")
	git(t, project, "add", "-A")
	git(t, project, "commit", "-q", "-m", "two")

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

// A clean tree with commits must not pass without a test.
func TestFastComparesWithTheMainBranch(t *testing.T) {
	project := repository(t, "app")
	commit := func(name, content string) {
		t.Helper()
		write(t, project, name, content)
		git(t, project, "add", "-A")
		git(t, project, "commit", "-q", "-m", name)
	}
	want := func(state, packages, since string) {
		t.Helper()
		got, err := findChanges(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got.packages)
		if strings.Join(got.packages, " ") != packages || !strings.Contains(got.since, since) {
			t.Errorf("%s: %q, compared with %q; want %q and %q", state, got.packages, got.since, packages, since)
		}
	}
	commit("one.md", "")
	commit("above/above.go", "package above\n")
	want("a clean main branch without a server", "x/above", "of the last commit")
	write(t, project, "top/top.go", "package top\n")
	want("a change on it", "x/top", "since the last commit")
	git(t, project, "checkout", "-q", "top/top.go")

	git(t, project, "checkout", "-q", "-b", "feature")
	want("a new branch", "x/above", "of the last commit")
	commit("files/files.go", "package files\n")
	commit("two.md", "")
	want("a clean branch with commits", "x/files", "shared with main")
	write(t, project, "top/new.go", "package top\n")
	write(t, project, "above/staged.go", "package above\n")
	git(t, project, "add", "above")
	want("commits, a staged and a new file", "x/above x/files x/top", "shared with main")
	git(t, project, "stash", "-q", "-u")

	// What others did on the main branch meanwhile is not a change of this one.
	git(t, project, "checkout", "-q", "main")
	commit("tested/tested.go", "package tested\n\nvar X int\n")
	git(t, project, "checkout", "-q", "feature")
	want("a main branch that went on", "x/files", "shared with main")

	git(t, project, "checkout", "-q", "main")
	git(t, project, "update-ref", "refs/remotes/origin/main", "main~1")
	commit("three.md", "")
	want("a main branch that is not pushed", "x/tested", "shared with origin/main")
	commit("top/top.go", "package top\n\nvar X int\n")
	git(t, project, "update-ref", "refs/remotes/origin/main", "main")
	want("a main branch that is pushed", "x/top", "of the last commit")
	git(t, project, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if got := mainBranch(t.Context()); got != "origin/main" {
		t.Errorf("main branch = %q, want the name that people know", got)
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
