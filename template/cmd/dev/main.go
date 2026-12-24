// Command dev holds the project's own commands, for people and agents alike. The
// installed null command runs it: "null check" is "go run ./cmd/dev check".
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type command struct {
	group   string
	name    string
	summary string
	flags   []string
	takes   string // the one argument that is no flag, if it takes one
	help    string // more about it, and an example
	parses  bool   // run reads the arguments itself, because its flags have values
	run     func(ctx context.Context, t *tool, args []string) error
}

// commands are listed by the help in this order.
var commands = []command{
	{group: "Every day", name: "dev", summary: "run the database, the API and the web app, and reload on changes", run: dev, help: `
Starts the database if needed, applies the migrations, and rebuilds the API when
a .go, .sql or go.mod file changes. When a build fails, the old API keeps
running. Ctrl+C stops everything but the database. The ports are PORT and
WEB_PORT in .env. It also stops when the shell that started it ends; to keep it
running then, use nohup.

  null dev
  nohup null dev &`},
	{group: "Every day", name: "check", summary: "run every check, before each commit", flags: []string{"--fast"}, run: check, help: `
Compares the generated files, then runs the linters and all tests, and tries to
build the web app. It changes no file.

  --fast   only test the Go packages that the changes of your branch can affect,
           and skip the web app if nothing in web/ or api/ changed. It compares
           with the last commit shared with the main branch, or with the
           upstream if that is a local branch. Without either, or if nothing
           changed, it runs everything

  null check --fast`},
	{group: "Every day", name: "gen", summary: "generate the database code, api/openapi.json, the web client and the index of the components", run: gen, help: `
Run it after changing a migration, a queries.sql, an operation of the API, or the
comment above a component.

  null gen`},
	{group: "Every day", name: "make module", summary: "write a module from the table to the web page, ready to use", takes: "<name>",
		flags: []string{"--fields", "--belongs-to", "--singular", "--dry-run"}, parses: true, run: makeModule, help: `
Give it a name in the plural and its fields. It writes a migration, queries,
service, API and web pages with their tests, connects them and runs null gen. It
overwrites nothing, and changes nothing if something is wrong. Afterwards the
code is yours: add the rules.

  --fields       name:kind, with spaces between them. A kind is string, text (of
                 several lines), email, int, bool, date, money, or a choice such
                 as open|active|done. A ? at the end means that it may be empty.
                 The first string names the record in lists
  --belongs-to   a module of which each new record needs one
  --singular     if the singular of the name is guessed wrong
  --dry-run      only say which files it would write

  ` + moduleExample},
	{group: "Every day", name: "make migration", summary: "start the next file in db/migrations", takes: "<name>", run: makeMigration, help: `
Gives it the next number, and never changes a file that is there.

  null make migration customer_phone`},
	{group: "Find out", name: "routes", summary: "list the operations of the API and who may call them", run: routes, help: `
Prints method, path, operation and access. It needs no database.

  null routes`},
	{group: "Find out", name: "about", summary: "show versions, settings, migrations and size of the project", flags: []string{"--json"}, run: about, help: `
Changes nothing. Of the settings it only says which are set, never the values.

  --json   for programs; what is not known is null

  null about --json`},
	{group: "Find out", name: "doctor", summary: "check this computer and the project, and say how to repair them", run: doctor, help: `
Changes nothing and uses no network. It ends with exit code 1 if there is a
problem (✗). A warning (!) is no reason to stop: null dev repairs it by itself,
or most commands work without.

  null doctor`},
	{group: "Database, only on this computer", name: "db up", summary: "start the database, and remove what killed test runs left", run: dbUp, help: `
Does nothing if a database already answers at DATABASE_URL.

  null db up`},
	{group: "Database, only on this computer", name: "db migrate", summary: "apply the pending migrations", run: dbMigrate, help: `
  null db migrate`},
	{group: "Database, only on this computer", name: "db reset", summary: "delete all data and migrate from the start", flags: []string{"--yes"}, run: dbReset, help: `
Drops the database that DATABASE_URL names, creates it again and migrates it.
Stop null dev first.

  --yes    do not ask first; required without a terminal

  null db reset --yes`},
	{group: "Database, only on this computer", name: "db shell", summary: "open psql, or run the SQL from standard input", run: dbShell, help: `
Uses the psql of the database container if none is installed.

  echo 'SELECT count(*) FROM customers' | null db shell`},
	{group: "Database, only on this computer", name: "job run", summary: "run a job now, or list the kinds of jobs", takes: "<kind>", run: jobRun, help: `
Without a kind it lists them.

  null job run
  null job run customers.created`},
}

// tool is what every command works with. The current folder is the project's root.
type tool struct {
	in       *os.File
	out, err io.Writer
}

// errReported ends a command that has already said what went wrong.
var errReported = errors.New("failed")

