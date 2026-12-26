package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
	"github.com/zf201/nullstack/cli/internal/setup"
)

func restoreCommand(args []string, stdout, stderr io.Writer) int {
	const keepJobs = "--keep-jobs"
	names := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == keepJobs })
	if i := slices.IndexFunc(names, func(name string) bool { return strings.HasPrefix(name, "-") }); i >= 0 {
		return refuse(stderr, "restore", names[i])
	}
	switch {
	case len(names) > 1:
		return refuse(stderr, "restore", names[1])
	case len(names) == 0 && len(args) > 0:
		return refuse(stderr, "restore", args[0])
	case len(names) == 0:
		return onServer("restore", stdout, stderr, false, (*serverCommand).listBackups)
	}
	return onServer("restore", stdout, stderr, true, func(c *serverCommand) error {
		return c.restore(names[0], slices.Contains(args, keepJobs))
	})
}

// listBackups shows both kinds. Each of them can fail without the other: on a bad day one of
// the two may be all that there is.
func (c *serverCommand) listBackups() error {
	fmt.Fprintf(c.out, "%s\n", paint(c.out, bold, "In the storage"))
	if c.settings.UsesBackups {
		binary, err := c.tool()
		if err != nil {
			return err
		}
		done := during(c.out, "asking the storage")
		cmd := c.project(c.ctx, binary, "backup", "list")
		var problem bytes.Buffer
		cmd.Stderr = &problem
		list, err := cmd.Output()
		done()
		if c.ctx.Err() != nil {
			return c.ctx.Err()
		}
		fmt.Fprint(c.out, remote.Printable(string(list)))
		if err != nil { // also if the newest is old
			finding{mark: warn, text: withoutMark(problem.String())}.brief(c.out)
		}
	} else {
		fmt.Fprintln(c.out, "none: UsesBackups is false in internal/settings/settings.go")
	}

	fmt.Fprintf(c.out, "\n%s\n", paint(c.out, bold, "On the server"))
	account, end, err := c.account()
	if err != nil {
		return err
	}
	defer end()
	done := during(c.out, "asking the server")
	dumps, err := account.Dumps(c.ctx)
	done()
	if err != nil {
		return err
	}
	if len(dumps) == 0 {
		fmt.Fprintln(c.out, "none")
	}
	for _, d := range dumps {
		from := "of a deploy, from before its migrations"
		if d.ByPerson() {
			from = "made by a person: nothing deletes it"
		}
		fmt.Fprintf(c.out, "backups/%s   %s   %s old, %s\n", d.Name, fileSize(d.Size), ago(time.Since(d.Made)), from)
	}
	fmt.Fprintf(c.out, "\nTo give the app the data of one of them: %s\nIt shows first what is in one on the server. For one in the storage: null backup verify <name>\n", paint(c.out, cyan, "null restore <name>"))
	return nil
}

// project is a command of the project, which build has made.
func (c *serverCommand) project(ctx context.Context, binary string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = c.root
	cmd.Env = append(os.Environ(), "PWD="+c.root)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// withoutMark is what a command of the project says about a problem, without its ✗.
func withoutMark(text string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(remote.Printable(text)), string(problem)))
}

func fileSize(n int64) string {
	if n < 1e6 {
		return fmt.Sprintf("%d KB", (n+999)/1000)
	}
	return megabytes(n)
}

