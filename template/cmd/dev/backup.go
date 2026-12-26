package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"filippo.io/age"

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

// backupFile returns where the private key is: outside the project, so that it gets
// neither into git nor to the server.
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

// backupKeygen never drops a key: backups that were made for it can be read with no other.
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
	content = regexp.MustCompile(`(?m)^# BackupPublicKey = .*\n`).ReplaceAll(content, nil) // of the replaced key
	older := strings.TrimSpace(string(found[1]))
	if older != "" && !slices.Contains(args, "--replace") {
		return fmt.Errorf("there is a key already, in %s. To make a new one and keep the old one for the backups there are, add --replace", path)
	}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return err
	}
	// In the file too, because what the terminal shows is soon gone.
	public := fmt.Sprintf("# BackupPublicKey = %q", key.Recipient())
	content = line.ReplaceAllLiteral(content, []byte(strings.TrimSpace(public+"\n"+privateKeySetting+"="+key.String()+" "+older)))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := writeNextTo(path, content, 0o600, os.Rename); err != nil {
		return err
	}
	fmt.Fprintf(t.out, `%s the private key is in %s, which only you can read

The public key is no secret. Put it into internal/settings/settings.go, and commit:

	BackupPublicKey = "%s"

It is in that file too, as a comment.

If you lose the private key, you lose the backups: nobody can read them without
it. Copy the file to two safe places now, such as the team's password manager
and a disk that is not in this computer. Never put it on the server or into the
project.
`, fine.on(t.out), path, key.Recipient())
	return nil
}

// backupList fails if the newest backup is too old, after it has listed them.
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

