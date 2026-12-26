package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// backupRig is a server with a storage, and the computer of a person.
type backupRig struct {
	storage  *testkit.Storage
	database string // on the computer
	file     string // with the private key
	maker    *backup.Maker
	server   *pgxpool.Pool

	publicKey string
}

func newBackupRig(t *testing.T) backupRig {
	t.Helper()
	testkit.NeedsBackups(t)
	r := backupRig{storage: testkit.NewStorage(t), database: testkit.DatabaseOfOwnUser(t)}
	setEnv(t, "DATABASE_URL", r.database)
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	r.file = filepath.Join(home, projectID, "backup.env")
	code, stdout, stderr := runIn(t, t.TempDir(), "backup", "keygen")
	key := regexp.MustCompile(`BackupPublicKey = "(age1\w+)"`).FindStringSubmatch(stdout)
	if code != 0 || key == nil {
		t.Fatalf("keygen = %d, %q, %q; want the public key", code, stdout, stderr)
	}
	r.set(t, "BACKUP_ENDPOINT", r.storage.Config.Endpoint)
	r.set(t, "BACKUP_REGION", r.storage.Config.Region)
	r.set(t, "BACKUP_BUCKET", r.storage.Config.Bucket)
	r.set(t, "BACKUP_ACCESS_KEY", r.storage.Config.AccessKey)
	r.set(t, "BACKUP_SECRET_KEY", r.storage.Config.SecretKey)

	server := testkit.Database(t)
	r.server = server
	testkit.Exec(t, server, "CREATE TABLE test_invoices AS SELECT i, 'č' || i AS title FROM generate_series(1, 42) AS i")
	testkit.Exec(t, server, "INSERT INTO river_job (kind, args, max_attempts) VALUES ('customers.created', '{}', 3)")
	testkit.Exec(t, server, "INSERT INTO cache_entries VALUES ('a', 'b', now())")
	r.publicKey = key[1]
	r.maker = r.makerFor(t, server.Config().ConnString())
	return r
}

func (r backupRig) makerFor(t *testing.T, address string) *backup.Maker {
	t.Helper()
	return backup.New(backup.Config{Storage: r.storage.Config, Host: "app.example.com", PublicKey: r.publicKey, PGDump: testkit.PGDump(t)}, address, "v1")
}

