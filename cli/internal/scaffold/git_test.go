package scaffold

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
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
	if got := gitOutput(t, dir, "branch", "--show-current"); got != "main" {
		t.Errorf("branch = %q, want main, as the commands and the documentation say", got)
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
	if !hasNote(notes, "user.name", "user.email", "git -C shop commit") {
		t.Errorf("notes = %q, want what to do", notes)
	}
}

// A clone lacks what the first commit lacks. What the user never wants to commit
// elsewhere is part of this project.
func TestCloneIsComplete(t *testing.T) {
	excludes := filepath.Join(t.TempDir(), "ignore")
	write(t, excludes, "dist/\n.env*\n*.json\n.nullstack-version\n")
	src := small()
	src["web/embed.go"] = &fstest.MapFile{Data: []byte("package web\n\nimport \"embed\"\n\n//go:embed all:dist\nvar Files embed.FS\n")}
	src["cmd/dev/main.go"] = &fstest.MapFile{Data: []byte("package main\n\nimport _ \"example.com/app/web\"\n\nfunc main() {}\n")}
	src["web/[x]*.txt"] = &fstest.MapFile{} // not a pattern
	complete := func(t *testing.T, dir, repository, inside string) {
		t.Helper()
		clone := filepath.Join(t.TempDir(), "clone")
		gitOutput(t, dir, "clone", "--quiet", repository, clone)
		clone = filepath.Join(clone, inside)
		want := slices.DeleteFunc(files(t, dir), func(name string) bool { return name == ".env" })
		if got := files(t, clone); !slices.Equal(got, want) {
			t.Errorf("the clone has %q\nwant %q", got, want)
		}
		build := exec.Command("go", "build", "./...")
		build.Dir = clone
		if out, err := build.CombinedOutput(); err != nil {
			t.Errorf("the clone does not build: %v\n%s", err, out)
		}
	}
	settings := "[core]\n\texcludesFile = " + excludes + "\n"

	t.Run("by null", func(t *testing.T) {
		gitConfig(t, identity+settings)
		dir, _ := create(t, src, Options{Name: "shop"})
		complete(t, dir, dir, "")
	})
	t.Run("without identity", func(t *testing.T) {
		gitConfig(t, settings)
		dir, notes := create(t, src, Options{Name: "shop"})
		write(t, filepath.Join(filepath.Dir(dir), "mine.txt"), "")
		gitConfig(t, identity+settings)
		byHand(t, dir, notes)
		complete(t, dir, dir, "")
		onlyEntry(t, filepath.Dir(dir), "mine.txt", "shop")
	})
	t.Run("refused by a hook", func(t *testing.T) {
		hooks := t.TempDir()
		write(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\nexit 1\n")
		os.Chmod(filepath.Join(hooks, "pre-commit"), 0o755)
		gitConfig(t, identity+settings+"\thooksPath = "+hooks+"\n")
		dir, notes := create(t, src, Options{Name: "shop"})
		gitConfig(t, identity+settings)
		byHand(t, dir, notes)
		complete(t, dir, dir, "")
	})
	t.Run("without git", func(t *testing.T) {
		gitConfig(t, identity+settings)
		path := os.Getenv("PATH")
		t.Setenv("PATH", t.TempDir())
		dir, notes := create(t, src, Options{Name: "shop"})
		os.Setenv("PATH", path)
		write(t, filepath.Join(filepath.Dir(dir), "mine.txt"), "")
		byHand(t, dir, notes)
		complete(t, dir, dir, "")
		onlyEntry(t, filepath.Dir(dir), "mine.txt", "shop") // and no .git
	})
	t.Run("in another repository", func(t *testing.T) {
		gitConfig(t, identity+settings)
		outer := t.TempDir()
		gitOutput(t, outer, "init", "--quiet")
		write(t, filepath.Join(outer, ".gitignore"), "dist/\n.env*\n")
		gitOutput(t, outer, "add", ".gitignore")
		gitOutput(t, outer, "commit", "--quiet", "-m", "x")
		write(t, filepath.Join(outer, "untracked.txt"), "")
		write(t, filepath.Join(outer, "ignored.json"), "")
		write(t, filepath.Join(outer, "staged.txt"), "")
		gitOutput(t, outer, "add", "staged.txt")

		dir, notes := create(t, src, Options{Name: "shop", Dir: filepath.Join(outer, "shop")})
		byHand(t, dir, notes)
		complete(t, dir, outer, "shop")
		for _, name := range strings.Fields(gitOutput(t, outer, "show", "--name-only", "--format=", "HEAD")) {
			if !strings.HasPrefix(strings.Trim(name, `"`), "shop/") {
				t.Errorf("%s is in the commit, but not a part of the project", name)
			}
		}
		if got := gitOutput(t, outer, "status", "--porcelain"); got != "A  staged.txt\n?? untracked.txt" {
			t.Errorf("status of the other repository = %q, want its files as they were", got)
		}
	})
}

// byHand runs the command of a note where the user reads it: above the project.
func byHand(t *testing.T, dir string, notes []string) {
	t.Helper()
	for _, note := range notes {
		if _, command, found := strings.Cut(note, "Then: "); found {
			cmd := exec.Command("sh", "-c", command)
			cmd.Dir = filepath.Dir(dir)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: %v\n%s", command, err, out)
			}
			return
		}
	}
	t.Fatalf("notes = %q, want a command", notes)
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
	if !hasNote(notes, "no commits on Fridays", "git -C shop commit") {
		t.Errorf("notes = %q, want what the hook said", notes)
	}
}
