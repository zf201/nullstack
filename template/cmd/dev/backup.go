package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5/pgconn"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/s3"
	"example.com/app/internal/settings"
)

// These commands work with the backups that the app on the server makes. They need what
// must not be on the server, the private key, and what must not be in the project. Both
// are in a file outside it, one for each project.

// projectID is the name of the project in compose.yaml. null new makes a unique one.
const projectID = "nullstack-nullapp"

const privateKeySetting = "BACKUP_PRIVATE_KEY"

const newBackupFile = `# For null backup, on this computer only. It holds the private key: without it nobody
# can read the backups, and with it anybody can. Keep a copy in two other safe places.
# Never put it on the server or into the project.

# Where the backups are: the same as in the settings of the app on the server.
BACKUP_ENDPOINT=
BACKUP_REGION=
BACKUP_BUCKET=
# Better a key of your own than the app's: null backup rules --set needs more rights.
BACKUP_ACCESS_KEY=
BACKUP_SECRET_KEY=

# A replaced key stays behind the new one, for the backups that were made for it.
` + privateKeySetting + "=\n"

func backupFile() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, projectID, "backup.env"), nil
}

// checkBackupFile refuses one that others can read, as ssh does. None at all is fine.
func checkBackupFile() error {
	path, err := backupFile()
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("other users can read the private key; run: chmod 600 '%s'", path)
	}
	return err
}

// backupAccess reads the file. The environment wins, as it does for the app.
func backupAccess() (storage *s3.Client, keys []age.Identity, err error) {
	if err := checkBackupFile(); err != nil {
		return nil, nil, err
	}
	path, err := backupFile()
	if err != nil {
		return nil, nil, err
	}
	getenv, err := config.Environment(path)
	if err != nil {
		return nil, nil, err
	}
	c, err := config.LoadStorage(getenv)
	if err != nil {
		where := "set it in " + path
		if !isFile(path) {
			where = "null backup keygen makes the file for it, " + path
		}
		return nil, nil, fmt.Errorf("%w\n%s", err, where)
	}
	if keys, err = backup.ParsePrivateKeys(getenv(privateKeySetting)); err != nil {
		return nil, nil, fmt.Errorf("%s %w", privateKeySetting, err)
	}
	return s3.New(c), keys, nil
}

func backupKeygen(_ context.Context, t *tool, args []string) error {
	path, err := backupFile()
	if err != nil {
		return err
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		content, err = []byte(newBackupFile), nil
	}
	if err != nil {
		return err
	}
	line := regexp.MustCompile(`(?m)^` + privateKeySetting + `=(.*)$`)
	found := line.FindSubmatch(content)
	if found == nil {
		content = append(content, "\n"+privateKeySetting+"=\n"...)
		found = [][]byte{nil, nil}
	}
	older := strings.TrimSpace(string(found[1]))
	if older != "" && !slices.Contains(args, "--replace") {
		return fmt.Errorf("there is a key already, in %s. To make a new one and keep the old one for the backups there are, add --replace", path)
	}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return err
	}
	content = line.ReplaceAllLiteral(content, []byte(strings.TrimSpace(privateKeySetting+"="+key.String()+" "+older)))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := writeNextTo(path, content, 0o600, os.Rename); err != nil {
		return err
	}
	fmt.Fprintf(t.out, `%s the private key is in %s, which only you can read

The public key is for the settings of the app on the server:

  BACKUP_PUBLIC_KEY=%s

If you lose the private key, you lose the backups: nobody can read them without
it. Copy that file to two safe places now, such as the team's password manager
and a disk that is not in this computer. Never put it on the server or into the
project.
`, fine.on(t.out), path, key.Recipient())
	return nil
}

func backupList(ctx context.Context, t *tool, _ []string) error {
	storage, _, err := backupAccess()
	if err != nil {
		return err
	}
	all, err := backup.List(ctx, storage)
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(t.out, 0, 0, 3, ' ', 0)
	for _, b := range all {
		fmt.Fprintf(table, "%s\t%s\t%s old\n", b.Name, size(b.Size), backup.Age(time.Since(b.Made)))
	}
	if err := table.Flush(); err != nil {
		return err
	}
	return backup.CheckAge(slices.Concat(all, []backup.Backup{{}})[0], time.Now())
}

