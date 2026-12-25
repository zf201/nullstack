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
	repository(t, "app")
	packages, err := listPackages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The boundary test reads packages without importing them, so no import shows
	// that a change concerns it.
	boundary := goPackage{ImportPath: "x/internal/platform"}
	boundary.Module.Path = "x"
	withBoundary := append(slices.Clone(packages), boundary)

	for _, c := range []struct {
		name, file string
		listed     []goPackage
		packages   string
		web        bool
	}{
		{"a package, its importers and those whose tests import them", "base/base.go", packages, "x/base x/middle x/tested x/top", false},
		{"only a test", "tested/tested_test.go", packages, "x/above x/tested", false},
		{"a file beside the code", "files/sql", packages, "x/files", false},
		{"test data", "middle/testdata/x y.txt", packages, "x/middle x/tested x/top", false},
		{"text as test data", "middle/testdata/x.md", packages, "x/middle x/tested x/top", false},
		{"a file of no package", "sqlc.yaml", packages, "./...", false},
		{"the module", "go.mod", packages, "./...", false},
		{"a removed package", "gone/gone.go", packages, "./...", false},
		{"web", "web/app.ts", packages, "", true},
		{"the API", "api/openapi.json", packages, "./...", true},
		{"only text", "README.md", packages, "", false},
		{"Go code beside a boundary test", "above/above.go", withBoundary, "x/above x/internal/platform", false},
		{"test data beside a boundary test", "middle/testdata/x.txt", withBoundary, "x/middle x/tested x/top", false},
		{"web beside a boundary test", "web/app.ts", withBoundary, "", true},
	} {
		got := changesOf([]string{c.file}, c.listed)
		slices.Sort(got.packages)
		if strings.Join(got.packages, " ") != c.packages || got.web != c.web {
			t.Errorf("%s: changes = %+v, want %q and web %t", c.name, got, c.packages, c.web)
		}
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
	const all = "./..."
	want("no commit", all, "git cannot tell")
	commit("one.md", "")
	want("a clean main branch without a server", all, "nothing changed since")
	write(t, project, "top/top.go", "package top\n")
	want("a change on it", "x/top", "the last commit, as there is no other branch")
	git(t, project, "branch", "-q", "other")
	want("a change on it beside another branch", "x/top", "the last commit")
	if got, err := findChanges(t.Context()); err != nil || strings.Contains(got.since, "no other branch") {
		t.Errorf("compared with %q, %v; but there is another branch", got.since, err)
	}
	git(t, project, "branch", "-q", "-m", "main", "trunk")
	want("a change where no branch has the name of a main one", all, "git does not say which branch is the main one")
	git(t, project, "branch", "-q", "-D", "other")
	want("a change on an only branch of any name", "x/top", "the last commit, as there is no other branch")
	git(t, project, "branch", "-q", "-m", "trunk", "main")
	git(t, project, "checkout", "-q", "top/top.go")

	git(t, project, "checkout", "-q", "-b", "feature")
	want("a new branch", all, "nothing changed since")
	commit("files/files.go", "package files\n")
	commit("two.md", "")
	want("a clean branch with commits", "x/files", "shared with main")
	write(t, project, "top/new.go", "package top\n")
	write(t, project, "above/staged.go", "package above\n")
	git(t, project, "add", "above")
	write(t, project, "../outside.go", "package outside\n\nvar X int\n")
	want("commits, a staged and a new file", "x/above x/files x/top", "shared with main")
	git(t, project, "stash", "-q", "-u")

	// What others did on the main branch meanwhile is not a change of this one.
	git(t, project, "checkout", "-q", "main")
	commit("tested/tested.go", "package tested\n\nvar X int\n")
	git(t, project, "update-ref", "refs/remotes/origin/main", "main~1")
	want("a main branch that is not pushed", "x/above x/tested", "shared with origin/main")
	git(t, project, "update-ref", "refs/remotes/origin/main", "main")
	want("a main branch that is pushed", all, "nothing changed since")
	git(t, project, "checkout", "-q", "feature")
	want("a main branch that went on", "x/files", "shared with origin/main")

	// A branch of another one. A file that moved counts in both places.
	git(t, project, "checkout", "-q", "-b", "part")
	git(t, project, "branch", "-q", "--set-upstream-to", "feature")
	git(t, project, "mv", "tested/tested.go", "top/tested.go")
	want("a branch with an upstream", "x/above x/tested x/top", "shared with feature")
	git(t, project, "update-ref", "refs/remotes/origin/mine", "part")
	git(t, project, "config", "remote.origin.url", ".")
	git(t, project, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	git(t, project, "branch", "-q", "--set-upstream-to", "origin/mine")
	want("a branch that is pushed under another name", "x/above x/files x/tested x/top", "shared with origin/main")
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
	git(t, project, "branch", "-m", "main", "master")
	if base := mainLockfile(t.Context()); string(base) != "one" {
		t.Errorf("lockfile of master = %q, want the one before the change", base)
	}
	git(t, project, "update-ref", "refs/remotes/origin/main", "master")
	git(t, project, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if got := mainBranch(t.Context()); got != "origin/main" {
		t.Errorf("main branch = %q, want the one of the server, by the name that people know", got)
	}
	git(t, project, "update-ref", "-d", "refs/remotes/origin/main")
	git(t, project, "branch", "-m", "master", "trunk")
	if base := mainLockfile(t.Context()); base != nil {
		t.Errorf("without a main branch = %q, want none", base)
	}
}