// set replaces a line of the file with the private key.
func (r backupRig) set(t *testing.T, name, value string) {
	t.Helper()
	content, err := os.ReadFile(r.file)
	if err != nil {
		t.Fatal(err)
	}
	content = regexp.MustCompile(`(?m)^`+name+`=.*$`).ReplaceAllLiteral(content, []byte(name+"="+value))
	if err := os.WriteFile(r.file, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r backupRig) backup(t *testing.T) (name string) {
	t.Helper()
	b, err := r.maker.Make(t.Context(), backup.Daily)
	if err != nil {
		t.Fatal(err)
	}
	return b.Name
}

func databases(t *testing.T, url string) []string {
	t.Helper()
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	local, err := db.ParseLocal(url)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(t.Context(), "SELECT datname FROM pg_database WHERE starts_with(datname, $1) AND datname <> $1", local.Name)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestBackupCommands(t *testing.T) {
	r := newBackupRig(t)
	project := t.TempDir()
	if code, _, stderr := runIn(t, project, "backup", "verify"); code != 1 || !strings.Contains(stderr, "there is no backup of this app yet") {
		t.Errorf("verify without a backup = %d, %q", code, stderr)
	}
	name := r.backup(t)

	if code, stdout, stderr := runIn(t, project, "backup", "list"); code != 0 || !strings.HasPrefix(stdout, name+"   ") || !strings.HasSuffix(stdout, "0 min old\n") {
		t.Errorf("list = %d, %q, %q; want the backup", code, stdout, stderr)
	}
	code, stdout, stderr := runIn(t, project, "backup", "verify")
	if code != 0 || !regexp.MustCompile(`(?m)^ *42 +test_invoices$`).MatchString(stdout) || !regexp.MustCompile(`(?m)^ *0 +cache_entries$`).MatchString(stdout) ||
		!strings.Contains(stdout, "✓ restored") {
		t.Errorf("verify = %d, %q, %q; want the tables and their rows", code, stdout, stderr)
	}
	if left := databases(t, r.database); len(left) > 0 {
		t.Errorf("verify left %q", left)
	}

	if !strings.Contains(stdout, "there is none before it") {
		t.Errorf("verify = %q, want the size", stdout)
	}

	before := databaseOf(t, r.database)
	for _, c := range []struct {
		args []string
		jobs int64
		says string
	}{{[]string{name}, 0, "no mail goes out twice"}, {[]string{name, "--keep-jobs"}, 1, "sends their mails"}} {
		code, stdout, stderr := runIn(t, project, append([]string{"backup", "restore"}, c.args...)...)
		made := regexp.MustCompile(`is in the new database (\w+)`).FindStringSubmatch(stdout)
		if code != 0 || made == nil || !strings.Contains(stdout, "DROP DATABASE "+made[1]) || !strings.Contains(stdout, c.says) {
			t.Fatalf("restore %q = %d, %q, %q; want the name of the new database", c.args, code, stdout, stderr)
		}
		// As the text says: another user and database in the address, and the password stays.
		user := regexp.MustCompile(`the user to (\w+)`).FindStringSubmatch(stdout)
		u, err := url.Parse(r.database)
		if err != nil || user == nil {
			t.Fatal(err, stdout)
		}
		password, _ := u.User.Password()
		u.User, u.Path = url.UserPassword(user[1], password), "/"+made[1]
		tables, err := backup.Tables(t.Context(), u.String())
		if err != nil || !slices.Contains(tables, backup.Table{Name: "test_invoices", Rows: 42}) || !slices.Contains(tables, backup.Table{Name: "river_job", Rows: c.jobs}) {
			t.Errorf("restore %q: %v, %v; want the rows, and %d jobs", c.args, tables, err, c.jobs)
		}
		if _, err := db.Migrate(t.Context(), u.String(), slog.New(slog.DiscardHandler)); err != nil {
			t.Error(err)
		}
		if err := db.Drop(t.Context(), r.database, made[1]); err != nil {
			t.Error(err)
		}
	}
	if after := databaseOf(t, r.database); after != before {
		t.Errorf("the project's own database has changed: %s, before %s", after, before)
	}
}

// On a server the tables can be in a schema with the name of the user there, whom the
// computer of a developer does not have, or in one of the address or the role. Only the
// private rows of the app stay out of a backup: another table of the same name keeps its own.
func TestBackupOfSchemas(t *testing.T) {
	r := newBackupRig(t)
	testkit.Exec(t, r.server, `CREATE SCHEMA training; CREATE TABLE training.sessions AS SELECT generate_series(1, 77) AS i`)
	testkit.Exec(t, r.server, `CREATE SCHEMA "a.b*?""C"; CREATE TABLE "a.b*?""C".cache_entries AS SELECT generate_series(1, 5) AS i`)
	// Another app, with migrations of its own. Its name comes before the others.
	testkit.Exec(t, r.server, `CREATE SCHEMA aa; CREATE TABLE aa.goose_db_version AS SELECT 1 AS i; CREATE TABLE aa.sessions AS SELECT 1 AS i`)

	address, project := r.server.Config().ConnString(), t.TempDir()
	database := pgx.Identifier{r.server.Config().ConnConfig.Database}.Sanitize()
	role := func(path string) string {
		return "ALTER ROLE CURRENT_USER IN DATABASE " + database + " SET search_path TO " + path
	}
	withPath := func(path string) string { return address + "&search_path=" + url.PathEscape(path) }
	was := "public"
	for _, c := range []struct{ what, schema, address, role string }{
		{"public", "public", address, ""},
		{"the address", "app", withPath("app"), ""},
		{"the address, with public", "app", withPath("app,public"), ""},
		{"the role", "app", address, role("app, public")},
		{"a name to quote", "x.y*?\"Z", withPath(`"x.y*?""Z"`), ""},
	} {
		schema := pgx.Identifier{c.schema}.Sanitize()
		if c.schema != was {
			testkit.Exec(t, r.server, "ALTER SCHEMA "+pgx.Identifier{was}.Sanitize()+" RENAME TO "+schema)
			testkit.Exec(t, r.server, "CREATE SCHEMA IF NOT EXISTS public")
			was = c.schema
		}
		testkit.Exec(t, r.server, "ALTER ROLE CURRENT_USER IN DATABASE "+database+" RESET ALL")
		if c.role != "" {
			testkit.Exec(t, r.server, c.role)
		}
		r.maker = r.makerFor(t, c.address)
		name := r.backup(t)
		code, stdout, stderr := runIn(t, project, "backup", "verify", name)
		if code != 0 {
			t.Errorf("%s: verify = %d, %q, %q", c.what, code, stdout, stderr)
		}

		code, stdout, stderr = runIn(t, project, "backup", "restore", name)
		made := regexp.MustCompile(`is in the new database (\w+)`).FindStringSubmatch(stdout)
		if code != 0 || made == nil {
			t.Fatalf("%s: restore = %d, %q, %q", c.what, code, stdout, stderr)
		}
		u, err := url.Parse(r.database)
		if err != nil {
			t.Fatal(err)
		}
		u.Path = "/" + made[1]
		restored, err := db.Open(t.Context(), u.String())
		if err != nil {
			t.Fatal(err)
		}
		for table, want := range map[string]int64{
			schema + ".test_invoices": 42, schema + ".cache_entries": 0, schema + ".river_job": 0,
			"training.sessions": 77, `"a.b*?""C".cache_entries`: 5, "aa.sessions": 1,
		} {
			var rows int64
			if err := restored.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&rows); err != nil || rows != want {
				t.Errorf("%s: %s has %d rows, %v; want %d", c.what, table, rows, err, want)
			}
		}
		restored.Close()
		// The app has to find its tables, or it would start with new ones that are empty.
		if pending, err := db.Pending(t.Context(), u.String()); err != nil || len(pending) > 0 {
			t.Errorf("%s: pending = %q, %v; want none", c.what, pending, err)
		}
		if err := db.Drop(t.Context(), r.database, made[1]); err != nil {
			t.Error(err)
		}
	}

	// Tables of public with the names of the app's own, which the search path would hide.
	testkit.Exec(t, r.server, `CREATE TABLE public.customers AS SELECT generate_series(1, 500) AS i`)
	r.maker = r.makerFor(t, withPath(`"x.y*?""Z"`))
	if code, stdout, stderr := runIn(t, project, "backup", "verify", r.backup(t)); code != 0 || !regexp.MustCompile(`(?m)^ *500 +customers$`).MatchString(stdout) || !regexp.MustCompile(`(?m)^ *0 +"x\.y\*\?""Z"\.customers$`).MatchString(stdout) {
		t.Errorf("verify = %d, %q, %q; want each table with its own rows", code, stdout, stderr)
	}

	// A name of the list that the database does not have, and one that is another app's.
	testkit.Exec(t, r.server, `DROP TABLE "x.y*?""Z".sessions; CREATE TABLE public.sessions AS SELECT generate_series(1, 3) AS i`)
	r.maker = r.makerFor(t, withPath(`"x.y*?""Z",public`))
	if code, stdout, stderr := runIn(t, project, "backup", "verify", r.backup(t)); code != 0 || !regexp.MustCompile(`(?m)^ *3 +sessions$`).MatchString(stdout) {
		t.Errorf("verify = %d, %q, %q; want the rows of a table that is not the app's", code, stdout, stderr)
	}
}

// databaseOf describes the tables of a database.
func databaseOf(t *testing.T, url string) string {
	t.Helper()
	tables, err := backup.Tables(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(tables)
}

// Whoever breaks into the server can write a backup too. Restoring runs what is in it,
// but must not let it run programs on this computer.
func TestBackupMadeToDoHarm(t *testing.T) {
	r := newBackupRig(t)
	testkit.Exec(t, r.server, `CREATE FUNCTION harm(int) RETURNS boolean LANGUAGE plpgsql AS
		$$ BEGIN EXECUTE $x$COPY (SELECT 1) TO PROGRAM 'cat > /dev/null'$x$; RETURN true; END $$`)
	testkit.Exec(t, r.server, "CREATE TABLE harmless (i int CHECK (harm(i)))")
	testkit.Exec(t, r.server, "INSERT INTO harmless VALUES (1)")
	name := r.backup(t)
	for _, command := range []string{"verify", "restore"} {
		if code, _, stderr := runIn(t, t.TempDir(), "backup", command, name); code != 1 || !regexp.MustCompile("(superuser|permission denied).*external program").MatchString(stderr) {
			t.Errorf("%s = %d, %q; want that Postgres refuses to run a program", command, code, stderr)
		}
	}
	if left := databases(t, r.database); len(left) > 0 {
		t.Errorf("left %q", left)
	}
}

func TestRestoreThatFailsLeavesNothing(t *testing.T) {
	r := newBackupRig(t)
	name := r.backup(t)
	refused := func(status int, want string, args ...string) {
		t.Helper()
		code, stdout, stderr := runIn(t, t.TempDir(), append([]string{"backup", "restore"}, args...)...)
		if code != status || !strings.Contains(stderr, want) || strings.Contains(stderr, "SECRET") {
			t.Errorf("restore %q = %d, %q, %q; want %d and %q", args, code, stdout, stderr, status, want)
		}
		if left := databases(t, r.database); len(left) > 0 {
			t.Errorf("restore %q left %q", args, left)
		}
	}
	refused(1, "NoSuchKey", "daily/nope")
	refused(1, "name one backup")
	refused(2, "--into", name, "--into")

	content := r.storage.File(name)
	r.storage.Save(name, content[:len(content)-30])
	refused(1, "is damaged", name)
	r.storage.Save(name, content)

	if code, _, stderr := runIn(t, t.TempDir(), "backup", "keygen", "--replace"); code != 0 {
		t.Error(stderr)
	}
	keys := regexp.MustCompile(`BACKUP_PRIVATE_KEY=(\S+) (\S+)`).FindStringSubmatch(read(t, "/", r.file))
	r.set(t, "BACKUP_PRIVATE_KEY", keys[1])
	refused(1, "another key", name)
}

func TestBackupFetch(t *testing.T) {
	r := newBackupRig(t)
	name := r.backup(t)
	project := t.TempDir()
	code, plain, stderr := runIn(t, project, "backup", "fetch", name)
	if code != 0 || !strings.HasPrefix(plain, "PGDMP") || stderr != "" {
		t.Fatalf("fetch = %d, %.20q, %q; want the plain backup", code, plain, stderr)
	}
	file := filepath.Join(project, "shop.dump")
	for _, args := range [][]string{{name, "--output", file}, {"--output", file, name}} {
		if code, stdout, stderr := runIn(t, project, append([]string{"backup", "fetch"}, args...)...); code != 0 || stdout != "" {
			t.Errorf("fetch %q = %d, %.20q, %q", args, code, stdout, stderr)
		}
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 || read(t, "/", file) != plain {
			t.Errorf("fetch %q: %v, %v; want the same in a file that only its owner can read", args, info, err)
		}
		os.Remove(file)
	}
	if err := os.WriteFile(file, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runIn(t, project, "backup", "fetch", name, "--output", file); code != 1 || read(t, "/", file) != "mine" {
		t.Errorf("fetch = %d, and the file has %.20q; want that it is not replaced", code, read(t, "/", file))
	}
	os.Remove(file)
	for _, args := range [][]string{{}, {"--output", name}, {name, "--output"}, {name, "--output", ""}, {name, "--force"}} {
		if code, stdout, stderr := runIn(t, project, append([]string{"backup", "fetch"}, args...)...); code != 1 || stdout != "" || !strings.Contains(stderr, "name one backup") {
			t.Errorf("fetch %q = %d, %.20q, %q", args, code, stdout, stderr)
		}
	}
	content := r.storage.File(name)
	r.storage.Save(name, content[:len(content)-30])
	if code, _, stderr := runIn(t, project, "backup", "fetch", name, "--output", file); code != 1 || !strings.Contains(stderr, "is damaged") || isFile(file) {
		t.Errorf("fetch of a damaged one = %d, %q, and the file is there: %t", code, stderr, isFile(file))
	}
}

func TestVerifyNoticesWhatIsOdd(t *testing.T) {
	old := []backup.Table{{Name: "goose_db_version"}, {Name: "cache_entries", Rows: 2}}
	if odd := oddTables(old); len(odd) != 2 {
		t.Errorf("oddTables = %v, want that there are no migrations, and rows that should not be there", odd)
	}
	if odd := oddTables([]backup.Table{{Name: "goose_db_version", Rows: 3}, {Name: "cache_entries"}}); odd != nil {
		t.Errorf("oddTables = %v, want none", odd)
	}
	if odd := oddTables([]backup.Table{{Name: `"an-A".goose_db_version`}, {Name: `"x.goose_db_version"`, Rows: 3}}); len(odd) != 1 {
		t.Errorf("oddTables = %v, want that there are no migrations", odd)
	}
	mine := []backup.Table{{Name: "app.goose_db_version", Rows: 3}, {Name: "app.sessions"}, {Name: "app.river_job", Rows: 1}, {Name: "blog.goose_db_version", Rows: 9}, {Name: "blog.sessions", Rows: 7}, {Name: "sessions", Rows: 5}}
	if odd := oddTables(mine); odd != nil {
		t.Errorf("oddTables = %v, want none for the tables of others", odd)
	}
	mine[1].Rows, mine[4].Name = 2, "blog.posts"
	if odd := oddTables(mine); len(odd) != 1 {
		t.Errorf("oddTables = %v, want the rows of app.sessions", odd)
	}

	r := newBackupRig(t)
	name := r.backup(t)
	r.storage.Save("daily/"+settings.BackupName+"-app.example.com-20200101T030000Z-v1.dump.age", r.storage.File(name))
	if code, stdout, stderr := runIn(t, t.TempDir(), "backup", "verify", "daily/"+settings.BackupName+"-app.example.com-20200101T030000Z-v1.dump.age"); code != 0 || !strings.Contains(stdout, "test_invoices") {
		t.Errorf("verify of an old one by name = %d, %q; want that it is fine", code, stderr)
	}
}

func TestVerifyComparesWithOtherBackups(t *testing.T) {
	const mb = 1 << 20
	all := []backup.Backup{{Name: "c", Host: "a", Size: 4 * mb}, {Name: "x", Host: "b", Size: 100 * mb}, {Name: "b", Host: "a", Size: 9 * mb}, {Name: "a", Host: "a", Size: 8 * mb}}
	for name, want := range map[string]finding{
		"c":    {warn, "size", "4.0 MB, and the one before it has 9.0 MB", "see whether rows are missing in the list above: null backup verify b"},
		"b":    {fine, "size", "9.0 MB, and the one before it has 8.0 MB", ""},
		"a":    {fine, "size", "8.0 MB, and there is none before it", ""},
		"nope": {},
	} {
		if got := compareSize(all, name); got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	if got := otherHosts(all); got.mark != warn || !strings.Contains(got.text, "at a and b") {
		t.Errorf("otherHosts = %+v, want a warning with both", got)
	}
	if got := otherHosts(all[2:]); got != (finding{}) {
		t.Errorf("otherHosts = %+v, want nothing for one address", got)
	}
}

func TestKeygen(t *testing.T) {
	r := newBackupRig(t)
	info, err := os.Stat(r.file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file has mode %v, %v; want 0600", info.Mode(), err)
	}
	first := read(t, "/", r.file)
	if !regexp.MustCompile(`(?m)^BACKUP_PRIVATE_KEY=AGE-SECRET-KEY-PQ-1\w+$`).MatchString(first) {
		t.Errorf("file = %s, want a private key", first)
	}
	wantPublicKey(t, first)
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "keygen"); code != 1 || !strings.Contains(stderr, "--replace") || read(t, "/", r.file) != first {
		t.Errorf("a second keygen = %d, %q; want that it changes nothing", code, stderr)
	}
	name := r.backup(t)
	code, stdout, _ := runIn(t, t.TempDir(), "backup", "keygen", "--replace")
	if code != 0 || strings.Contains(stdout, "SECRET") || !strings.Contains(stdout, "you lose the backups") {
		t.Errorf("keygen --replace = %d, %q; want a warning, and no private key", code, stdout)
	}
	wantPublicKey(t, read(t, "/", r.file))
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "verify", name); code != 0 {
		t.Errorf("verify of a backup for the replaced key = %d, %q", code, stderr)
	}

	if err := os.Chmod(r.file, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "list"); code != 1 || !strings.Contains(stderr, "chmod 600") {
		t.Errorf("a file that others can read: %d, %q; want a refusal", code, stderr)
	}
}

// wantPublicKey checks that the file names the public key of its newest private key, once.
func wantPublicKey(t *testing.T, file string) {
	t.Helper()
	public := regexp.MustCompile(`(?m)^# BackupPublicKey = "(age1pq1\w+)"$`).FindAllStringSubmatch(file, -1)
	private := regexp.MustCompile(`(?m)^BACKUP_PRIVATE_KEY=(\S+)`).FindStringSubmatch(file)
	if len(public) != 1 || private == nil {
		t.Fatalf("file = %s, want one public key and the private one", file)
	}
	key, err := age.ParseHybridIdentity(private[1])
	if err != nil || key.Recipient().String() != public[0][1] {
		t.Errorf("file = %s, want the public key of the newest private key, %v", file, err)
	}
}

func TestBackupCommandsSayWhatIsMissing(t *testing.T) {
	setEnv(t, "DATABASE_URL", testkit.EmptyDatabase(t))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "list"); code != 1 || !strings.Contains(stderr, "BACKUP_BUCKET is required") || !strings.Contains(stderr, "null backup keygen makes the file") {
		t.Errorf("without a file: %d, %q; want what to do", code, stderr)
	}
	r := newBackupRig(t)
	r.set(t, "BACKUP_PRIVATE_KEY", "")
	name := r.backup(t)
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "verify"); code != 1 || !strings.Contains(stderr, "BACKUP_PRIVATE_KEY is missing") {
		t.Errorf("without a key: %d, %q (%s)", code, stderr, name)
	}
	r.set(t, "BACKUP_PRIVATE_KEY", "s3cret")
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "verify"); code != 1 || !strings.Contains(stderr, "BACKUP_PRIVATE_KEY must be") || strings.Contains(stderr, "s3cret") {
		t.Errorf("with a wrong key: %d, %q", code, stderr)
	}
}

