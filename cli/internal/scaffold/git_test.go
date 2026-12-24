package scaffold

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func hasNote(notes []string, parts ...string) bool {
	return slices.ContainsFunc(notes, func(note string) bool {
		return !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(note, part) })
	})
}

func TestFirstCommit(t *testing.T) {
	gitConfig(t, identity+"[init]\n\tdefaultBranch = trunk\n")
	// As in a hook of git, which must not lead to the repository of that hook.
	other := t.TempDir()
	gitOutput(t, other, "init", "--quiet")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	dir, notes := create(t, small(), Options{Name: "shop"})
	os.Unsetenv("GIT_DIR")

	if got := gitOutput(t, dir, "log", "--format=%an <%ae>|%B"); got != "Ana <ana@example.com>|Start shop from nullstack v1.2.3" {
		t.Errorf("log = %q", got)
	}
	if got := gitOutput(t, dir, "status", "--porcelain"); got != "" {
		t.Errorf("status = %q, want nothing left to commit", got)
	}
	if got := gitOutput(t, dir, "branch", "--show-current"); got != "trunk" {
		t.Errorf("branch = %q, want the user's default", got)
	}
	tracked := strings.Fields(gitOutput(t, dir, "ls-files"))
	if slices.Contains(tracked, ".env") || !slices.Contains(tracked, ".env.example") || !slices.Contains(tracked, versionFile) {
		t.Errorf("tracked = %q, want everything but .env", tracked)
	}
	if hasNote(notes, "commit") {
		t.Errorf("notes = %q, want nothing about the commit", notes)
	}
}

func TestNoCommitWithoutIdentity(t *testing.T) {
	gitConfig(t, "")
	dir, notes := create(t, small(), Options{Name: "shop"})
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Errorf("there is no repository: %v", err)
	}
	if err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Run(); err == nil {
		t.Error("there is a commit by nobody")
	}
	if !hasNote(notes, "user.name", "user.email", "git commit") {
		t.Errorf("notes = %q, want what to do", notes)
	}
}

func TestNoRepositoryWithoutGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir, notes := create(t, small(), Options{Name: "shop"})
	if !hasNote(notes, "git", "https://git-scm.com") {
		t.Errorf("notes = %q, want what to do", notes)
	}
	if read(t, dir, "go.mod") == "" {
		t.Error("go.mod is empty")
	}
}

func TestNoRepositoryInsideAnother(t *testing.T) {
	gitConfig(t, identity)
	outer := t.TempDir()
	gitOutput(t, outer, "init", "--quiet")
	if err := os.Mkdir(filepath.Join(outer, "apps"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, notes := create(t, small(), Options{Name: "shop", Dir: filepath.Join(outer, "apps", "shop")})
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Error("there is a repository inside the other one")
	}
	if !hasNote(notes, "inside the git repository", filepath.Base(outer)) {
		t.Errorf("notes = %q, want why there is no commit", notes)
	}
}

func TestHooksOfTheUserRun(t *testing.T) {
	hooks := t.TempDir()
	hook := filepath.Join(hooks, "pre-commit")
	write(t, hook, "#!/bin/sh\necho no commits on Fridays >&2\nexit 1\n")
	os.Chmod(hook, 0o755)
	gitConfig(t, identity+"[core]\n\thooksPath = "+hooks+"\n")
	dir, notes := create(t, small(), Options{Name: "shop"})
	if err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Run(); err == nil {
		t.Error("the commit was made against the user's hook")
	}
	if !hasNote(notes, "no commits on Fridays", "git commit") {
		t.Errorf("notes = %q, want what the hook said", notes)
	}
}
