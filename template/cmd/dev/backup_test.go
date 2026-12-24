package main

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

// backupRig is a server with a storage, and the computer of a person.
type backupRig struct {
	storage  *testkit.Storage
	database string // on the computer
	file     string // with the private key
	maker    *backup.Maker
}

func newBackupRig(t *testing.T) backupRig {
	t.Helper()
	r := backupRig{storage: testkit.NewStorage(t), database: testkit.EmptyDatabase(t)}
	setEnv(t, "DATABASE_URL", r.database)
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	r.file = filepath.Join(home, projectID, "backup.env")
	code, stdout, stderr := runIn(t, t.TempDir(), "backup", "keygen")
	key := regexp.MustCompile(`BACKUP_PUBLIC_KEY=(age1\w+)`).FindStringSubmatch(stdout)
	if code != 0 || key == nil {
		t.Fatalf("keygen = %d, %q, %q; want the public key", code, stdout, stderr)
	}
	r.set(t, "BACKUP_ENDPOINT", r.storage.Config.Endpoint)
	r.set(t, "BACKUP_REGION", r.storage.Config.Region)
	r.set(t, "BACKUP_BUCKET", r.storage.Config.Bucket)
	r.set(t, "BACKUP_ACCESS_KEY", r.storage.Config.AccessKey)
	r.set(t, "BACKUP_SECRET_KEY", r.storage.Config.SecretKey)

	server := testkit.Database(t)
	testkit.Exec(t, server, "CREATE TABLE test_invoices AS SELECT i, 'č' || i AS title FROM generate_series(1, 42) AS i")
	testkit.Exec(t, server, "INSERT INTO cache_entries VALUES ('a', 'b', now())")
	r.maker = backup.New(backup.Config{Storage: r.storage.Config, PublicKey: key[1], PGDump: testkit.PGDump(t)}, server.Config().ConnString(), "v1")
	return r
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
	rows, _ := pool.Query(t.Context(), "SELECT datname FROM pg_database WHERE starts_with(datname, $1) AND datname <> $2", local.Name[:min(len(local.Name), 40)], local.Name)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestBackupCommands(t *testing.T) {
	r := newBackupRig(t)
	project := t.TempDir()
	if code, _, stderr := runIn(t, project, "backup", "verify"); code != 1 || !strings.Contains(stderr, "there is no backup yet") {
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

	if code, stdout, stderr := runIn(t, project, "backup", "restore", name); code != 0 || !strings.Contains(stdout, "is now the database") {
		t.Errorf("restore = %d, %q, %q", code, stdout, stderr)
	}
	tables, err := backup.Tables(t.Context(), r.database)
	if err != nil || len(tables) < 5 {
		t.Errorf("restored %v, %v", tables, err)
	}

	// Now it has data, and nobody is there to agree.
	if code, _, stderr := runIn(t, project, "backup", "restore", name); code != 1 || !strings.Contains(stderr, "Only a person can agree") {
		t.Errorf("restore over data = %d, %q; want a refusal", code, stderr)
	}
	other := "nullapp__test_into_" + strings.ToLower(time.Now().Format("150405000000000"))
	address, err := db.Named(r.database, other)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Drop(t.Context(), address)
	if code, _, stderr := runIn(t, project, "backup", "restore", "--into", other, name); code != 0 {
		t.Errorf("restore into a new database = %d, %q", code, stderr)
	}
	if again, err := backup.Tables(t.Context(), address); err != nil || len(again) != len(tables) {
		t.Errorf("the other database has %v, %v", again, err)
	}
}

func TestRestoreThatFailsLeavesTheDatabaseAlone(t *testing.T) {
	r := newBackupRig(t)
	name := r.backup(t)
	refused := func(want string, args ...string) {
		t.Helper()
		code, stdout, stderr := runIn(t, t.TempDir(), append([]string{"backup", "restore"}, args...)...)
		if code != 1 || !strings.Contains(stderr, want) || strings.Contains(stderr, "SECRET") {
			t.Errorf("restore %q = %d, %q, %q; want %q", args, code, stdout, stderr, want)
		}
		if left := databases(t, r.database); len(left) > 0 {
			t.Errorf("restore %q left %q", args, left)
		}
	}
	refused("NoSuchKey", "daily/nope")
	refused("name one backup")
	refused("name one backup", name, name)
	refused("null backup restore --help", name, "--yes")
	refused(`but not "postgres"`, name, "--into", "postgres")
	refused("needs the name of a database", name, "--into", "a=b")

	content := r.storage.File(name)
	r.storage.Save(name, content[:len(content)-30])
	refused("is damaged", name)
	r.storage.Save(name, content)

	if code, _, stderr := runIn(t, t.TempDir(), "backup", "keygen", "--replace"); code != 0 {
		t.Error(stderr)
	}
	keys := regexp.MustCompile(`BACKUP_PRIVATE_KEY=(\S+) (\S+)`).FindStringSubmatch(read(t, "/", r.file))
	r.set(t, "BACKUP_PRIVATE_KEY", keys[1])
	refused("another key", name)
}

func TestVerifyNoticesWhatIsOdd(t *testing.T) {
	old := []backup.Table{{Name: "goose_db_version"}, {Name: "cache_entries", Rows: 2}}
	if odd := oddTables(old); len(odd) != 2 {
		t.Errorf("oddTables = %v, want that there are no migrations, and rows that should not be there", odd)
	}
	if odd := oddTables([]backup.Table{{Name: "goose_db_version", Rows: 3}, {Name: "cache_entries"}}); odd != nil {
		t.Errorf("oddTables = %v, want none", odd)
	}

	r := newBackupRig(t)
	name := r.backup(t)
	r.storage.Save("daily/shop-20200101T030000Z-v1.dump.age", r.storage.File(name))
	if code, stdout, stderr := runIn(t, t.TempDir(), "backup", "verify", "daily/shop-20200101T030000Z-v1.dump.age"); code != 0 || !strings.Contains(stdout, "test_invoices") {
		t.Errorf("verify of an old one by name = %d, %q; want that it is fine", code, stderr)
	}
}

func TestReplacingNeedsTheName(t *testing.T) {
	if err := agreed("shop", "shop"); err != nil {
		t.Error(err)
	}
	for _, answer := range []string{"", "y", "yes", "Shop", "shop2"} {
		if agreed(answer, "shop") == nil {
			t.Errorf("%q counts as shop", answer)
		}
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
	if code, _, stderr := runIn(t, t.TempDir(), "backup", "keygen"); code != 1 || !strings.Contains(stderr, "--replace") || read(t, "/", r.file) != first {
		t.Errorf("a second keygen = %d, %q; want that it changes nothing", code, stderr)
	}
	name := r.backup(t)
	code, stdout, _ := runIn(t, t.TempDir(), "backup", "keygen", "--replace")
	if code != 0 || strings.Contains(stdout, "SECRET") || !strings.Contains(stdout, "you lose the backups") {
		t.Errorf("keygen --replace = %d, %q; want a warning, and no private key", code, stdout)
	}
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
