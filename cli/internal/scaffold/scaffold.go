// Package scaffold makes a new project from the template of nullstack.
package scaffold

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"syscall"
	"unicode/utf8"
)

// versionFile says in a project which version of nullstack it came from.
const versionFile = ".nullstack-version"

var emptyAppKey = regexp.MustCompile(`(?m)^APP_KEY=$`)

// withAppKey writes a new random key into the content of .env.example, which has none.
// null dev does the same in a clone of the project.
func withAppKey(example []byte) []byte {
	key := make([]byte, 32)
	rand.Read(key) // never fails
	return emptyAppKey.ReplaceAllLiteral(example, []byte("APP_KEY="+base64.StdEncoding.EncodeToString(key)))
}

// Options say what to make.
type Options struct {
	Name    string
	Module  string // the module path of the Go code; Name if empty
	Dir     string // the project's folder; Name in the current folder if empty
	Version string // the version of nullstack that the template is from
}

// Made is what the person who asked for a project wants to know of it.
type Made struct {
	Title  string   // what the app calls itself
	Port   string   // of its database
	Commit string   // the first one; empty if there is none
	Git    []string // why there is no commit
	Tools  []string // what the project still needs on this computer
}

// Create makes the project from the template src. The folder appears complete, or
// not at all.
func Create(ctx context.Context, src fs.FS, o Options) (made Made, err error) {
	if err := o.Check(); err != nil {
		return made, err
	}
	target, err := filepath.Abs(o.dir())
	if err != nil {
		return made, err
	}
	if mod, err := fs.ReadFile(src, "go.mod"); err != nil || !bytes.HasPrefix(mod, []byte("module "+templateModule+"\n")) {
		return made, errors.New("the source is not the template of nullstack")
	}
	// All names first: the project may be made inside the template's folder.
	files, err := list(ctx, src)
	if err != nil {
		return made, err
	}
	renamed, err := o.renames()
	if err != nil {
		return made, err
	}

	// Next to the target, so that it can be renamed to it.
	work, err := os.MkdirTemp(filepath.Dir(target), "."+o.Name+"-")
	if err != nil {
		return made, err
	}
	defer os.RemoveAll(work)
	dir := filepath.Join(work, o.Name)
	if err := os.Mkdir(dir, 0o777); err != nil {
		return made, err
	}
	for _, f := range files {
		content, err := fs.ReadFile(src, f.name)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return made, err
		}
		if content, err = rename(renamed, f.name, content); err != nil {
			return made, err
		}
		if err := writeFile(filepath.Join(dir, filepath.FromSlash(f.name)), content, f.executable); err != nil {
			return made, err
		}
	}
	if err := writeFile(filepath.Join(dir, versionFile), []byte(o.Version+"\n"), false); err != nil {
		return made, err
	}
	example, err := os.ReadFile(filepath.Join(dir, ".env.example"))
	if err != nil {
		return made, err
	}
	// Only for this user, because of the secrets in it.
	if err := os.WriteFile(filepath.Join(dir, ".env"), withAppKey(example), 0o600); err != nil {
		return made, err
	}

	committed := []string{versionFile} // not .env
	for _, f := range files {
		committed = append(committed, f.name)
	}
	made.Title = title(o.Name)
	if port := databasePort.FindSubmatch(example); port != nil {
		made.Port = string(port[1])
	}
	made.Commit, made.Git = firstCommit(ctx, dir, filepath.Dir(target), committed, o)
	made.Tools = missingTools(ctx, os.DirFS(dir))
	if err := ctx.Err(); err != nil {
		return made, err
	}
	// Unlike os.Rename, this replaces an empty folder. One that was filled in the
	// meantime is an error.
	if err := syscall.Rename(dir, target); err != nil {
		return made, fmt.Errorf("make %s: %w", target, err)
	}
	return made, nil
}

var databasePort = regexp.MustCompile(`(?m)^DATABASE_URL=.*@[^/]*:(\d+)/`)

func (o Options) dir() string {
	if o.Dir != "" {
		return o.Dir
	}
	return o.Name
}

// checkTarget accepts a folder that does not exist, or is empty.
func checkTarget(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s exists already", dir)
	}
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) > 0 {
		err = fmt.Errorf("the folder %s exists already and is not empty\nChoose another name, or empty the folder.", dir)
	}
	return err
}

type file struct {
	name       string
	executable bool
}

// list returns the files of the template that belong into a project.
func list(ctx context.Context, src fs.FS) (files []file, err error) {
	ignored := usuallyIgnored
	err = fs.WalkDir(src, ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return err
		}
		if name != "." && ignored.match(name, entry.IsDir()) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			more, err := readIgnoreFile(src, path.Join(name, ".gitignore"))
			ignored = append(ignored[:len(ignored):len(ignored)], more...)
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s in the template is neither a file nor a folder", name)
		}
		files = append(files, file{name, info.Mode()&0o111 != 0})
		return nil
	})
	return files, err
}

func rename(renamed replacer, name string, content []byte) ([]byte, error) {
	if !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
		return content, nil // a picture, or the like
	}
	content = []byte(renamed.Replace(string(content)))
	if path.Ext(name) != ".go" {
		return content, nil
	}
	// Names of another length change how Go code is aligned.
	content, err := format.Source(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return content, nil
}

func writeFile(file string, content []byte, executable bool) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o777); err != nil {
		return err
	}
	mode := fs.FileMode(0o666) // less what the umask takes away
	if executable {
		mode = 0o777
	}
	return os.WriteFile(file, content, mode)
}
