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

// command is one of the commands of null in this project. A new one is an entry in
// commands, and a function run in a file of its own.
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
	{group: "Every day", name: "dev", summary: "run the app, and reload it on changes", flags: []string{"--raw"}, run: dev, help: `
Starts the database if needed, applies the migrations, and rebuilds the API
when a .go, .sql or go.mod file changes. When a build fails, the old API keeps
running. Ctrl+C stops everything but the database. The ports are PORT and
WEB_PORT in .env. It also stops when the shell that started it ends; to keep
it running then, use nohup.

At a terminal the app's log is laid out for people. Its own lines are JSON.

  --raw    show the lines of the log as they are, as in a pipe

  null dev
  nohup null dev &`},
	{group: "Every day", name: "check", summary: "run every check, before each commit", flags: []string{"--fast"}, run: check, help: `
Builds, compares the generated files, runs the linters and all tests, and
tries to build the web app. It changes no file. If the Go code does not build,
the checks that need it do not run. It also refuses migrations with which the
old version of the app would fail while a new one is deployed.

  --fast   only test the Go packages that the changes of your branch can
           affect, and skip the web app if nothing in web/ or api/ changed.
           It compares with the last commit shared with the main branch, or
           with the upstream if that is a local branch. Without either, or if
           nothing changed, it runs everything

  null check --fast`},
	{group: "Every day", name: "gen", summary: "generate database code, OpenAPI and the web client", run: gen, help: `
Run it after changing a migration, a queries.sql, an operation of the API or
the comment above a component, which is in the index web/src/ui/README.md.

  null gen`},
	{group: "Every day", name: "make module", summary: "write a module, from the table to the web page", takes: "<name>",
		flags: []string{"--fields", "--owner", "--belongs-to", "--icon", "--singular", "--dry-run"}, parses: true, run: makeModule, help: `
Give it a name in the plural and its fields. It writes a migration, queries,
service, API and web pages with their tests, and samples, connects them and
runs null gen. It overwrites nothing, and changes nothing if something is
wrong. Afterwards the code is yours: add the rules.

  --fields       name:kind, with spaces between them. A kind is string, text
                 (of several lines), email, int, bool, date, money, or a
                 choice such as open|done. A ? at the end means that it may
                 be empty. The first string names the record in lists. A
                 list shows up to four more: choices, amounts, days, others
  --owner        who may see and change a record: user, only the one who made
                 it, or everyone who signs in. Anyone can sign up
  --belongs-to   a module of which each new record needs one
  --icon         one of web/src/ui/icons.tsx, for the navigation
  --singular     if the singular of the name is guessed wrong
  --dry-run      only say which files it would write

  ` + moduleExample},
	{group: "Every day", name: "make migration", summary: "start the next file in db/migrations", takes: "<name>", run: makeMigration, help: `
Gives it the next number, and never changes a file that is there.

  null make migration customer_phone`},
	{group: "Find out", name: "routes", summary: "list the operations of the API and who may call them", run: routes, help: `
Prints method, path, operation and access. It needs no database.

  null routes`},
	{group: "Find out", name: "about", summary: "show versions, settings, migrations and size", flags: []string{"--json"}, run: about, help: `
Changes nothing. Of the settings it only says which are set, never the values.

  --json   for programs; what is not known is null

  null about --json`},
	{group: "Find out", name: "doctor", summary: "find what is wrong here, and how to repair it", run: doctor, help: `
Changes nothing and uses no network. It ends with exit code 1 if there is a
problem (✗). A warning (!) is no reason to stop: null dev repairs it by
itself, or most commands work without.

  null doctor`},
	{group: "Database, only on this computer", name: "db up", summary: "start the database", run: dbUp, help: `
Does nothing if a database already answers at DATABASE_URL. It also removes
old test databases, left by tests that were killed.

  null db up`},
	{group: "Database, only on this computer", name: "db migrate", summary: "apply the pending migrations", run: dbMigrate, help: `
  null db migrate`},
	{group: "Database, only on this computer", name: "db reset", summary: "delete all data and start again with the samples", flags: []string{"--yes", "--empty"}, run: dbReset, help: `
Drops the database that DATABASE_URL names, creates it again, migrates it and
adds the sample data of db/seed.sql. Stop null dev first.

  --yes    do not ask first; required without a terminal
  --empty  without the sample data

  null db reset --yes`},
	{group: "Database, only on this computer", name: "db seed", summary: "add the sample data of db/seed.sql", run: dbSeed, help: `
Only with ENV=development. null dev does it once by itself, after the first
migrations of a new database.

  null db seed`},
	{group: "Database, only on this computer", name: "db shell", summary: "open psql, or run the SQL from standard input", run: dbShell, help: `
Uses the psql of the database container if none is installed.

  echo 'SELECT count(*) FROM customers' | null db shell`},
	{group: "Database, only on this computer", name: "job run", summary: "run a job now, or list the kinds of jobs", takes: "<kind>", run: jobRun, help: `
Without a kind it lists them.

  null job run
  null job run customers.created`},
	{group: "Backups of the app on the server", name: "backup keygen", summary: "make the key with which backups can be read", flags: []string{"--replace"}, run: backupKeygen, help: `
Saves the private key in a file outside the project, which only you can read,
and prints the public key for the server. The other commands for backups read
that file: the first call makes it, and you fill in where the storage is.

  --replace   make a new key, and keep the old one for the backups there are

  null backup keygen`},
	{group: "Backups of the app on the server", name: "backup list", summary: "list the backups in the storage, the newest first", run: backupList, help: `
  null backup list`},
	{group: "Backups of the app on the server", name: "backup verify", summary: "restore the newest one to test it, and count rows", takes: "<name>", run: backupVerify, help: `
Restores into a database of its own on this computer, shows the tables with
their rows, and drops it. It fails if something is odd, also if the newest
backup is too old. A backup that nobody has restored does not count as one.

  null backup verify`},
	{group: "Backups of the app on the server", name: "backup restore", summary: "load a backup into a new local database", takes: "<name>",
		flags: []string{"--keep-jobs"}, run: backupRestore, help: `
Makes a new database next to the one of DATABASE_URL, which it leaves alone,
and says how to use it and how to delete it.

  --keep-jobs   keep the jobs that were waiting, such as mails not yet sent

  null backup restore daily/<file>`},
	{group: "Backups of the app on the server", name: "backup fetch", summary: "decrypt a backup, for a pg_restore", takes: "<name>",
		flags: []string{"--output"}, parses: true, run: backupFetch, help: `
Writes the plain backup to standard output, for another program; null restore
uses it so. It holds the data of real people: delete the file of --output when
you do not need it any more.

  --output <file>   write a new file that only you can read

  null backup fetch daily/<file> --output shop.dump`},
	{group: "Backups of the app on the server", name: "backup rules", summary: "show when the storage removes old backups", flags: []string{"--set"}, run: backupRules, help: `
The bucket removes old backups itself, by its rules. This needs a key that may
read and change them, which the app's key must not.

  --set   set them, from the days in internal/settings/settings.go

  null backup rules --set`},
}