// A name in the storage, as null backup list prints it, and one on the server. What does not
// look so never gets to the server.
var (
	stored = regexp.MustCompile(`^(daily|weekly|other)/[A-Za-z0-9._-]+-([0-9]{8}T[0-9]{6}Z)-[A-Za-z0-9._-]+\.dump\.age$`)
	kept   = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*\.dump$`)
)

// restoration is one call of null restore.
type restoration struct {
	*session
	account  *setup.Account
	name     string // as the person gave it
	dump     string // the file on the server, or "" if it comes from the storage
	binary   string // the commands of the project
	keepJobs bool
	made     time.Time
	live     string // the version
	address  string // of the new database
	same     bool   // it is the one that the app has already, and it is empty
	unsafe   bool   // see setup.Look
	token    string

	rows    []string // the tables of people in the dump on the server, if they are counted
	counted bool
	present setup.Present // of the database that the app has now
}

// onlyOneTable is where to read about the way that keeps the rest.
const onlyOneTable = `"Only one table is gone" in the documentation, Backups`

// tables is a few of them in one line.
func tables(rows []string) string {
	var all []string
	for _, row := range few(rows, 5) {
		if name, uncounted := strings.CutPrefix(row, "? "); uncounted {
			row = name + " (not counted)"
		}
		all = append(all, row)
	}
	return remote.Printable(strings.Join(all, ", "))
}

// restore loads a backup into a new database, and then gives that to the app. The one that the
// app has never changes, so until the last steps the way back is null restart.
func (c *serverCommand) restore(name string, keepJobs bool) error {
	s, err := c.session()
	if err != nil {
		return err
	}
	defer s.close()
	r := &restoration{session: s, name: name, keepJobs: keepJobs}
	account, end, err := c.account()
	if err != nil {
		return err
	}
	defer end()
	r.account = account
	now, err := account.Standing(c.ctx)
	if err != nil {
		return err
	}
	switch {
	case now.Live == "":
		return errors.New("no version is live, and the backup needs one for its last steps.\nFirst null deploy, also on a new server: its database gets empty tables. Then null restore, with another database that is empty")
	case now.Scripts != server.Scripts():
		return errors.New("nothing was changed. " + sentence(needsSetup(now.Scripts, false)) + ".\nThen null restore")
	case now.WebDiffers:
		return errors.New("nothing was changed. " + sentence(needsSetup(now.Scripts, true)) + ".\nThen null restore")
	}
	r.live = now.Live
	if err := r.find(); err != nil {
		return err
	}
	if err := r.look(); err != nil {
		return err
	}
	r.show()
	if err := r.askDatabase(); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "\n%s\n", "null now stops the app, so that visitors see that it is closed for now. It loads the backup into\nthe new database, applies the migrations of the live version, and starts the app with it.")
	if err := s.confirm("do this on " + s.host()); err != nil {
		return err
	}
	fmt.Fprintln(c.out)
	return r.run()
}

// find makes sure that the backup is there and can be read, before anything stops.
func (r *restoration) find() error {
	if file := strings.TrimPrefix(r.name, "backups/"); kept.MatchString(file) {
		dumps, err := r.account.Dumps(r.ctx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(dumps, func(d setup.Dump) bool { return d.Name == file })
		if i < 0 {
			return fmt.Errorf("there is no backups/%s on the server: null restore lists what there is", file)
		}
		r.dump, r.made = file, dumps[i].Made
		defer during(r.out, "looking at the backup")()
		return r.readable(nil)
	}
	parts := stored.FindStringSubmatch(r.name)
	if parts == nil {
		return errors.New("this is not the name of a backup: null restore lists what there is")
	}
	r.made, _ = time.Parse("20060102T150405Z", parts[2])
	var err error
	if r.binary, err = r.tool(); err != nil {
		return err
	}
	defer during(r.out, "looking at the backup")()
	// Only its beginning. A wrong key or storage shows here.
	ctx, stop := context.WithCancel(r.ctx)
	defer stop()
	plain := r.fetch(ctx)
	beginning := make([]byte, setup.LookBytes)
	n, err := io.ReadFull(plain, beginning)
	if err == nil {
		stop() // there is more, which comes later
	}
	problem := plain.end()
	switch {
	case r.ctx.Err() != nil:
		return r.ctx.Err()
	case err != nil && problem != nil, n == 0:
		return fmt.Errorf("the backup cannot be read, so nothing was changed.\n%w", cmp.Or(problem, err))
	}
	return r.readable(beginning[:n])
}

// readable asks pg_restore on the server about the backup.
func (r *restoration) readable(beginning []byte) error {
	look, err := r.account.Look(r.ctx, r.dump, beginning)
	if err == nil && look.Problem != "" {
		err = errors.New("nothing was changed: " + look.Problem)
	}
	r.unsafe = look.Unsafe
	return err
}

// plainBackup is a backup from the storage, which a command of the project decrypts here
// while it is read. It is never on a disk.
type plainBackup struct {
	*bufio.Reader
	cmd  *exec.Cmd
	said bytes.Buffer
	read atomic.Int64
	err  error // of the start
}

func (r *restoration) fetch(ctx context.Context) *plainBackup {
	p := &plainBackup{cmd: r.project(ctx, r.binary, "backup", "fetch", r.name)}
	p.cmd.Stderr = &p.said
	out, err := p.cmd.StdoutPipe()
	if err == nil {
		err = p.cmd.Start()
	}
	if err != nil {
		p.err, p.Reader = err, bufio.NewReader(strings.NewReader(""))
		return p
	}
	p.Reader = bufio.NewReader(io.TeeReader(out, counter{&p.read}))
	return p
}

type counter struct{ n *atomic.Int64 }

func (c counter) Write(p []byte) (int, error) { c.n.Add(int64(len(p))); return len(p), nil }

// end says whether the whole backup was good.
func (p *plainBackup) end() error {
	if p.err != nil {
		return p.err
	}
	if err := p.cmd.Wait(); err != nil {
		if said := withoutMark(p.said.String()); said != "" {
			return errors.New(said)
		}
		return err
	}
	return nil
}

// look counts what is in the backup and in the database of the app, so that a person can
// compare before anything stops.
func (r *restoration) look() (err error) {
	defer during(r.out, "counting rows")()
	if r.dump != "" {
		if r.rows, r.counted, err = r.account.Contents(r.ctx, r.dump); err != nil {
			return err
		}
	}
	r.present, err = r.account.Present(r.ctx, "")
	return err
}

// show says what a restore means, so that nobody finds out later.
func (r *restoration) show() {
	fmt.Fprintf(r.out, "%s\n\n", paint(r.out, bold, "Restore "+r.serverCommand.name+" on "+r.target.Address))
	line := func(name, text string) { fmt.Fprintf(r.out, "%-12s%s\n", name, text) }
	line("backup", r.name)
	line("made", r.made.Local().Format("2006-01-02 15:04")+", "+ago(time.Since(r.made))+" ago")
	switch {
	case r.dump == "":
		line("contents", "to see its tables and rows first: null backup verify "+r.name)
	case !r.counted:
		line("contents", "not known: the server could not count its rows")
	case len(r.rows) > 0:
		line("contents", tables(r.rows))
	}
	line("app", r.describe(r.live)+", which stays")
	line("database", "a new one, which you name now. If the one of the app has data, that does not change")
	if r.keepJobs {
		line("jobs", "those that were waiting are kept, and run: mails may go out a second time")
	} else {
		line("jobs", "those that were waiting are deleted, so no mail goes out twice")
	}
	fmt.Fprintln(r.out)
	if r.counted && len(r.rows) == 0 {
		r.warn("This backup has no rows of people at all. The first ones of a new app are like that, and one that was made after the data was gone.")
	}
	r.warn("What people have entered since then is not in it.")
	if !r.present.Known {
		r.warn("null could not see what the database of the app still has. What is newer there than the backup is not in the backup.")
	}
	if len(r.present.Rows) > 0 {
		r.warn("The database of the app still has " + tables(r.present.Rows) + ".\nWhat is newer there than the backup is not in the backup.\nIf only one table is gone, do not restore everything: " + onlyOneTable + ".")
	}
	r.warn("If somebody has broken in, take a backup from before that day.")
	address, _ := url.Parse(r.target.Address)
	if r.dump == "" && !strings.Contains(path.Base(r.name), "-"+address.Hostname()+"-") {
		r.warn("The name of this backup has another address than " + address.Hostname() + ". Is it from the right server?")
	}
}

// askDatabase asks for the address of the new database until a backup can go there.
func (r *restoration) askDatabase() error {
	fmt.Fprintf(r.out, "\n%s\n%s\n", "Make a new, empty database in the control panel of the host, and a user with all rights for it.",
		"Then type its address. You do not see what you type. Press Enter alone to stop here.")
	fmt.Fprintln(r.out, paint(r.out, faint, setup.Hint("DATABASE_URL")))
	if r.present.Host != "" {
		fmt.Fprintln(r.out, paint(r.out, faint, "the address that the app has now leads to "+remote.Printable(r.present.Host)))
	}
	for {
		value, err := r.terminal.Hidden(r.ctx, "Address of the new database")
		if err != nil {
			return err
		}
		if value == "" {
			return errStopped
		}
		if err := setup.CheckValue("DATABASE_URL", value); err != nil {
			r.warn(strings.ReplaceAll(err.Error(), "DATABASE_URL", "the address"))
			continue
		}
		done := during(r.out, "asking the database")
		fit, err := r.account.TryDatabase(r.ctx, value)
		done()
		switch {
		case err != nil:
			return err
		case fit.Problem != "":
			r.warn(sentence(fit.Problem) + ".")
			continue
		case fit.Things > 0:
			has := r.present
			if !fit.Same {
				has, _ = r.account.Present(r.ctx, value) // after an error it is not known
			}
			r.warn(r.notEmpty(value, fit, has))
			continue
		}
		if fit.Older && r.unsafe {
			return errors.New("nothing was changed: " + setup.TooOld)
		}
		finding{mark: fine, text: "it answers, and is empty"}.brief(r.out)
		r.address, r.same = value, fit.Same
		return nil
	}
}

// notEmpty says how to make room. null never does that itself.
func (r *restoration) notEmpty(address string, fit setup.Fit, has setup.Present) string {
	text := fmt.Sprintf("This database is not empty: there are %d tables or other things in it. Take another one.", fit.Things)
	if fit.Same {
		text = "This is the database that the app has now. Take another one, so that nothing is lost."
	}
	u, err := url.Parse(address)
	if err != nil {
		return text
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	word := func(s string) string { return shellWord(remote.Printable(s)) }
	psql := fmt.Sprintf("psql -h %s -p %s -U %s -d %s", word(u.Hostname()), port, word(u.User.Username()), word(strings.TrimPrefix(u.Path, "/")))
	stop := ""
	if fit.Same {
		stop = "  null stop\n  ssh in, and make a copy first: cd " + shellWord(r.target.Folder) + " && ./app backup --keep backups\n"
	}
	if !has.Known {
		text += "\nnull could not count its rows."
	}
	if len(has.Rows) > 0 {
		text += "\nIt has " + tables(has.Rows) + "."
		if fit.Same {
			text += " What is newer there than the backup would be lost.\nIf only one table is gone, do not empty it: " + onlyOneTable + "."
		}
	}
	return text + "\nIf the host gives you only this one, you can empty it. That DELETES EVERYTHING in it, for good:\n" + stop +
		"  on the server, all of this, which asks for the password:\n\n" + psql + " -c '" + emptyDatabase + "'\n\n" +
		"If Postgres refuses it, delete the database in the control panel and make it again."
}

// emptyDatabase deletes what the user of a database owns in it. DROP SCHEMA public would be
// shorter, but before Postgres 15 that belongs to the superuser. DROP OWNED would also take
// away the rights that the host has given to the user. The commands are all made first,
// because each of them can delete what a later one is about. It has no single quote, so
// that a shell can have it in single quotes. docs/backups.md has the same text.
const emptyDatabase = `DO $$ DECLARE command text; BEGIN
FOR command IN SELECT unnest(array_agg(format($f$DROP %s IF EXISTS %s CASCADE$f$, kind, name) ORDER BY n)) FROM (
  SELECT 1 AS n, $f$SCHEMA$f$ AS kind, oid::regnamespace::text AS name, nspowner AS owner FROM pg_namespace WHERE nspname <> $f$public$f$
  UNION ALL SELECT 2, $f$TABLE$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind IN ($f$r$f$, $f$p$f$)
  UNION ALL SELECT 3, $f$VIEW$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$v$f$
  UNION ALL SELECT 4, $f$MATERIALIZED VIEW$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$m$f$
  UNION ALL SELECT 5, $f$SEQUENCE$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$S$f$
  UNION ALL SELECT 6, $f$ROUTINE$f$, oid::regprocedure::text, proowner FROM pg_proc
  UNION ALL SELECT 7, $f$FOREIGN TABLE$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$f$f$
  UNION ALL SELECT 8, $f$TYPE$f$, oid::regtype::text, typowner FROM pg_type WHERE typtype IN ($f$d$f$, $f$e$f$, $f$r$f$)
  UNION ALL SELECT 8, $f$TYPE$f$, oid::regclass::text, relowner FROM pg_class WHERE relkind = $f$c$f$
) AS mine WHERE owner = (SELECT oid FROM pg_roles WHERE rolname = current_user)
LOOP EXECUTE command; END LOOP; END $$`

var (
	schemaExists = regexp.MustCompile(`schema "(.+)" already exists`)
	plainName    = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`) // that SQL takes without quotes
)