func main() {
	ctx, stop := untilStopped()
	defer stop()
	stdout := &console{w: os.Stdout, color: colorful(os.Stdout), closed: stop}
	stderr := &console{w: os.Stderr, color: colorful(os.Stderr)}

	wd, err := os.Getwd()
	if err == nil {
		wd, err = findRoot(wd)
	}
	if err == nil {
		err = os.Chdir(wd)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		os.Exit(1)
	}
	os.Exit(run(ctx, os.Args[1:], os.Stdin, stdout, stderr))
}

// untilStopped returns a context that ends when the command has to stop: at a
// signal, or when the program that started it is gone. "go run" passes no signal
// on when it is killed. Under nohup, which ignores SIGHUP, the command goes on
// without that program.
func untilStopped() (context.Context, context.CancelFunc) {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	nohup := signal.Ignored(syscall.SIGHUP) // before anything catches it
	if !nohup {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	// Otherwise writing to a closed output ends the program at once, and leaves
	// its children behind. The console stops the command instead.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)

	if !nohup {
		parent := os.Getppid()
		go func() {
			for os.Getppid() == parent {
				time.Sleep(time.Second)
			}
			stop()
		}()
	}
	return ctx, stop
}

// findRoot returns the nearest folder, from dir upwards, that is a project.
func findRoot(dir string) (string, error) {
	for root := dir; ; root = filepath.Dir(root) {
		if isFile(filepath.Join(root, "go.mod")) && isFile(filepath.Join(root, "cmd", "dev", "main.go")) {
			return root, nil
		}
		if root == filepath.Dir(root) {
			return "", fmt.Errorf("%s is not inside a project with these commands", dir)
		}
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// run executes one command and returns the exit code.
func run(ctx context.Context, args []string, stdin *os.File, stdout, stderr io.Writer) int {
	wantsHelp := len(args) == 0
	if len(args) > 0 && args[0] == "help" {
		args, wantsHelp = args[1:], true
	}
	isHelp := func(arg string) bool { return arg == "--help" || arg == "-h" }
	if slices.ContainsFunc(args, isHelp) {
		args, wantsHelp = slices.DeleteFunc(slices.Clone(args), isHelp), true
	}
	if wantsHelp && len(args) == 0 {
		overview(stdout, commands)
		return 0
	}

	words := 1
	family := slices.DeleteFunc(slices.Clone(commands), func(c command) bool { return !strings.HasPrefix(c.name, args[0]+" ") })
	if len(family) > 0 {
		if len(args) == 1 {
			overview(stderr, family)
			return 2
		}
		words = 2
	}
	name := strings.Join(args[:words], " ")
	i := slices.IndexFunc(commands, func(c command) bool { return c.name == name })
	if i < 0 {
		fmt.Fprintf(stderr, "there is no command %q, %s\n", name, suggestion(name))
		return 2
	}
	c, args := commands[i], args[words:]
	if wantsHelp {
		fmt.Fprintf(stdout, "%s: %s\n%s\n", paint(stdout, bold, strings.TrimSpace("null "+c.name+" "+c.takes)), c.summary, c.help)
		return 0
	}
	for i, arg := range args {
		if c.parses {
			break
		}
		takes := c.takes != "" && i == 0 && !strings.HasPrefix(arg, "-")
		if !takes && !slices.Contains(c.flags, arg) {
			fmt.Fprintf(stderr, "null %s does not take %q, see: null %s --help\n", c.name, arg, c.name)
			return 2
		}
	}

	err := c.run(ctx, &tool{in: stdin, out: stdout, err: stderr}, args)
	switch {
	case err == nil:
		return 0
	case ctx.Err() != nil:
		return 130 // as a shell reports Ctrl+C
	case !errors.Is(err, errReported):
		fmt.Fprintln(stderr, paint(stderr, red, strings.TrimSuffix(brief(c.name, err.Error()), "\n")))
	}
	return 1
}

func overview(w io.Writer, commands []command) {
	group := ""
	for _, c := range commands {
		if c.group != group {
			if group != "" {
				fmt.Fprintln(w)
			}
			group = c.group
			fmt.Fprintln(w, paint(w, bold, group))
		}
		fmt.Fprintf(w, "  %-22s %s\n", strings.TrimSpace(c.name+" "+c.takes), c.summary)
	}
	fmt.Fprintln(w, "\nnull <command> --help says more. Without null: go run ./cmd/dev <command>")
}

// suggestion names the command that was probably meant.
func suggestion(name string) string {
	best, distance := "", 3
	for _, c := range commands {
		if d := editDistance(name, c.name); d < distance {
			best, distance = c.name, d
		}
	}
	if best == "" {
		return "see: null help"
	}
	return "did you mean null " + best + "?"
}

// editDistance counts the letters to add, remove or replace to get from a to b.
func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			replace := diagonal
			if a[i] != b[j] {
				replace++
			}
			diagonal = row[j+1]
			row[j+1] = min(replace, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}

// routes asks the app itself, so that the list is always right.
func routes(ctx context.Context, t *tool, _ []string) error {
	out, err := output(ctx, "", "go", "run", "./cmd/app", "routes")
	if err != nil {
		return err
	}
	_, err = t.out.Write(out)
	return err
}