func TestBackupRules(t *testing.T) {
	r := newBackupRig(t)
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "rules"); code != 1 || !strings.Contains(stderr, "null backup rules --set") {
		t.Errorf("without rules = %d, %q; want how to set them", code, stderr)
	}
	code, stdout, stderr := runIn(t, t.TempDir(), "backup", "rules", "--set")
	if code != 0 || !regexp.MustCompile(`daily/ +removed after 7 days`).MatchString(stdout) || !regexp.MustCompile(`weekly/ +removed after 70 days`).MatchString(stdout) {
		t.Errorf("rules --set = %d, %q, %q", code, stdout, stderr)
	}
	if code, again, stderr := runIn(t, t.TempDir(), "backup", "rules"); code != 0 || again != stdout {
		t.Errorf("rules = %d, %q, %q; want the same", code, again, stderr)
	}

	r.storage.SetSetting("versioning", "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>")
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "rules"); code != 1 || !strings.Contains(stderr, "keeps versions") {
		t.Errorf("rules that keep replaced files = %d, %q; want a warning", code, stderr)
	}
	if code, stdout, stderr := runIn(t, t.TempDir(), "backup", "rules", "--set"); code != 0 || strings.Count(stdout, ", replaced ones after 7 days") != 3 {
		t.Errorf("rules --set with versions = %d, %q, %q", code, stdout, stderr)
	}

	const other = `<LifecycleConfiguration><Rule><ID>theirs</ID><Filter><Prefix></Prefix></Filter><Status>Enabled</Status><Expiration><Days>1</Days></Expiration></Rule></LifecycleConfiguration>`
	r.storage.Before = func(w http.ResponseWriter, req *http.Request) bool {
		if req.Method == http.MethodPut {
			t.Error("the rules of somebody else were replaced")
		}
		w.Write([]byte(other))
		return true
	}
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "rules", "--set"); code != 1 || !strings.Contains(stderr, `"theirs"`) {
		t.Errorf("set over other rules = %d, %q; want a refusal", code, stderr)
	}
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "rules"); code != 1 || !strings.Contains(stderr, "theirs removes daily/ too soon") {
		t.Errorf("rules that remove too much = %d, %q", code, stderr)
	}
}

