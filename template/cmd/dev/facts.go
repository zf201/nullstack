package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	appdb "example.com/app/db"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
)

// What doctor and about find out. Nothing here changes anything, or asks another
// computer.

// settingsFacts are the settings of the project, as null dev would read them.
type settingsFacts struct {
	file   string // .env, or the example if null dev would make .env from it
	getenv func(string) string
	err    error // why there are none
}

// findSettings reads what environment in db.go does, but makes no .env.
func findSettings() settingsFacts {
	s := settingsFacts{file: ".env"}
	example := needsDotEnv()
	if example {
		s.file = ".env.example"
	}
	s.getenv, s.err = config.Environment(s.file)
	if getenv := s.getenv; example && s.err == nil {
		s.getenv = func(name string) string {
			if value := getenv(name); value != "" || name != "APP_KEY" {
				return value
			}
			return strings.TrimPrefix(string(withAppKey([]byte("APP_KEY="))), "APP_KEY=") // as in the new .env
		}
	}
	return s
}

// change says where to change a setting: where its value comes from.
func (s settingsFacts) change(name string) string {
	file, _ := config.ReadDotEnv(s.file)
	_, named := file[name]
	_, exported := os.LookupEnv(name)
	switch {
	case exported && named:
		return "unset " + name // then the one in the file counts
	case exported || !isFile(s.file):
		return "change " + name + " in the environment"
	case s.file != ".env":
		return "run null db up, which makes .env, and change " + name + " there"
	}
	return "change " + name + " in .env"
}

// settingNames are all settings that .env.example explains.
func settingNames() ([]string, error) {
	example, err := config.ReadDotEnv(".env.example")
	return slices.Sorted(maps.Keys(example)), err
}

// databaseFacts are what the app's database says of itself.
type databaseFacts struct {
	name    string // with its server, without the user
	version string
	pending []string  // migrations
	changed []finding // what else is to say of them

	problem  string // why the rest is not known
	fix      string
	settings bool // the problem is in the settings
	stopped  bool // nothing answers, so null db up may be all it needs
	passing  bool // it goes away by itself
}

// databaseWait is how long the local database may take to answer. Tests shorten it.
var databaseWait = 3 * time.Second

// findDatabase asks the database, and has an advice for each way in which that can fail.
func findDatabase(ctx context.Context, s settingsFacts) (d databaseFacts) {
	if s.err != nil {
		return databaseFacts{problem: "the settings cannot be read: " + s.err.Error(), settings: true}
	}
	theirs, ours, err := otherDatabase(s.file)
	if err == nil && theirs != "" {
		return databaseFacts{
			problem: fmt.Sprintf("DATABASE_URL leads to two databases: %s in the environment, but %s in %s", theirs, ours, s.file),
			fix:     "unset DATABASE_URL",
		}
	}
	change := s.change("DATABASE_URL")
	address := s.getenv("DATABASE_URL")
	if address == "" {
		return databaseFacts{problem: "DATABASE_URL is not set", settings: true}
	}
	local, err := db.ParseLocal(address)
	if err != nil {
		return databaseFacts{problem: err.Error(), fix: change}
	}

	limited, cancel := context.WithTimeout(ctx, databaseWait)
	defer cancel()
	d.name = db.Describe(address)
	if d.version, err = db.ServerVersion(limited, address); err == nil {
		var files migrations
		if files, err = readMigrations(appdb.Migrations); err == nil {
			d.pending, d.changed, err = askMigrations(limited, address, files)
		}
	}
	refused, answered := errors.AsType[*pgconn.PgError](err)
	const noDatabase, startsOrStops, loginClass, again = "3D000", "57P03", "28", "try again in a moment"
	switch {
	case err == nil:
	case answered && refused.Code == noDatabase:
		d.problem, d.fix = refused.Message, "null db reset"
	case answered && refused.Code == startsOrStops:
		d.problem, d.fix, d.passing = refused.Message, again, true
	case answered:
		d.problem = "it refuses: " + refused.Message
		if strings.HasPrefix(refused.Code, loginClass) {
			d.fix = change
		}
	case errors.Is(err, syscall.ECONNREFUSED):
		d.problem, d.fix, d.stopped = fmt.Sprintf("nothing answers on %s:%s", local.Host, local.Port), "null db up", true
	case errors.Is(err, context.DeadlineExceeded) && d.version != "":
		d.problem, d.fix, d.passing = d.name+" is busy: it does not say which migrations it has", again, true
	case errors.Is(err, context.DeadlineExceeded):
		d.problem = fmt.Sprintf("no Postgres answers on %s:%s, although a program listens there", local.Host, local.Port)
		if user := findPortUser(ctx, local.Port); user.name != "" {
			d.problem += ": " + user.name
		}
		d.fix = "null db up" // which says where the port can be changed
	default: // such as a server without TLS
		d.problem, d.fix = strings.Join(strings.Fields(err.Error()), " "), change
	}
	return d
}

// patience is how long a program may take to answer a simple question.
const patience = 10 * time.Second

var errNoAnswer = fmt.Errorf("no answer within %.0f seconds", patience.Seconds())

// ask returns what a program prints. The error is only the first line of what it
// says when it fails.
func ask(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	out, err := output(ctx, "", args...)
	if ctx.Err() != nil {
		return "", errNoAnswer
	}
	if err != nil {
		return "", errors.New(firstLine(err))
	}
	return strings.TrimSpace(string(out)), nil
}

// firstLine leaves out the line in which Go names the package of a mistake.
func firstLine(err error) string {
	first, rest, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	if strings.Contains(first, "# ") && rest != "" {
		first, _, _ = strings.Cut(rest, "\n")
	}
	return first
}

var errNotDownloaded = errors.New("the Go modules are not downloaded yet")

// offline runs Go without a network. The error is only what Go says went wrong:
// some of its commands also print results when they fail.
func offline(ctx context.Context, args ...string) ([]byte, error) {
	cmd := newCommand(ctx, "", append([]string{"env", "GOPROXY=off", "go"}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := runCommand(cmd)
	if err == nil {
		return stdout.Bytes(), nil
	}
	said := stderr.String()
	if strings.Contains(said, "disabled by GOPROXY=off") {
		return nil, errNotDownloaded
	}
	if said = strings.TrimSpace(said); said != "" {
		err = errors.New(said)
	}
	return nil, err
}

var versionNumber = regexp.MustCompile(`\d+(\.\w+)+\S*`)

// askVersion finds the number in what a program says of its version.
func askVersion(ctx context.Context, args ...string) (string, error) {
	out, err := ask(ctx, args...)
	if err != nil {
		return "", err
	}
	if number := versionNumber.FindString(out); number != "" {
		return number, nil
	}
	return out, nil // such as devel
}
