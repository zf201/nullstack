package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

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

func findSettings() settingsFacts {
	s := settingsFacts{file: ".env"}
	if needsDotEnv() {
		s.file = ".env.example"
	}
	s.getenv, s.err = config.Environment(s.file)
	return s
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
	pending []string // migrations

	problem  string // why the rest is not known
	fix      string
	settings bool // the problem is in the settings
	stopped  bool // nothing answers, so null db up may be all it needs
}

func findDatabase(ctx context.Context, s settingsFacts) (d databaseFacts) {
	if s.err != nil {
		return databaseFacts{problem: "the settings cannot be read", settings: true}
	}
	theirs, ours, err := otherDatabase(s.file)
	if err == nil && theirs != "" {
		return databaseFacts{
			problem: fmt.Sprintf("DATABASE_URL leads to two databases: %s in the environment, but %s in %s", theirs, ours, s.file),
			fix:     "unset DATABASE_URL",
		}
	}
	const correct = "correct DATABASE_URL in .env"
	address := s.getenv("DATABASE_URL")
	if address == "" {
		return databaseFacts{problem: "DATABASE_URL is not set", settings: true}
	}
	local, err := db.ParseLocal(address)
	if err != nil {
		return databaseFacts{problem: err.Error(), fix: correct}
	}

	limited, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	d.name = db.Describe(address)
	if d.version, err = db.ServerVersion(limited, address); err == nil {
		d.pending, err = db.Pending(limited, address)
	}
	refused, answered := errors.AsType[*pgconn.PgError](err)
	const noDatabase = "3D000"
	switch {
	case err == nil:
	case answered && refused.Code == noDatabase:
		d.problem, d.fix = refused.Message, "null db reset --yes"
	case answered:
		d.problem, d.fix = "it refuses: "+refused.Message, correct
	case errors.Is(err, syscall.ECONNREFUSED):
		d.problem, d.fix, d.stopped = fmt.Sprintf("nothing answers on %s:%s", local.Host, local.Port), "null db up", true
	case errors.Is(err, context.DeadlineExceeded):
		d.problem = fmt.Sprintf("no Postgres answers on %s:%s, although a program listens there", local.Host, local.Port)
		if user, _ := portUser(ctx, local.Port); user != "" {
			d.problem += ": " + user
		}
		d.fix = "null db up" // which says where the port can be changed
	default: // such as a server without TLS
		d.problem, d.fix = strings.Join(strings.Fields(err.Error()), " "), correct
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
