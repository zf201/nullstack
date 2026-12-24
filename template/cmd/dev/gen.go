package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// generator makes one kind of generated file. It writes to a folder fresh, laid
// out like the project, and so never touches the project itself.
type generator struct {
	name string
	make func(ctx context.Context, fresh string) error
	// files lists the files of this kind below root, whether they are still
	// needed or not.
	files func(root string) ([]string, error)
}

// generatedKinds are in the order in which they depend on each other.
var generatedKinds = []generator{
	{"database code", makeDatabaseCode, databaseCode},
	{"api/openapi.json", makeOpenAPI, func(root string) ([]string, error) { return filesBelow(root, "api") }},
	{"web client", makeWebClient, func(root string) ([]string, error) { return filesBelow(root, "web/src/api") }},
}

// gen writes only what changed, and only after a kind was generated completely.
func gen(ctx context.Context, t *tool, _ []string) error {
	if err := nodeModules(); err != nil {
		return err
	}
	fresh, err := os.MkdirTemp("", "gen-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(fresh)

	changed := 0
	for _, kind := range generatedKinds {
		slow := time.AfterFunc(slowAfter, func() {
			fmt.Fprintf(t.out, "… still generating the %s; the first time builds the tools, which takes minutes\n", kind.name)
		})
		err := kind.make(ctx, fresh)
		slow.Stop()
		if err != nil {
			return fmt.Errorf("%s: %w", kind.name, err)
		}
		files, err := apply(".", fresh, []generator{kind})
		for _, file := range files {
			fmt.Fprintln(t.out, file)
		}
		if err != nil {
			return err
		}
		changed += len(files)
	}
	if changed == 0 {
		fmt.Fprintln(t.out, "everything is up to date")
	}
	return nil
}

// generatedStep fails if stale returns anything.
func generatedStep(stale func(context.Context) ([]string, error)) Step {
	return Step{Name: "generated files", Fix: "null gen", Run: func(ctx context.Context, w io.Writer) error {
		lines, err := stale(ctx)
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
		if err == nil && len(lines) > 0 {
			err = errors.New("generated files must be as null gen writes them")
		}
		return err
	}}
}

// compareGenerated generates everything into a temporary folder.
func compareGenerated(ctx context.Context) (stale []string, err error) {
	fresh, err := os.MkdirTemp("", "check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(fresh)
	for _, kind := range generatedKinds {
		if err := kind.make(ctx, fresh); err != nil {
			return stale, fmt.Errorf("%s: %w", kind.name, err)
		}
		found, err := staleFiles(".", fresh, kind)
		if err != nil {
			return stale, err
		}
		stale = append(stale, found...)
	}
	return stale, nil
}

// staleFiles says what is wrong with the project's generated files.
func staleFiles(project, fresh string, kinds ...generator) (stale []string, err error) {
	for _, kind := range kinds {
		differences, err := compare(project, fresh, kind)
		if err != nil {
			return nil, err
		}
		for _, d := range differences {
			stale = append(stale, d.String())
		}
	}
	return stale, nil
}

// apply makes the project's generated files the same as the fresh ones, and
// returns those it wrote or removed.
func apply(project, fresh string, kinds []generator) (changed []string, err error) {
	for _, kind := range kinds {
		differences, err := compare(project, fresh, kind)
		if err != nil {
			return changed, err
		}
		for _, d := range differences {
			path := filepath.Join(project, d.file)
			if d.want == nil {
				err = os.Remove(path)
			} else if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
				err = os.WriteFile(path, d.want, 0o644)
			}
			if err != nil {
				return changed, err
			}
			changed = append(changed, d.file)
		}
	}
	return changed, nil
}

// difference is a file that is not as it would be generated.
type difference struct {
	file    string
	want    []byte // nil if the file should not exist
	missing bool
}

func (d difference) String() string {
	switch {
	case d.want == nil:
		return d.file + " should not exist"
	case d.missing:
		return d.file + " is missing"
	}
	return d.file + " is out of date"
}

func compare(project, fresh string, kind generator) (differences []difference, err error) {
	wanted, err := kind.files(fresh)
	if err != nil {
		return nil, err
	}
	present, err := kind.files(project)
	if err != nil {
		return nil, err
	}
	for _, file := range wanted {
		want, err := os.ReadFile(filepath.Join(fresh, file))
		if err != nil {
			return nil, err
		}
		got, err := os.ReadFile(filepath.Join(project, file))
		missing := errors.Is(err, os.ErrNotExist)
		if err != nil && !missing {
			return nil, err
		}
		if missing || !bytes.Equal(got, want) {
			differences = append(differences, difference{file: file, want: append([]byte{}, want...), missing: missing})
		}
	}
	for _, file := range present {
		if !slices.Contains(wanted, file) {
			differences = append(differences, difference{file: file})
		}
	}
	return differences, nil
}

// makeDatabaseCode runs sqlc on a copy of the SQL files, because it writes next
// to its configuration.
func makeDatabaseCode(ctx context.Context, fresh string) error {
	copyFile := func(path string) error {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(fresh, path), content)
	}
	if err := copyFile("sqlc.yaml"); err != nil {
		return err
	}
	err := walkProject(".", func(path string, _ os.DirEntry) error {
		if filepath.Ext(path) != ".sql" {
			return nil
		}
		return copyFile(path)
	})
	if err != nil {
		return err
	}
	_, err = output(ctx, "", "go", "tool", "-modfile=tools/go.mod", "sqlc", "generate", "-f", filepath.Join(fresh, "sqlc.yaml"))
	return err
}

// databaseCode finds the files of sqlc by their first line, so also those of a
// module that is gone.
func databaseCode(root string) (files []string, err error) {
	const mark = "// Code generated by sqlc. DO NOT EDIT."
	err = walkProject(root, func(path string, _ os.DirEntry) error {
		if filepath.Ext(path) != ".go" {
			return nil
		}
		content, err := os.ReadFile(filepath.Join(root, path))
		if err == nil && bytes.HasPrefix(content, []byte(mark)) {
			files = append(files, path)
		}
		return err
	})
	return files, err
}

func makeOpenAPI(ctx context.Context, fresh string) error {
	document, err := output(ctx, "", "go", "run", "./cmd/app", "openapi")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(fresh, "api", "openapi.json"), document)
}

func makeWebClient(ctx context.Context, fresh string) error {
	client := filepath.Join(fresh, "web", "src", "api")
	out, err := output(ctx, "web", "node_modules/.bin/openapi-ts",
		"--input", filepath.Join(fresh, "api", "openapi.json"), "--output", client, "--no-log-file")
	if err != nil {
		return err
	}
	// It also exits with 0 when it fails.
	if _, err := os.Stat(client); err != nil {
		return errors.New(strings.TrimSpace(string(out)) + "\nopenapi-ts wrote no client")
	}
	return nil
}

func filesBelow(root, dir string) (files []string, err error) {
	err = walkProject(filepath.Join(root, dir), func(path string, entry os.DirEntry) error {
		if !strings.HasPrefix(entry.Name(), ".") { // such as .DS_Store
			files = append(files, dir+"/"+path)
		}
		return nil
	})
	return files, err
}

func writeFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}
