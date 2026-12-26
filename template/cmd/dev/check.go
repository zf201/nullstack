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

// golangciLint runs the linter of tools/go.mod on the Go code.
const golangciLint = "go tool -modfile=tools/go.mod golangci-lint run"

// firstTime is what people read while they wait for the linter or the generators.
const firstTime = "the first time builds the tools, which takes minutes"

// checkSteps are the checks of the code. A new one is one more line. Those with
// Dir web are skipped by --fast when nothing there changed. Those that need no
// build use the time until it ends.
func checkSteps(goPackages []string) []Step {
	return []Step{
		{Name: goBuild, Cmd: []string{"go", "build", "./..."}, Fix: "correct what is said above; if only something from a queries.sql is missing: null gen"},
		{Name: "gofmt", Run: gofmt},
		{Name: "migrations", Run: safeMigrations},
		{Name: "web types", Dir: "web", Cmd: []string{"node_modules/.bin/tsc", "--noEmit"}},
		{Name: "go vet", NeedsBuild: true, Cmd: []string{"go", "vet", "./..."}},
		generatedStep(compareGenerated),
		{Name: "go test", NeedsBuild: true, Cmd: append([]string{"go", "test"}, goPackages...)},
		{Name: "go lint", NeedsBuild: true, Cmd: strings.Fields(golangciLint), Fix: "do what each message above says; only some are repaired by: " + golangciLint + " --fix", Slow: firstTime},
		{Name: "web tests", Dir: "web", Cmd: []string{"node_modules/.bin/vitest", "run"}},
		{Name: "web lint", Dir: "web", Cmd: []string{"node_modules/.bin/eslint", "--max-warnings=0", "."}, Fix: "do what each message above says; only some are repaired by: npm run lint --prefix web -- --fix"},
		{Name: "web format", Dir: "web", Cmd: []string{"node_modules/.bin/prettier", "--check", "."}, Fix: "npm run format --prefix web"},
		{Name: "web build", Dir: "web", Run: webBuild},
	}
}

// stepsFor are the checks that the changes call for.
func stepsFor(c changes) []Step {
	return slices.DeleteFunc(checkSteps(c.packages), func(s Step) bool {
		onlyForGo := s.Name == "go test" || s.Name == "go lint"
		return onlyForGo && len(c.packages) == 0 || s.Dir == "web" && !c.web
	})
}

// check runs every step, also after one has failed, so that one run shows all there is
// to repair.
func check(ctx context.Context, t *tool, args []string) error {
	affected, scope := everything, ""
	if slices.Contains(args, "--fast") {
		var err error
		if affected, err = findChanges(ctx); err != nil {
			return err
		}
		fmt.Fprintln(t.out, affected.since)
		scope = affected.String()
	}
	if err := prerequisites(ctx, len(affected.packages) > 0); err != nil {
		return err
	}

	begin := time.Now()
	steps := stepsFor(affected)
	age, err := packageAgeStep(ctx)
	if err != nil {
		return err
	}
	steps = append(steps, age...)
	total := len(steps)
	failed, skipped := RunSteps(ctx, t.out, steps)

	warnChangedLocally(ctx, t.out)

	took := time.Since(begin).Seconds()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case failed > 0:
		if skipped > 0 {
			scope = fmt.Sprintf(", %d did not run", skipped) + scope
		}
		fmt.Fprintf(t.out, "\n%s in %.1f s%s\n", paint(t.out, red, fmt.Sprintf("%d of %d checks failed", failed, total)), took, scope)
		return errReported
	}
	fmt.Fprintf(t.out, "\n%s in %.1f s%s\n", paint(t.out, green, fmt.Sprintf("%d checks passed", total)), took, scope)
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

// testDatabase only looks whether the server answers. Each test makes a database of its
// own there.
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

// webBuild builds what goes live, but into a temporary folder: web/dist may be in
// use, and a check changes no file.
func webBuild(ctx context.Context, _ io.Writer) error {
	dir, err := os.MkdirTemp("", "check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	_, err = output(ctx, "web", "node_modules/.bin/vite", "build", "--outDir", dir, "--emptyOutDir")
	return err
}

// gofmt only reports, because a check changes no file.
func gofmt(_ context.Context, w io.Writer) error {
	broken := 0
	fix := "gofmt -w" // not go fmt, which skips testdata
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
			broken++
			fmt.Fprintf(w, "%s:%v\n", path, err)
		} else if !bytes.Equal(source, formatted) {
			fix += " " + shellQuote(path)
			fmt.Fprintln(w, path)
		}
		return nil
	})
	switch {
	case err != nil:
		return err
	case fix != "gofmt -w":
		return fixable{errors.New("not formatted"), fix}
	case broken > 0:
		return errors.New("not valid Go")
	}
	return nil
}

// shellQuote makes a shell read path as one word.
func shellQuote(path string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-", r)
	}
	if !strings.ContainsFunc(path, func(r rune) bool { return !plain(r) }) {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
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
		err = visit(filepath.ToSlash(relative), entry)
		if errors.Is(err, os.ErrNotExist) {
			return nil // as above, or a link to nowhere, as editors leave them
		}
		return err
	})
}
