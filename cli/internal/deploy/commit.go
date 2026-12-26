// Package deploy has what null needs to put a project online, besides asking the person:
// which commit it is, its build, the state of the server, and the lines of its log.
package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/remote"
)

// Commit is what is deployed: never files that are not committed.
type Commit struct {
	Hash    string // complete
	Time    time.Time
	Subject string // printable
}

const versionTime = "20060102-150405"

// Version is the name of the commit on the server. It has the time of the commit and not of
// the build, so a second try of the same commit is the same version. The length of the hash
// is fixed, because that of git depends on the computer.
func (c Commit) Version() string {
	return c.Time.UTC().Format(versionTime) + "-" + c.Hash[:12]
}

// Short is the hash as people use it.
func (c Commit) Short() string { return c.Hash[:7] }

// TimeOf reads the time in the name of a version.
func TimeOf(version string) (time.Time, bool) {
	if len(version) < len(versionTime) {
		return time.Time{}, false
	}
	at, err := time.Parse(versionTime, version[:len(versionTime)])
	return at, err == nil
}

// Repo is the git repository around the folder of a project, which may be a part of it.
type Repo struct{ Root string }

func (r Repo) git(ctx context.Context, args ...string) (string, error) {
	return git(ctx, r.Root, nil, args...)
}

func git(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	// No hooks: reading must not run code. No translated messages. No git replace, which
	// shows other content under the hash of a commit.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = append(append(os.Environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1"), env...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		if text := strings.TrimSpace(remote.Printable(stderr.String())); text != "" {
			err = errors.New(text)
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}

// Head is the commit that is checked out.
func (r Repo) Head(ctx context.Context) (Commit, error) {
	if _, err := r.git(ctx, "rev-parse", "--git-dir"); err != nil {
		if ctx.Err() != nil {
			return Commit{}, ctx.Err()
		}
		return Commit{}, errors.New("this project is not in a git repository, and only what is committed can be deployed: git init, and commit it")
	}
	commits, err := r.log(ctx, "-1", "HEAD")
	if err == nil && len(commits) != 1 {
		err = errors.New("git shows no commit")
	}
	if err != nil {
		if ctx.Err() != nil {
			return Commit{}, ctx.Err()
		}
		return Commit{}, fmt.Errorf("only what is committed can be deployed, and there is no commit yet: %w", err)
	}
	return commits[0], nil
}

func (r Repo) log(ctx context.Context, args ...string) (commits []Commit, err error) {
	// log.showSignature would add lines.
	out, err := r.git(ctx, append([]string{"log", "--no-show-signature", "--no-color", "--format=%H %ct %s"}, args...)...)
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(out) {
		hash, rest, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		seconds, subject, _ := strings.Cut(rest, " ")
		at, err := strconv.ParseInt(seconds, 10, 64)
		if err != nil || len(hash) < 40 {
			return nil, errors.New("git log answers in a way that null does not understand")
		}
		commits = append(commits, Commit{hash, time.Unix(at, 0), remote.Printable(subject)})
	}
	return commits, nil
}

// Changes lists the files that differ from the commit, also new ones.
func (r Repo) Changes(ctx context.Context) (files []string, err error) {
	out, err := r.git(ctx, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	for line := range strings.Lines(out) {
		files = append(files, remote.Printable(strings.TrimSpace(line)))
	}
	return files, err
}

// Pushed reports whether a branch of a remote repository has the commit, as far as this
// computer knows.
func (r Repo) Pushed(ctx context.Context, c Commit) (bool, error) {
	out, err := r.git(ctx, "for-each-ref", "--count=1", "--contains="+c.Hash, "--format=x", "refs/remotes")
	return out != "", err
}

var versionForm = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-([0-9a-f]{7,12})$`)

// Of returns the commit of a version, if this computer has it.
func (r Repo) Of(ctx context.Context, version string) (Commit, bool) {
	m := versionForm.FindStringSubmatch(version)
	if m == nil {
		return Commit{}, false
	}
	commits, err := r.log(ctx, "-1", m[1]+"^{commit}", "--")
	if err != nil || len(commits) != 1 {
		return Commit{}, false
	}
	return commits[0], true
}

// Between lists the commits that to has and from does not, the newest first.
func (r Repo) Between(ctx context.Context, from, to Commit) ([]Commit, error) {
	return r.log(ctx, from.Hash+".."+to.Hash, "--")
}

const migrations = "db/migrations"

// Submodules lists the folders of a commit that are other repositories. Their files are not
// in the commit, so a build would lack them.
func (r Repo) Submodules(ctx context.Context, c Commit) (folders []string, err error) {
	out, err := r.git(ctx, "ls-tree", "-r", "-z", "--full-tree", c.Hash)
	for entry := range strings.SplitSeq(out, "\x00") {
		if about, name, _ := strings.Cut(entry, "\t"); strings.HasPrefix(about, "160000 ") {
			folders = append(folders, remote.Printable(name))
		}
	}
	return folders, err
}

// Migrations lists the files of the migrations in a commit, in their order. The names are as
// they are, because they are compared with those of the server: they may not be printable.
func (r Repo) Migrations(ctx context.Context, c Commit) (names []string, err error) {
	out, err := r.git(ctx, "ls-tree", "--name-only", "-z", c.Hash, migrations+"/")
	for name := range strings.SplitSeq(out, "\x00") {
		if name = filepath.Base(name); strings.HasSuffix(name, ".sql") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, err
}

// As in the check of migrations in a project, which wants such a line for what could break
// the version that still runs.
var safeLine = regexp.MustCompile(`(?im)^\s*--\s*safe:\s*([^\s<].*)$`)

// Safe returns the reasons in the lines with "-- safe:" of a migration.
func (r Repo) Safe(ctx context.Context, c Commit, name string) (reasons []string, err error) {
	out, err := r.git(ctx, "show", c.Hash+":./"+migrations+"/"+name)
	for _, m := range safeLine.FindAllStringSubmatch(out, -1) {
		reasons = append(reasons, strings.TrimSpace(remote.Printable(m[1])))
	}
	return reasons, err
}

// Export writes the files of a commit into folder, and returns where the project is in it.
// So files that git ignores, and changes while the build runs, do not get into it.
func (r Repo) Export(ctx context.Context, c Commit, folder string) (root string, err error) {
	top, err := r.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	below, err := r.git(ctx, "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	top, below = strings.TrimSuffix(top, "\n"), strings.TrimSuffix(below, "\n")
	// An index of its own, so that nothing in the repository changes. Not git archive: it
	// leaves out what .gitattributes says.
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(folder, "index")}
	if _, err := git(ctx, top, env, "read-tree", c.Hash); err != nil {
		return "", err
	}
	if _, err := git(ctx, top, env, "-c", "core.autocrlf=false", "checkout-index", "--all", "--prefix="+filepath.Join(folder, "code")+"/"); err != nil {
		return "", err
	}
	return filepath.Join(folder, "code", filepath.FromSlash(below)), nil
}