func size(bytes int64) string {
	if bytes < 1<<20 {
		return fmt.Sprintf("%d KB", (bytes+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
}

func backupVerify(ctx context.Context, t *tool, args []string) error {
	cfg, local, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	storage, keys, err := backupAccess()
	if err != nil {
		return err
	}
	var odd []error
	name := strings.Join(args, "")
	if name == "" {
		all, err := backup.List(ctx, storage)
		if err != nil {
			return err
		}
		if len(all) == 0 {
			return backup.CheckAge(backup.Backup{}, time.Now())
		}
		name = all[0].Name
		odd = append(odd, backup.CheckAge(all[0], time.Now()))
	}
	start := time.Now()
	restored, err := restoreNew(ctx, t.out, storage, keys, name, cfg.DatabaseURL, local.Name)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Drop(context.WithoutCancel(ctx), restored.address); err != nil {
			complain(t.err, "the database "+restored.name+" was not dropped: "+err.Error())
		}
	}()
	tables, err := backup.Tables(ctx, restored.address)
	if err != nil {
		return err
	}

	list, rows := tabwriter.NewWriter(t.out, 0, 0, 3, ' ', tabwriter.AlignRight), int64(0)
	for _, table := range tables {
		fmt.Fprintf(list, "%d\t  %s\n", table.Rows, table.Name)
		rows += table.Rows
	}
	if err := list.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(t.out)
	odd = append(odd, oddTables(tables)...)
	if err := errors.Join(odd...); err != nil {
		return fmt.Errorf("%s was restored, but something is odd:\n%w", name, err)
	}
	finished(t.out, "restored", fmt.Sprintf("%s, %s", count(len(tables), "table"), count(int(rows), "row")), start).write(t.out)
	fmt.Fprintln(t.out, "  "+name)
	return nil
}

// oddTables says what is wrong with the tables of a restored backup. How many rows
// there should be only a person can tell.
func oddTables(tables []backup.Table) (odd []error) {
	rows := map[string]int64{}
	for _, table := range tables {
		rows[table.Name] = table.Rows
	}
	if rows["goose_db_version"] == 0 {
		odd = append(odd, errors.New("it has no migrations, so it is no database of this app"))
	}
	for _, name := range settings.BackupWithoutRows {
		if rows[name] > 0 {
			odd = append(odd, fmt.Errorf("%s has rows, but should be in backups without them", name))
		}
	}
	return odd
}

// restoredDatabase is a new one, with the content of a backup.
type restoredDatabase struct{ address, name string }

// restoreNew restores a backup into a new database, next to the one at address. If
// that fails, it leaves none behind.
func restoreNew(ctx context.Context, out io.Writer, storage *s3.Client, keys []age.Identity, name, address, near string) (r restoredDatabase, err error) {
	if len(keys) == 0 {
		return r, errors.New(privateKeySetting + " is missing: without the private key a backup cannot be read")
	}
	// No project has "__" in the name of its database.
	r.name = near[:min(len(near), 40)] + "__restored_" + strings.ToLower(rand.Text()[:8])
	if r.address, err = db.Named(address, r.name); err != nil {
		return r, err
	}
	if err := db.Recreate(ctx, r.address); err != nil {
		return r, err
	}
	command, err := backup.RestoreCommand(ctx, r.address)
	if err == nil {
		done := during(out, "restoring "+name)
		err = backup.Restore(ctx, storage, name, keys, command)
		done()
	}
	if err != nil {
		return r, errors.Join(err, db.Drop(context.WithoutCancel(ctx), r.address))
	}
	return r, nil
}

// validDatabase leaves out names that mean something else to Postgres or its programs.
var validDatabase = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func backupRestore(ctx context.Context, t *tool, args []string) error {
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	into := flags.String("into", "", "")
	var names []string
	for rest := args; len(rest) > 0; { // flags may stand before and after the name
		if err := flags.Parse(rest); err != nil {
			return fmt.Errorf("%w, see: null backup restore --help", err)
		}
		if rest = flags.Args(); len(rest) > 0 {
			names, rest = append(names, rest[0]), rest[1:]
		}
	}
	if len(names) != 1 {
		return errors.New("name one backup, such as null backup list prints them")
	}

	cfg, local, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	storage, keys, err := backupAccess()
	if err != nil {
		return err
	}
	target := cmp.Or(*into, local.Name)
	if !validDatabase.MatchString(target) || slices.Contains([]string{"postgres", "template0", "template1"}, target) {
		return fmt.Errorf("--into needs the name of a database, of small letters, digits and _, but not %q", target)
	}
	address, err := db.Named(cfg.DatabaseURL, target)
	if err != nil {
		return err
	}
	if target == local.Name {
		unlock, free := lockProject(syscall.LOCK_EX)
		if !free {
			return errors.New("null dev is running in this project, and its app would go on without its database: stop it, and try again")
		}
		defer unlock()
	}
	if err := mayReplace(ctx, t, address, target); err != nil {
		return err
	}
	restored, err := restoreNew(ctx, t.out, storage, keys, names[0], address, target)
	if err != nil {
		return err
	}
	if err := db.Replace(ctx, address, restored.name); err != nil {
		return errors.Join(err, db.Drop(context.WithoutCancel(ctx), restored.address))
	}
	fmt.Fprintf(t.out, "%s %s is now the database %s on %s:%s\n", fine.on(t.out), names[0], target, local.Host, local.Port)
	fmt.Fprintln(t.out, "  It holds the data of real people: drop it when you no longer need it.")
	if target == local.Name {
		fmt.Fprintln(t.out, "  If your code has newer migrations, run: null db migrate")
	}
	return nil
}

// mayReplace asks for the name of a database that has tables. Only a person can answer.
func mayReplace(ctx context.Context, t *tool, address, name string) error {
	tables, err := backup.Tables(ctx, address)
	const noDatabase = "3D000"
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == noDatabase {
		return nil
	}
	if err != nil || len(tables) == 0 {
		return err
	}
	rows := int64(0)
	for _, table := range tables {
		rows += table.Rows
	}
	has := fmt.Sprintf("the database %s has %s with %s", name, count(len(tables), "table"), count(int(rows), "row"))
	if !isTerminal(t.in) {
		return errors.New(has + ". Only a person can agree to replace it, at a terminal; or restore into another one with --into")
	}
	return agreed(answerTo(ctx, t.in, t.out, has+", which will be deleted. To replace it, type its name: "), name)
}

func agreed(answer, name string) error {
	if answer != name {
		return errors.New("that is not its name, so nothing was changed")
	}
	return nil
}

// ruleID starts the names of the rules that null backup sets.
const ruleID = "nullstack-backup-"

func wantedRules() (rules []s3.Rule) {
	for _, r := range []struct {
		folder string
		days   int
	}{{backup.Daily, settings.BackupDailyDays}, {backup.Weekly, settings.BackupWeeklyDays}, {backup.Other, settings.BackupOtherDays}} {
		rules = append(rules, s3.Rule{ID: ruleID + r.folder, Prefix: r.folder + "/", Days: r.days})
	}
	return rules
}

func backupRules(ctx context.Context, t *tool, args []string) error {
	storage, _, err := backupAccess()
	if err != nil {
		return err
	}
	rules, err := storage.Rules(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(args, "--set") {
		for _, r := range rules {
			if !strings.HasPrefix(r.ID, ruleID) {
				return fmt.Errorf("the bucket has a rule %q that is not from here, and setting others would remove it: "+
					"use a bucket for the backups alone, or remove the rule first", r.ID)
			}
		}
		if err := storage.SetRules(ctx, wantedRules()); err != nil {
			return err
		}
		if rules, err = storage.Rules(ctx); err != nil { // what the storage has made of it
			return err
		}
	}
	table := tabwriter.NewWriter(t.out, 0, 0, 3, ' ', 0)
	for _, r := range rules {
		does := fmt.Sprintf("removed after %s", count(r.Days, "day"))
		if r.Days == 0 {
			does = "not removed by age"
		}
		if r.Off {
			does += ", but switched off"
		}
		fmt.Fprintf(table, "%s\t%s\t(rule %s)\n", cmp.Or(r.Prefix, "all files"), does, r.ID)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	for _, want := range wantedRules() {
		for _, r := range rules {
			if !r.Off && r.Days > 0 && r.Days < want.Days && strings.HasPrefix(want.Prefix, r.Prefix) {
				return fmt.Errorf("the rule %s removes %s too soon: it should stay for %d days, as internal/settings/settings.go says", r.ID, want.Prefix, want.Days)
			}
		}
		if !slices.ContainsFunc(rules, func(r s3.Rule) bool { return r.Prefix == want.Prefix && r.Days == want.Days && !r.Off }) {
			return fmt.Errorf("the bucket has no rule that removes %s after %d days, as internal/settings/settings.go says; to set the rules: null backup rules --set", want.Prefix, want.Days)
		}
	}
	return nil
}