// tool is what every command works with. The current folder is the project's root.
type tool struct {
	in       *os.File
	out, err io.Writer
}

// errReported ends a command that has already said what went wrong.
var errReported = errors.New("failed")

// main works in the root of the project, from whichever of its folders it was called.
func main() {
	ctx, stop := untilStopped()
	defer stop()
	stdout, stderr := newConsole(os.Stdout, stop), newConsole(os.Stderr, nil)

	wd, err := os.Getwd()
	if err == nil {
		wd, err = findRoot(wd)
	}
	if err == nil {
		err = os.Chdir(wd)
	}
	if err != nil {
		complain(stderr, err.Error())
		os.Exit(1)
	}
	os.Exit(run(ctx, os.Args[1:], os.Stdin, stdout, stderr))
}

// lookForParent is how often. A test shortens it.
var lookForParent = time.Second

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
				time.Sleep(lookForParent)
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
		facts := paint(stdout, faint, "nullstack "+strings.TrimPrefix(madeFrom(), "v"))
		fmt.Fprintf(stdout, "%s   %s\n\n", paint(stdout, bold, pageTitle()), facts)
		overview(stdout, entries(commands))
		fmt.Fprintf(stdout, "\n%s says more. Without null: go run ./cmd/dev <command>\n", paint(stdout, cyan, "null <command> --help"))
		return 0
	}

	words := 1
	family := slices.DeleteFunc(slices.Clone(commands), func(c command) bool { return !strings.HasPrefix(c.name, args[0]+" ") })
	if len(family) > 0 {
		if len(args) == 1 {
			overview(stderr, entries(family))
			return 2
		}
		words = 2
	}
	name := strings.Join(args[:words], " ")
	i := slices.IndexFunc(commands, func(c command) bool { return c.name == name })
	if i < 0 {
		names := []string{"new", "setup", "env", "deploy", "rollback", "restart", "stop", "restore", "status", "logs", "update", "version"} // those of null itself
		for _, c := range commands {
			names = append(names, c.name)
		}
		complain(stderr, fmt.Sprintf("there is no command %q, %s", name, suggestion(name, names)))
		return 2
	}
	c, args := commands[i], args[words:]
	if wantsHelp {
		writeHelp(stdout, strings.TrimSpace("null "+c.name+" "+c.takes), c.summary, c.help)
		return 0
	}
	for i, arg := range args {
		if c.parses {
			break
		}
		takes := c.takes != "" && i == 0 && !strings.HasPrefix(arg, "-")
		if !takes && !slices.Contains(c.flags, arg) {
			complain(stderr, fmt.Sprintf("null %s does not take %q, see: null %s --help", c.name, arg, c.name))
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
		complain(stderr, brief(c.name, err.Error()))
	}
	return 1
}

func entries(commands []command) (list []entry) {
	for _, c := range commands {
		list = append(list, entry{c.group, strings.TrimSpace(c.name + " " + c.takes), c.summary})
	}
	return list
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
