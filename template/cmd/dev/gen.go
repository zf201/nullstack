package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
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
	{"api/openapi.json", makeOpenAPI, openAPIFile},
	{"web client", makeWebClient, webClient},
	{"index of the components", makeUIReadme, uiReadme},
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
// says what it did with each file that was not.
func apply(project, fresh string, kinds []generator) (changed []string, err error) {
	for _, kind := range kinds {
		differences, err := compare(project, fresh, kind)
		if err != nil {
			return changed, err
		}
		for _, d := range differences {
			path, done := filepath.Join(project, d.file), "wrote "
			if d.want == nil {
				done = "removed "
				err = os.Remove(path)
			} else {
				err = writeFile(path, d.want)
			}
			if err != nil {
				return changed, err
			}
			changed = append(changed, done+d.file)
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
	for _, file := range slices.Concat(wanted, present) {
		if err := refuseLinks(project, file); err != nil {
			return nil, err
		}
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

// refuseLinks keeps gen from writing to a place outside the project, or from
// removing a link that somebody made on purpose.
func refuseLinks(project, file string) error {
	for part := file; part != "."; part = path.Dir(part) {
		info, err := os.Lstat(filepath.Join(project, part))
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link, but generated files must be real files in the project", part)
		}
	}
	return nil
}

// makeDatabaseCode runs sqlc on a copy of the SQL files, because it writes next
// to its configuration. sqlc has no way to say "every module", so it runs once for
// each, with the module's name in place of MODULE in sqlc.yaml.
func makeDatabaseCode(ctx context.Context, fresh string) error {
	config, err := os.ReadFile("sqlc.yaml")
	if err != nil {
		return err
	}
	var modules []string
	err = walkProject(".", func(file string, _ os.DirEntry) error {
		if path.Ext(file) != ".sql" {
			return nil
		}
		module, name := path.Split(file)
		if path.Dir(path.Clean(module)) == "internal/modules" && name == "queries.sql" {
			modules = append(modules, path.Clean(module))
		} else if strings.HasPrefix(file, "internal/modules/") && !inTestdata(file) {
			return fmt.Errorf("%s is not used: the SQL of a module belongs in internal/modules/<name>/queries.sql", file)
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(fresh, file), content)
	})
	if err != nil {
		return err
	}

	own := filepath.Join(fresh, "sqlc.yaml")
	for _, module := range modules {
		if err := writeFile(own, bytes.ReplaceAll(config, []byte("MODULE"), []byte(path.Base(module)))); err != nil {
			return err
		}
		if _, err := output(ctx, "", "go", "tool", "-modfile=tools/go.mod", "sqlc", "generate", "-f", own); err != nil {
			// Without the command, which nobody can repeat with the real files.
			said, _, _ := strings.Cut(err.Error(), "\ngo tool ")
			return errors.New(strings.ReplaceAll(said, fresh+string(filepath.Separator), ""))
		}
		if made, err := databaseCode(filepath.Join(fresh, module)); err != nil || len(made) == 0 {
			return errors.Join(err, fmt.Errorf("sqlc wrote no code for %s; sqlc.yaml must say internal/modules/MODULE", module))
		}
	}
	return nil
}

// databaseCode finds the files of sqlc by their first line, so also those of a
// module that is gone.
func databaseCode(root string) (files []string, err error) {
	return markedFiles(root, ".", ".go", "// Code generated by sqlc. DO NOT EDIT.")
}

// markedFiles returns the files below dir that start with the mark of their
// generator. Those written by people are never touched.
func markedFiles(root, dir, extension, mark string) (files []string, err error) {
	err = walkProject(filepath.Join(root, dir), func(name string, _ os.DirEntry) error {
		file := path.Join(dir, name)
		if path.Ext(file) != extension {
			return nil
		}
		content, err := os.ReadFile(filepath.Join(root, file))
		if err == nil && bytes.HasPrefix(content, []byte(mark)) {
			files = append(files, file)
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
	marked, err := webClient(fresh)
	if err != nil {
		return err
	}
	if len(marked) == 0 {
		return errors.New(strings.TrimSpace(string(out)) + "\nopenapi-ts wrote no client")
	}
	// gen and check know the client's files by their first line.
	return walkProject(client, func(name string, _ os.DirEntry) error {
		if !slices.Contains(marked, "web/src/api/"+name) {
			return fmt.Errorf("openapi-ts wrote %s without its usual first line; correct webClient in cmd/dev/gen.go", name)
		}
		return nil
	})
}

func openAPIFile(root string) ([]string, error) { return ifThere(root, "api/openapi.json") }

// makeUIReadme lists what is in web/src/ui, layouts and lib, for whoever writes a page.
func makeUIReadme(ctx context.Context, fresh string) error {
	file := filepath.Join(fresh, "web", "src", "ui", "README.md")
	if err := writeFile(file, nil); err != nil {
		return err
	}
	_, err := output(ctx, "web", "node", "ui-readme.ts", file)
	return err
}

func uiReadme(root string) ([]string, error) { return ifThere(root, "web/src/ui/README.md") }

// ifThere lists a file only if it exists. compare then reports it as missing.
func ifThere(root, file string) ([]string, error) {
	if _, err := os.Lstat(filepath.Join(root, file)); err != nil {
		return nil, nil
	}
	return []string{file}, nil
}

func webClient(root string) ([]string, error) {
	return markedFiles(root, "web/src/api", ".ts", "// This file is auto-generated by @hey-api/openapi-ts")
}

func writeFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}

// createFile is writeFile for a file that must not exist yet.
func createFile(path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // others may read it, as every file of the project
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Close())
}