// backupVerify restores a backup, and looks for what is odd. Without a name it takes the
// newest, which then must not be too old either. Its database is dropped in any case.
func backupVerify(ctx context.Context, t *tool, args []string) error {
	cfg, _, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	storage, keys, err := backupAccess()
	if err != nil {
		return err
	}
	all, err := backup.List(ctx, storage)
	if err != nil {
		return err
	}
	var odd []error
	name := strings.Join(args, "")
	if name == "" {
		if len(all) == 0 {
			return backup.CheckAge(backup.Backup{}, time.Now())
		}
		name = all[0].Name
		odd = append(odd, backup.CheckAge(all[0], time.Now()))
	}
	start := time.Now()
	restored, err := restoreNew(ctx, t.out, storage, keys, name, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Drop(context.WithoutCancel(ctx), cfg.DatabaseURL, restored.Name); err != nil {
			complain(t.err, "the database "+restored.Name+" was not dropped: "+err.Error())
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
	for _, f := range []finding{compareSize(all, name), otherHosts(all)} {
		if f.what != "" {
			f.write(t.out)
		}
	}
	odd = append(odd, oddTables(tables)...)
	if err := errors.Join(odd...); err != nil {
		return fmt.Errorf("%s was restored, but something is odd:\n%w", name, err)
	}
	finished(t.out, "restored", fmt.Sprintf("%s, %s", count(len(tables), "table"), count(int(rows), "row")), start).write(t.out)
	fmt.Fprintln(t.out, "  "+name)
	return nil
}

// otherHosts warns of a bucket with backups of the app at several addresses, such as
// production and a test server: a good one of one of them says nothing about the others.
func otherHosts(all []backup.Backup) finding {
	var hosts []string
	for _, b := range all {
		if !slices.Contains(hosts, b.Host) {
			hosts = append(hosts, b.Host)
		}
	}
	if len(hosts) < 2 {
		return finding{}
	}
	return finding{warn, "bucket", "has backups of the app at " + strings.Join(hosts, " and ") + "; this one is only of the address in its name", "give each server a bucket of its own"}
}

// compareSize compares a backup with the one that the same app made before it. A sudden
// loss of rows is no error for Postgres.
func compareSize(all []backup.Backup, name string) finding {
	i := slices.IndexFunc(all, func(b backup.Backup) bool { return b.Name == name })
	if i < 0 {
		return finding{}
	}
	older := slices.IndexFunc(all[i+1:], func(b backup.Backup) bool { return b.Host == all[i].Host })
	if older < 0 {
		return finding{mark: fine, what: "size", text: size(all[i].Size) + ", and there is none before it"}
	}
	before := all[i+1+older]
	f := finding{mark: fine, what: "size", text: fmt.Sprintf("%s, and the one before it has %s", size(all[i].Size), size(before.Size))}
	if all[i].Size < before.Size/2 {
		f.mark, f.fix = warn, "see whether rows are missing in the list above: null backup verify "+before.Name
	}
	return f
}

// oddTables says what is wrong with the tables of a restored backup. How many rows
// there should be only a person can tell.
func oddTables(tables []backup.Table) (odd []error) {
	rows := map[string]int64{}
	for _, table := range tables {
		rows[table.Name[strings.LastIndex(table.Name, ".")+1:]] += table.Rows // without the schema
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
type restoredDatabase struct {
	db.Local
	address string
}

// restoreNew restores a backup into a new database, next to the one at address. If
// that fails, it leaves none behind.
//
// Whoever breaks into the server can write a backup with the public key, and restoring
// runs what is in it. So the user of the new database is no superuser.
func restoreNew(ctx context.Context, out io.Writer, storage *s3.Client, keys []age.Identity, name, address string) (r restoredDatabase, err error) {
	if len(keys) == 0 {
		return r, errors.New(privateKeySetting + " is missing: without the private key a backup cannot be read")
	}
	local, err := db.ParseLocal(address)
	if err != nil {
		return r, err
	}
	// No project has "__" in the name of its database.
	newName := local.Name[:min(len(local.Name), 44)] + "__restored_" + strings.ToLower(rand.Text()[:8])
	if r.address, err = db.CreateLimited(ctx, address, newName); err != nil {
		return r, err
	}
	if r.Local, err = db.ParseLocal(r.address); err == nil {
		var command *exec.Cmd
		if command, err = backup.RestoreCommand(ctx, r.address); err == nil {
			done := during(out, "restoring "+name)
			err = backup.Restore(ctx, storage, name, keys, command)
			done()
		}
	}
	if err == nil {
		err = backup.FindTables(ctx, r.address)
	}
	if err != nil {
		return r, errors.Join(err, db.Drop(context.WithoutCancel(ctx), address, newName))
	}
	return r, nil
}

// backupRestore leaves the app's own database and .env alone: whoever runs it decides
// when to use the other one.
func backupRestore(ctx context.Context, t *tool, args []string) error {
	const keepJobs = "--keep-jobs"
	names := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == keepJobs })
	if len(names) != 1 {
		return errors.New("name one backup, such as null backup list prints them")
	}
	cfg, _, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	storage, keys, err := backupAccess()
	if err != nil {
		return err
	}
	r, err := restoreNew(ctx, t.out, storage, keys, names[0], cfg.DatabaseURL)
	if err != nil {
		return err
	}
	jobs := "The jobs that were waiting are deleted, so no mail goes out twice."
	if slices.Contains(args, keepJobs) {
		jobs = "It has the jobs that were waiting: an app that uses it does them, and sends their mails."
	} else if err := backup.DropJobs(ctx, r.address); err != nil {
		return errors.Join(err, db.Drop(context.WithoutCancel(ctx), cfg.DatabaseURL, r.Name))
	}
	fmt.Fprintf(t.out, `%s %s is in the new database %s

  %s
  To use it, change DATABASE_URL in .env: the user to %s, and the
  database at its end to %s. The password stays. The user matters too:
  this one is no superuser, so SQL that somebody hid in the backup cannot run
  programs on this computer.

  It holds the data of real people. To delete it, change .env back, and run:
  echo 'DROP DATABASE %s' | null db shell
`, fine.on(t.out), names[0], r.Name, jobs, r.User, r.Name, r.Name)
	return nil
}

// backupFetch only decrypts. All that it says goes to standard error, because the backup
// may go to standard output.
func backupFetch(ctx context.Context, t *tool, args []string) (err error) {
	name, file := "", ""
	switch {
	case len(args) == 1:
		name = args[0]
	case len(args) == 3 && args[0] == "--output":
		file, name = args[1], args[2]
	case len(args) == 3 && args[1] == "--output":
		name, file = args[0], args[2]
	}
	if name == "" || strings.HasPrefix(name, "-") || len(args) == 3 && file == "" {
		return errors.New("name one backup, such as null backup list prints them, and perhaps --output <file>")
	}
	out := t.out
	if c, ok := out.(*console); ok && file == "" {
		if f, ok := c.w.(*os.File); ok && isTerminal(f) {
			return errors.New("a backup is not for the screen: give it to another program, or use --output <file>")
		}
	}
	storage, keys, err := backupAccess()
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return errors.New(privateKeySetting + " is missing: without the private key a backup cannot be read")
	}
	plain, err := backup.Read(ctx, storage, name, keys)
	if err != nil {
		return err
	}
	defer plain.Close()
	if file != "" {
		f, openErr := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if openErr != nil {
			return openErr
		}
		defer func() {
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				os.Remove(file) // half a backup is worse than none
			}
		}()
		out = f
	}
	_, err = io.Copy(out, plain)
	return err
}

