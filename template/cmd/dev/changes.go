package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
)

// changes is what the changes of a branch can break.
type changes struct {
	packages []string // for go test; none if it has nothing to do
	web      bool
	since    string // what was compared, for people
}

var everything = changes{packages: []string{"./..."}, web: true, since: "everything, because git cannot tell what changed"}

func (c changes) String() string {
	packages := fmt.Sprintf("%d Go packages", len(c.packages))
	switch {
	case slices.Equal(c.packages, everything.packages):
		packages = "all Go packages"
	case len(c.packages) == 1:
		packages = "1 Go package"
	}
	if c.web {
		return ", with tests for " + packages + " and the web app"
	}
	return ", with tests for " + packages + " and not the web app"
}

// findChanges compares the working tree with the commit where this branch left the
// main branch. On the main branch itself that is the last one that was pushed.
// Without such commits it compares with the last commit, and if nothing changed
// since, it takes what that one changed. When it cannot tell what a change
// affects, it returns everything.
func findChanges(ctx context.Context) (changes, error) {
	head := commit(ctx, "HEAD")
	base, since := head, "changes since the last commit, "+head
	if main := mainBranch(ctx); main != "" {
		shared, _ := gitOutput(ctx, "merge-base", "HEAD", main)
		if base = commit(ctx, shared); base != head {
			since = "changes since " + base + ", the last commit shared with " + main
		}
	}
	files, err := changedSince(ctx, base)
	if err == nil && len(files) == 0 {
		since = "changes of the last commit, " + head
		files, err = changedSince(ctx, commit(ctx, "HEAD~1"))
	}
	if err != nil {
		return everything, ctx.Err() // no repository, or no earlier commit
	}
	c := changes{since: since}
	if len(files) == 0 {
		return c, nil
	}
	packages, err := listPackages(ctx)
	if err != nil {
		return everything, ctx.Err()
	}

	direct := map[string]bool{}
	allGo := false
	for _, file := range files {
		inWeb := strings.HasPrefix(file, "web/")
		if inWeb || strings.HasPrefix(file, "api/") {
			c.web = true
		}
		embedded := false
		for _, p := range packages {
			if p.embeds(file) {
				embedded, direct[p.ImportPath] = true, true
			}
		}
		isGo := path.Ext(file) == ".go"
		if embedded || !isGo && (inWeb || path.Ext(file) == ".md" && !inTestdata(file)) {
			continue
		}
		owner, exact := ownerOf(file, packages)
		if isGo && !inTestdata(file) {
			// The boundary test reads packages without importing them.
			for _, p := range packages {
				if p.dir() == "internal/platform" {
					direct[p.ImportPath] = true
				}
			}
		}
		if owner == "" || isGo && !exact && !inTestdata(file) {
			allGo = true // such as go.mod, or a package that is gone
			continue
		}
		direct[owner] = true
	}
	if allGo {
		c.packages = everything.packages
	} else {
		c.packages = affectedBy(direct, packages)
	}
	return c, nil
}

// changedSince lists the files that differ from a commit, also new ones.
func changedSince(ctx context.Context, commit string) ([]string, error) {
	if commit == "" {
		return nil, errors.New("there is no such commit")
	}
	changed, err := gitOutput(ctx, "diff", "--name-only", "--no-renames", "--relative", "-z", commit)
	if err != nil {
		return nil, err
	}
	added, err := gitOutput(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	return strings.FieldsFunc(changed+added, func(r rune) bool { return r == 0 }), err
}

func gitOutput(ctx context.Context, args ...string) (string, error) {
	out, err := output(ctx, "", append([]string{"git"}, args...)...)
	return strings.TrimSuffix(string(out), "\n"), err
}

// commit returns the short name of a commit, or "" if there is none.
func commit(ctx context.Context, ref string) string {
	name, _ := gitOutput(ctx, "rev-parse", "--verify", "--quiet", "--short", ref+"^{commit}")
	return name
}

func inTestdata(file string) bool {
	return slices.Contains(strings.Split(file, "/"), "testdata")
}

// goPackage is a part of what go list prints.
type goPackage struct {
	ImportPath                                  string
	Module                                      struct{ Path string }
	EmbedFiles, TestEmbedFiles, XTestEmbedFiles []string
	Imports, TestImports, XTestImports          []string
}

// dir is the package's folder, relative to the project's root.
func (p goPackage) dir() string {
	return strings.TrimPrefix(strings.TrimPrefix(p.ImportPath, p.Module.Path), "/")
}

func (p goPackage) embeds(file string) bool {
	return slices.ContainsFunc(slices.Concat(p.EmbedFiles, p.TestEmbedFiles, p.XTestEmbedFiles), func(name string) bool {
		return path.Join(p.dir(), name) == file
	})
}

func listPackages(ctx context.Context) ([]goPackage, error) {
	out, err := output(ctx, "", "go", "list", "-e",
		"-json=ImportPath,Module,EmbedFiles,TestEmbedFiles,XTestEmbedFiles,Imports,TestImports,XTestImports", "./...")
	if err != nil {
		return nil, err
	}
	var packages []goPackage
	for d := json.NewDecoder(bytes.NewReader(out)); ; {
		var p goPackage
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			return packages, nil
		} else if err != nil {
			return nil, err
		}
		packages = append(packages, p)
	}
}

// ownerOf returns the package in the file's folder, or else in the nearest one
// above it.
func ownerOf(file string, packages []goPackage) (importPath string, exact bool) {
	own := path.Dir(file)
	for dir := own; ; dir = path.Dir(dir) {
		for _, p := range packages {
			if path.Clean(p.dir()) == dir {
				return p.ImportPath, dir == own
			}
		}
		if dir == "." || dir == "/" {
			return "", false
		}
	}
}

// affectedBy adds the packages that import the direct ones, also through others,
// and those whose tests do.
func affectedBy(direct map[string]bool, packages []goPackage) []string {
	affected := maps.Clone(direct)
	imports := func(paths []string) bool {
		return slices.ContainsFunc(paths, func(p string) bool { return affected[p] })
	}
	for grown := true; grown; {
		grown = false
		for _, p := range packages {
			if !affected[p.ImportPath] && imports(p.Imports) {
				affected[p.ImportPath], grown = true, true
			}
		}
	}
	// Nothing imports a test, so these add no others.
	var tested []string
	for _, p := range packages {
		if affected[p.ImportPath] || imports(p.TestImports) || imports(p.XTestImports) {
			tested = append(tested, p.ImportPath)
		}
	}
	return tested
}

// mainBranch returns the name of the main branch, or "" if there is none.
func mainBranch(ctx context.Context) string {
	// What is on the server comes first: a local main can hold unchecked commits.
	for _, ref := range []string{"origin/HEAD", "origin/main", "origin/master", "main", "master"} {
		if commit(ctx, ref) != "" {
			name, _ := gitOutput(ctx, "rev-parse", "--abbrev-ref", ref) // of origin/HEAD
			return cmp.Or(name, ref)
		}
	}
	return ""
}

// mainLockfile returns web/package-lock.json of the main branch, or nil if there
// is none to compare with.
func mainLockfile(ctx context.Context) []byte {
	main := mainBranch(ctx)
	if main == "" {
		return nil
	}
	content, err := output(ctx, "", "git", "show", main+":./web/package-lock.json")
	if err != nil {
		return nil
	}
	return content
}