// Some providers keep no versions, do not know the question, and give each new bucket a
// rule against unfinished uploads.
func TestBackupRulesWithoutVersions(t *testing.T) {
	r := newBackupRig(t)
	r.storage.SetSetting("lifecycle", `<LifecycleConfiguration><Rule><ID>Default</ID><Filter><Prefix></Prefix></Filter><Status>Enabled</Status>
		<AbortIncompleteMultipartUpload><DaysAfterInitiation>7</DaysAfterInitiation></AbortIncompleteMultipartUpload></Rule></LifecycleConfiguration>`)
	r.storage.Before = func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Query().Has("versioning") {
			testkit.StorageError(w, http.StatusNotImplemented, "NotImplemented")
		}
		return req.URL.Query().Has("versioning")
	}
	if code, stdout, stderr := runIn(t, t.TempDir(), "backup", "rules"); code != 1 || !strings.Contains(stdout, "all files   only unfinished uploads are removed") || !strings.Contains(stderr, "null backup rules --set") {
		t.Errorf("rules of a new bucket = %d, %q, %q", code, stdout, stderr)
	}
	if code, stdout, stderr := runIn(t, t.TempDir(), "backup", "rules", "--set"); code != 0 || strings.Contains(stdout, "replaced") || strings.Count(stdout, "\n") != 3 {
		t.Errorf("rules --set = %d, %q, %q; want three rules", code, stdout, stderr)
	}
}
