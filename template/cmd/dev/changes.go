package main

import (
	"bytes"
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

// changes is what the changes since the last commit can break.
type changes struct {
	packages []string // for go test; none if it has nothing to do
	web      bool
}

var everything = changes{packages: []string{"./..."}, web: true}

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

// findChanges compares the working tree with the last commit. When it cannot
// tell what a change affects, it returns everything.
func findChanges(ctx context.Context) (changes, error) {
	changed, err := output(ctx, "", "git", "diff", "--name-only", "--no-renames", "--relative", "-z", "HEAD")
	if err != nil {
		return everything, ctx.Err() // no commit yet, or no repository
	}
	added, err := output(ctx, "", "git", "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return everything, ctx.Err()
	}
	files := strings.FieldsFunc(string(changed)+string(added), func(r rune) bool { return r == 0 })
	if len(files) == 0 {
		return changes{}, nil
	}
	packages, err := listPackages(ctx)
	if err != nil {
		return everything, ctx.Err()
	}

	var c changes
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

// mainLockfile returns web/package-lock.json of the main branch, or nil if there
// is none to compare with.
func mainLockfile(ctx context.Context) []byte {
	// What is on the server comes first: a local main can hold unchecked commits.
	for _, ref := range []string{"origin/HEAD", "origin/main", "origin/master", "main", "master"} {
		if _, err := output(ctx, "", "git", "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
			continue
		}
		content, err := output(ctx, "", "git", "show", ref+":./web/package-lock.json")
		if err != nil {
			return nil
		}
		return content
	}
	return nil
}
