package setup

import (
	"bytes"
	"context"
	"io"
	"regexp"
	"strings"
	"time"
)

// This is the part of null restore on the server. Nothing of it changes the database that the
// app has: a backup goes into another one, and then the app gets the address of that.

// Dump is a backup in the folder backups on the server: a deploy has made it before it applied
// migrations, or a person.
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

// ofDeploy is how the app names the backups of deploys. It deletes old ones of those, and no
// others: see keep.go of the template.
var ofDeploy = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[A-Za-z0-9._-]+\.dump$`)

// ByPerson reports whether it stays until somebody deletes it.
func (d Dump) ByPerson() bool {
	return !ofDeploy.MatchString(d.Name) || strings.HasSuffix(d.Name, ".by-hand.dump")
}

// Contents returns the tables in a dump on the server that have rows of people, each with its
// number of rows in front, the largest first. counted is false if the server could not
// read all of it in time.
func (a *Account) Contents(ctx context.Context, dump string) (rows []string, counted bool, err error) {
	f, err := a.call(ctx, "contents", dump)
	return ofPeople(f["rows"]), f.yes("counted"), err
}

// Present is what a database has now.
type Present struct {
	Host  string   // and port of its address, or ""
	Known bool     // it has answered; without that, no rows say nothing
	Rows  []string // as Contents has them, of the largest tables, but with ? for a number that would take too long
}

// Present asks the database at an address, or the one that the app has if that is empty.
func (a *Account) Present(ctx context.Context, address string) (Present, error) {
	f, err := a.call(ctx, "present", address)
	return Present{f.one("host"), f.yes("known"), ofPeople(f["rows"])}, err
}

// ofPeople leaves out empty tables, and those that the app fills by itself.
func ofPeople(rows []string) (all []string) {
	for _, row := range rows {
		n, table, _ := strings.Cut(row, " ")
		name := table[strings.LastIndex(table, ".")+1:]
		if n != "0" && name != "job_keys" && !strings.HasPrefix(name, "goose_") && !strings.HasPrefix(name, "river_") {
			all = append(all, row)
		}
	}
	return all
}

// byHand is what is left if this server cannot do it.
const byHand = "The way by hand is in the documentation: Backups, The worst day"

// Look is what pg_restore on the server says about a backup, before anything stops.
type Look struct {
	Problem string // why it cannot read it, or ""
	Unsafe  bool   // it is too old to make SQL for psql, which a database that is Older needs
}

// LookBytes is how much of a backup Look needs: the list of what is in it, which is in front.
const LookBytes = 1 << 20

// Look asks about a dump on the server, or if dump is empty, about one of which beginning has
// the first bytes. If that is not enough for an answer, there is no problem.
func (a *Account) Look(ctx context.Context, dump string, beginning []byte) (look Look, err error) {
	var f facts
	if dump != "" {
		f, err = a.call(ctx, "readable", dump)
	} else {
		f, err = a.send(ctx, bytes.NewReader(beginning), "readable", "-")
	}
	if f.one("unreadable") != "" {
		look.Problem = "the pg_restore of this server cannot read this backup. It says:\n" + f.one("unreadable") +
			"\nIf the host has a newer one, name the pg_dump beside it: null env set BACKUP_PG_DUMP. " + byHand
	}
	look.Unsafe = f.yes("unsafe")
	return look, err
}

// TooOld is the problem of a backup that is Unsafe and a database that is Older.
const TooOld = "the pg_restore of this server is too old to load a backup into this older Postgres safely.\nThe host has to update it. " + byHand

// Fit is what the server says about a database for a backup.
type Fit struct {
	Problem string // why it cannot be used, or ""
	Things  int    // tables and the like that are in it; then it cannot be used either
	Same    bool   // it is the one that the app has now
	Older   bool   // pg_restore there makes SQL that it does not know, see Look.Unsafe
}

// TryDatabase asks whether a backup can go into the database at an address, which
// CheckValue has accepted.
func (a *Account) TryDatabase(ctx context.Context, address string) (fit Fit, err error) {
	f, err := a.call(ctx, "try_new", address)
	if err != nil {
		return fit, err
	}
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
		fit.Things, fit.Same, fit.Older = number(fields[4]), f.yes("same"), f.yes("older")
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

// Loaded is what Load leaves in the database.
type Loaded struct {
	Rows  []string // the largest tables, each with the number of its rows in front, or ?
	Empty bool     // the server has looked after a failure: nothing is in it
}

// Load fills the new database from a dump on the server, or from a stream if dump is empty.
// Without Empty, an error does not say what is in the database. The server stops the loading
// when ctx ends or the connection breaks.
func (a *Account) Load(ctx context.Context, token, address, dump string, stream io.Reader, keepJobs bool) (Loaded, error) {
	jobs := "drop"
	if keepJobs {
		jobs = "keep"
	}
	if dump == "" {
		dump = "-"
	}
	f, err := a.attended(ctx, stream, "load", token, address, dump, jobs)
	return Loaded{f["rows"], f.yes("empty")}, err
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
