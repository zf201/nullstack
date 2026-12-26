package setup

import (
	"context"
	"io"
	"strings"
	"time"
)

// This is the part of null restore on the server. Nothing of it changes the database that the
// app has: a backup goes into another one, and then the app gets the address of that.

// Dump is a backup that a deploy has left on the server before it applied migrations.
type Dump struct {
	Name string // of the file in the folder backups
	Size int64
	Made time.Time
}

// Dumps lists them, the newest first.
func (a *Account) Dumps(ctx context.Context) (all []Dump, err error) {
	f, err := a.call(ctx, "dumps")
	for _, line := range f["dump"] {
		if made, rest, ok := strings.Cut(line, " "); ok {
			size, name, _ := strings.Cut(rest, " ")
			seconds, _, _ := strings.Cut(made, ".")
			all = append(all, Dump{name, int64(number(size)), time.Unix(int64(number(seconds)), 0)})
		}
	}
	return all, err
}

// Fit is what the server says about a database for a backup.
type Fit struct {
	Problem string // why it cannot be used, or ""
	Things  int    // tables and the like that are in it; then it cannot be used either
	Same    bool   // it is the one that the app has now
}

// TryDatabase asks whether a backup can go into the database at an address, which
// CheckValue has accepted.
func (a *Account) TryDatabase(ctx context.Context, address string) (fit Fit, err error) {
	f, err := a.call(ctx, "try_new", address)
	if err != nil {
		return fit, err
	}
	const byHand = "The way by hand is in the documentation: Backups, The worst day"
	kind := f.one("database")
	server, _, _ := strings.Cut(f.one("fits"), " ")
	fields := strings.Fields(f.one("fits"))
	switch {
	case kind == "no_psql":
		fit.Problem = "this server has no psql, so null cannot load a backup there. " + byHand
	case f.one("pg_restore") == "":
		fit.Problem = "this server has no pg_restore, so null cannot load a backup there.\nIf the host has one elsewhere, name the pg_dump beside it: null env set BACKUP_PG_DUMP. " + byHand
	case kind == "unknown":
		fit.Problem = "null does not understand this address. It needs the form postgres://user:password@host:5432/name"
	case kind == "silent":
		fit.Problem = "it does not answer at this address"
	case databaseErrors[kind] != "":
		fit.Problem = strings.ReplaceAll(databaseErrors[kind], "in DATABASE_URL", "in this address")
	case len(fields) != 5:
		fit.Problem = "it gives no answer that null understands"
	case number(server) < 130000:
		fit.Problem = "it is older than Postgres 13, which the app needs"
	case fields[2] == "t":
		// A backup can have SQL from somebody who broke in, and a superuser may run programs.
		fit.Problem = "its user is a superuser, with whose rights SQL in a backup could do harm on the server. Take an ordinary user"
	case fields[3] != "t":
		fit.Problem = "its user may not make tables there. Give this user all rights for the database, in the control panel of the host"
	default:
		fit.Things, fit.Same = number(fields[4]), f.yes("same")
	}
	return fit, nil
}

// StopForRestore is Stop. The token is for the next steps, which refuse to go on if somebody
// has started the app since.
func (a *Account) StopForRestore(ctx context.Context) (token string, err error) {
	if err := a.Stop(ctx); err != nil {
		return "", err
	}
	f, err := a.call(ctx, "token")
	return f.one("token"), err
}

// Load fills the new database from a dump on the server, or from a stream if dump is empty.
// An error means that the database is still empty, unless it says "it is loaded". rows are
// the largest tables, each with the number of its rows in front.
func (a *Account) Load(ctx context.Context, token, address, dump string, stream io.Reader, keepJobs bool) (rows []string, err error) {
	jobs := "drop"
	if keepJobs {
		jobs = "keep"
	}
	if dump != "" {
		f, err := a.call(ctx, "load", token, address, dump, jobs)
		return f["rows"], err
	}
	f, err := a.send(ctx, stream, "load", token, address, "-", jobs)
	return f["rows"], err
}

// Upgrade applies the migrations of the live version to the new database.
func (a *Account) Upgrade(ctx context.Context, token, address string) error {
	_, err := a.call(ctx, "upgrade", token, address)
	return err
}

// UseDatabase gives the app the new database, for its next start. old is the file that has
// the address of the one before, or "" if there was none.
func (a *Account) UseDatabase(ctx context.Context, token, address string) (old string, err error) {
	line, err := EnvLine("DATABASE_URL", address)
	if err != nil {
		return "", err
	}
	f, err := a.call(ctx, "save", token, line)
	return f.one("old"), err
}
