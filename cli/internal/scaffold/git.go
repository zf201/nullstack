package scaffold

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// firstCommit makes the project in dir a git repository with one commit, as the
// user would: with their settings and hooks. The project works without, so the
// notes only say what is left to do. parent is where the project will be.
func firstCommit(ctx context.Context, dir, parent string, o Options) (notes []string) {
	if repository := repositoryAround(parent); repository != "" {
		return []string{fmt.Sprintf("It is inside the git repository %s, so it has none of its own, and is not committed yet.", repository)}
	}
	message := fmt.Sprintf("Start %s from nullstack %s", o.Name, o.Version)
	byHand := fmt.Sprintf("git add --all && git commit -m %q", message)
	if _, err := exec.LookPath("git"); err != nil {
		return []string{"There is no first commit, because git is not installed: https://git-scm.com/downloads. Then: git init && " + byHand}
	}
	if _, err := git(ctx, dir, "init", "--quiet"); err != nil {
		return []string{fmt.Sprintf("There is no git repository: %v", err)}
	}
	// Otherwise git may make up an address from the name of the computer.
	for _, ident := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		if _, err := git(ctx, dir, "-c", "user.useConfigOnly=true", "var", ident); err != nil {
			return []string{"There is no first commit, because git does not know who you are. Set it with git config --global user.name and user.email. Then: " + byHand}
		}
	}
	_, err := git(ctx, dir, "add", "--all")
	if err == nil {
		_, err = git(ctx, dir, "commit", "--quiet", "-m", message)
	}
	if err != nil {
		return []string{fmt.Sprintf("There is no first commit: %v\nThen: %s", err, byHand)}
	}
	return nil
}

// repositoryAround returns the nearest folder, from dir upwards, that is a git
// repository.
func repositoryAround(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return dir
		}
		if dir == filepath.Dir(dir) {
			return ""
		}
	}
}

// git runs git in the repository in dir and returns what it prints. The error is
// what it says when it fails.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	// The monitor would keep running for a folder that is renamed or removed.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = dir
	// Set in a hook of another repository, these lead to that one.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_NAMESPACE"}, name)
	})
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	var stdout, all bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &all
	err := cmd.Run()
	if err != nil {
		said := strings.TrimSpace(all.String() + stdout.String())
		return "", fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, said)
	}
	return strings.TrimSpace(stdout.String()), nil
}
