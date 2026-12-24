package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

// checkSteps are the checks of the code. A new one is one more line. Those with
// Dir web are skipped by --fast when nothing there changed.
func checkSteps(goPackages []string) []Step {
	return []Step{
		{Name: "go test", Cmd: append([]string{"go", "test"}, goPackages...)},
		{Name: "go vet", Cmd: []string{"go", "vet", "./..."}},
		{Name: "gofmt", Run: gofmt, Fix: "go fmt ./..."},
		{Name: "web types", Dir: "web", Cmd: []string{"node_modules/.bin/tsc", "--noEmit"}},
		{Name: "web tests", Dir: "web", Cmd: []string{"node_modules/.bin/vitest", "run"}},
	}
}

func check(ctx context.Context, t *tool, args []string) error {
	affected, scope := everything, ""
	if slices.Contains(args, "--fast") {
		var err error
		if affected, err = findChanges(ctx); err != nil {
			return err
		}
		scope = affected.String()
	}
	if err := prerequisites(ctx, len(affected.packages) > 0); err != nil {
		return err
	}

	begin := time.Now()
	// First, because old generated files often explain the failures that follow.
	total, failed := 1, RunSteps(ctx, t.out, []Step{generatedStep(compareGenerated)})

	steps := slices.DeleteFunc(checkSteps(affected.packages), func(s Step) bool {
		return s.Name == "go test" && len(affected.packages) == 0 || s.Dir == "web" && !affected.web
	})
	age, err := packageAgeStep(ctx)
	if err != nil {
		return err
	}
	steps = append(steps, age...)
	total += len(steps)
	failed += RunSteps(ctx, t.out, steps)

	took := time.Since(begin).Seconds()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case failed > 0:
		fmt.Fprintf(t.out, "\n%s in %.1f s%s\n", paint(t.out, red, fmt.Sprintf("%d of %d checks failed", failed, total)), took, scope)
		return errReported
	}
	fmt.Fprintf(t.out, "%s in %.1f s%s\n", paint(t.out, green, fmt.Sprintf("%d checks passed", total)), took, scope)
	return nil
}

// prerequisites names what is missing and how to get it, instead of letting
// every test fail for the same reason.
func prerequisites(ctx context.Context, needsDatabase bool) error {
	problems := []error{nodeModules()}
	if needsDatabase {
		problems = append(problems, testDatabase(ctx))
	}
	return errors.Join(problems...)
}

func nodeModules() error {
	if _, err := os.Stat("web/node_modules/.bin"); err != nil {
		return errors.New("the web app's packages are not installed, run: npm ci --prefix web")
	}
	return nil
}

func testDatabase(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, testkit.ServerURL())
	if err == nil {
		pool.Close()
		return nil
	}
	if os.Getenv("TEST_DATABASE_URL") != "" {
		return fmt.Errorf("the tests need the database at TEST_DATABASE_URL. Correct it, or unset it and run: null db up\n%w", err)
	}
	return fmt.Errorf("the tests need the database, run: null db up\n%w", err)
}

func gofmt(_ context.Context, w io.Writer) error {
	wrong := 0
	err := walkProject(".", func(path string, _ os.DirEntry) error {
		if filepath.Ext(path) != ".go" {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		formatted, err := format.Source(source)
		if err != nil {
			wrong++
			fmt.Fprintf(w, "%s:%v\n", path, err)
		} else if !bytes.Equal(source, formatted) {
			wrong++
			fmt.Fprintln(w, path)
		}
		return nil
	})
	if err == nil && wrong > 0 {
		err = errors.New("not formatted")
	}
	return err
}

// walkProject visits the project's files, without those of others, the builds
// and hidden folders. Paths are relative to root, with slashes.
func walkProject(root string, visit func(path string, entry os.DirEntry) error) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil // removed in the meantime
			}
			return err
		}
		if entry.IsDir() {
			name := entry.Name()
			if path != root && (name == "node_modules" || name == "dist" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		return visit(filepath.ToSlash(relative), entry)
	})
}