// ruleID starts the names of the rules that null backup sets.
const ruleID = "backup-"

// wantedRules are those of settings.go. A bucket that keeps versions needs to be told
// also when to delete replaced files.
func wantedRules(versions bool) (rules []s3.Rule) {
	for _, r := range []struct {
		folder string
		days   int
	}{{backup.Daily, settings.BackupDailyDays}, {backup.Weekly, settings.BackupWeeklyDays}, {backup.Other, settings.BackupOtherDays}} {
		rule := s3.Rule{ID: ruleID + r.folder, Prefix: r.folder + "/", Days: r.days}
		if versions {
			rule.Replaced = settings.BackupReplacedDays
		}
		rules = append(rules, rule)
	}
	return rules
}

// backupRules shows the rules as the storage has them, after setting them if asked to,
// and fails if they do not keep the backups as long as settings.go says.
func backupRules(ctx context.Context, t *tool, args []string) error {
	storage, _, err := backupAccess()
	if err != nil {
		return err
	}
	rules, err := storage.Rules(ctx)
	if err != nil {
		return err
	}
	versions, err := storage.KeepsVersions(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(args, "--set") {
		for _, r := range rules {
			if !strings.HasPrefix(r.ID, ruleID) && !r.OnlyUploads { // ours do that too
				return fmt.Errorf("the bucket has a rule %q that is not from here, and setting others would remove it: "+
					"use a bucket for the backups alone, or remove the rule first", r.ID)
			}
		}
		if err := storage.SetRules(ctx, wantedRules(versions)); err != nil {
			return err
		}
		if rules, err = storage.Rules(ctx); err != nil { // what the storage has made of it
			return err
		}
	}
	table := tabwriter.NewWriter(t.out, 0, 0, 3, ' ', 0)
	for _, r := range rules {
		does := fmt.Sprintf("removed after %s", count(r.Days, "day"))
		switch {
		case r.OnlyUploads:
			does = "only unfinished uploads are removed"
		case r.Days == 0:
			does = "not removed by age"
		}
		if r.Replaced > 0 {
			does += fmt.Sprintf(", replaced ones after %s", count(r.Replaced, "day"))
		}
		if r.Off {
			does += ", but switched off"
		}
		fmt.Fprintf(table, "%s\t%s\t(rule %s)\n", cmp.Or(r.Prefix, "all files"), does, r.ID)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	return checkRules(rules, versions)
}

// checkRules looks at all rules that hold for a folder, also those for the whole bucket,
// because the one with the fewest days wins.
func checkRules(rules []s3.Rule, versions bool) error {
	const set = "to set the rules: null backup rules --set"
	for _, want := range wantedRules(versions) {
		var removes, forgets bool
		for _, r := range rules {
			if r.Off || !strings.HasPrefix(want.Prefix, r.Prefix) {
				continue
			}
			if r.Days > 0 && r.Days < want.Days {
				return fmt.Errorf("the rule %s removes %s too soon: it should stay for %d days, as internal/settings/settings.go says", r.ID, want.Prefix, want.Days)
			}
			removes = removes || r.Days == want.Days
			forgets = forgets || r.Replaced > 0
		}
		if !removes {
			return fmt.Errorf("the bucket has no rule that removes %s after %d days, as internal/settings/settings.go says; %s", want.Prefix, want.Days, set)
		}
		if versions && !forgets {
			return fmt.Errorf("the bucket keeps versions of its files, but no rule removes old ones of %s, so it keeps all backups for good; %s", want.Prefix, set)
		}
	}
	return nil
}