// run does it. Every error says how the app is then, and what to do.
func (r *restoration) run() error {
	const again = "To try again: null restore "
	begin := time.Now()
	done := during(r.out, "stopping the app")
	err := r.patient(func() func() { return func() {} }, func() (err error) {
		r.token, err = r.account.StopForRestore(r.ctx)
		return err
	})
	done()
	if err != nil {
		if r.same {
			return r.failed("Stop", err, "Nothing was loaded. null status shows how the app is")
		}
		return r.failed("Stop", err, "Nothing was loaded, and the app has its old database. null status shows whether it runs, and null restart starts it")
	}
	finished(r.out, "Stop", "nothing of the app runs", begin).write(r.out)
	stays := "The app is stopped, and has its old database, which has not changed. To start it with that: null restart"
	if r.same { // nobody has the data of before but in a backup
		stays = "The app is stopped. The database that it has was empty, so null restart cannot bring it back: it needs a backup"
	}

	begin = time.Now()
	loaded, err := r.load()
	if err != nil {
		// Only the server knows what is in the database.
		state := "null does not know whether the new database has something of the backup in it. The server stops the\n" +
			"loading by itself, within a minute. null restore looks before it begins, and says so if the database\nis not empty: then take another one, or empty it. "
		switch {
		case loaded.Empty && r.ctx.Err() == nil:
			state = "The new database is still empty. "
		case strings.Contains(err.Error(), "it is loaded"):
			state = "The new database has the backup in it, so take another one, or empty it. "
		}
		if schema := schemaExists.FindStringSubmatch(err.Error()); schema != nil {
			name := schema[1]
			if !plainName.MatchString(name) {
				name = `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
			}
			state += "The backup makes this schema itself.\nDelete the empty one in the new database, DROP SCHEMA " + remote.Printable(name) + ", and restore again. "
		}
		return r.failed("Load", err, stays+"\n"+state+again+r.name)
	}
	finished(r.out, "Load", "the whole backup, in one piece", begin).write(r.out)

	begin = time.Now()
	done = during(r.out, "applying the migrations of the live version")
	err = r.account.Upgrade(r.ctx, r.token, r.address)
	done()
	if err != nil {
		if !r.answered(err) {
			stays += ".\nIf the server still applies the migrations, it finishes that alone, and null restart waits for its end"
		}
		return r.failed("Migrate", err, stays+"\nThe new database has the backup, but perhaps not all migrations of the live version. Take another one, or empty it. "+again+r.name)
	}
	finished(r.out, "Migrate", "as the live version needs it", begin).write(r.out)

	done = during(r.out, "saving the address of the database")
	old, err := r.account.UseDatabase(r.ctx, r.token, r.address)
	done()
	if err != nil {
		return r.failed("Settings", err, "The app is stopped. null could not say whether it has the new database.\nThe new one is ready: null env set DATABASE_URL with its address, and then null restart")
	}
	finding{mark: fine, what: "Settings", text: "DATABASE_URL leads to the new database"}.write(r.out)
	back, undo := "", ""
	if old != "" {
		back = "The address of the old database is in the file\n  " + remote.Printable(old) + "\non the server."
		undo = "\n" + back + " With that address in null env set DATABASE_URL,\nnull restart starts the app as it was before"
	}

	begin = time.Now()
	done = during(r.out, "starting the app")
	err = r.account.Restart(r.ctx)
	done()
	if err != nil && !r.answered(err) {
		state := "The server finishes the start alone, and the app then has the new database. null status shows it."
		if back != "" {
			state += "\n" + back + " But to go back to it would leave behind what people\nenter from now on, because the new database has that"
		}
		return r.failed("Start", err, state)
	}
	if err != nil {
		return r.failed("Start", err, "The app is not running, and has the new database, with the whole backup in it. When the reason is solved: null restart"+undo)
	}
	finished(r.out, "Start", r.live, begin).write(r.out)
	addressErr := r.addressShows(r.live, false)

	if rows := loaded.Rows; len(rows) > 0 {
		fmt.Fprintf(r.out, "\nThe largest tables, and how many rows they have. Is that what you expect?\n")
		for _, row := range rows {
			n, table, _ := strings.Cut(row, " ")
			if n == "?" {
				n = "not counted"
			}
			fmt.Fprintf(r.out, "%11s  %s\n", n, table)
		}
	}
	if back != "" {
		fmt.Fprintf(r.out, "\n%s Delete it there, and the old database in the control\npanel, when you are sure that you need neither.\n", back)
	}
	return addressErr
}

// answered reports whether the server has said that a step failed. Without that it may still
// be working on it: a person has not waited, or the connection has broken.
func (r *restoration) answered(err error) bool { return r.ctx.Err() == nil && isRefusedOrFailed(err) }

func (r *restoration) load() (loaded setup.Loaded, err error) {
	if r.dump != "" {
		defer during(r.out, "loading the backup")()
		return r.account.Load(r.ctx, r.token, r.address, r.dump, nil, r.keepJobs)
	}
	ctx, stop := context.WithCancel(r.ctx)
	defer stop()
	plain := r.fetch(ctx)
	defer watch(r.out, func() string { return "loading the backup, " + megabytes(plain.read.Load()) })()
	loaded, err = r.account.Load(r.ctx, r.token, r.address, "", plain, r.keepJobs)
	if err != nil {
		stop() // it may still have much to say
	} else {
		_, _ = io.Copy(io.Discard, plain) // what pg_restore did not need has to be right too; end tells
	}
	// The reason why the server did not get all of it is here.
	if fetched := plain.end(); fetched != nil && (err == nil || !errors.Is(fetched, context.Canceled) && plain.said.Len() > 0) {
		if err == nil {
			return loaded, fmt.Errorf("it is loaded, but %w", fetched)
		}
		return loaded, fetched
	}
	return loaded, err
}

// failed says where it stopped, how the app is, and what to do.
func (r *restoration) failed(step string, err error, state string) error {
	if r.ctx.Err() != nil {
		fmt.Fprintln(r.out)
		r.warn("Stopped during this step: " + step + ".\n" + state)
		return err
	}
	return fmt.Errorf("%s: %w\n\n%s", step, err, state)
}
