package backup_test

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

func newKey(t *testing.T) *age.HybridIdentity {
	t.Helper()
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// newMaker returns a Maker for a database, with the storage and the key to look at.
func newMaker(t *testing.T, url, pgDump string) (*backup.Maker, *testkit.Storage, *age.HybridIdentity) {
	t.Helper()
	testkit.NeedsBackups(t)
	storage, key := testkit.NewStorage(t), newKey(t)
	config := backup.Config{Storage: storage.Config, Host: "app.example.com", PublicKey: key.Recipient().String(), PGDump: pgDump, AlertEmail: "ana@example.com"}
	return backup.New(config, url, "v1.2.3+dirty"), storage, key
}

// fake writes a pg_dump that is only a script.
func fake(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pg_dump")
	content := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'pg_dump (PostgreSQL) 99.1 (Test 99.1-1)'; exit; fi\n" + script + "\n"
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// good prints what a pg_dump could, and long the start of more than one part of an
// upload.
const (
	good = "printf PGDMP-content"
	long = "printf PGDMP; head -c 9000000 /dev/zero"
)

func address(pool *pgxpool.Pool) string { return pool.Config().ConnString() }

// A restored database has every row again, and none of what must not be in a backup.
func TestBackupAndRestore(t *testing.T) {
	t.Parallel()
	pool := testkit.Database(t)
	testkit.Exec(t, pool, `CREATE TABLE test_kinds (id int PRIMARY KEY, words text, bytes bytea, doc jsonb, amount numeric, at timestamptz, list text[], nothing text)`)
	testkit.Exec(t, pool, `INSERT INTO test_kinds
		SELECT i, 'Čšž đć ŽŠČ' || E'\n\t\\ '' "' || i, decode(md5(i::text), 'hex') || '\x00ff0a0d'::bytea,
			jsonb_build_object('ključ', 'vrednost š', 'n', i, 'null', null), i * 12345678901234567890.123456789, now(), ARRAY['č', NULL, ''], NULL
		FROM generate_series(1, 5000) AS i`)
	testkit.Exec(t, pool, `INSERT INTO cache_entries VALUES ('s3cret-key', 's3cret-value', now())`)
	testkit.Exec(t, pool, `INSERT INTO river_job (kind, args, max_attempts) VALUES ('customers.created', '{}', 3)`)

	maker, storage, key := newMaker(t, address(pool), testkit.PGDump(t))
	b, err := maker.Make(t.Context(), backup.Other)
	if err != nil {
		t.Fatal(err)
	}
	if got := storage.Files(); !slices.Equal(got, []string{b.Name}) || b.Size != int64(len(storage.File(b.Name))) {
		t.Fatalf("Make = %+v, and the storage has %q", b, got)
	}
	if content := storage.File(b.Name); !bytes.HasPrefix(content, []byte("age-encryption.org/v1")) || bytes.Contains(content, []byte("PGDMP")) {
		t.Error("the backup is not encrypted")
	}

	url := testkit.EmptyDatabase(t)
	if err := backup.Restore(t.Context(), maker.Storage(), b.Name, []age.Identity{newKey(t), key}, testkit.PGRestore(t, url)); err != nil {
		t.Fatal(err)
	}
	want, err := backup.Tables(t.Context(), address(pool))
	if err != nil {
		t.Fatal(err)
	}
	for i, table := range want {
		if slices.Contains(settings.BackupWithoutRows, table.Name) {
			want[i].Rows = 0
		}
	}
	if got, err := backup.Tables(t.Context(), url); err != nil || !slices.Equal(got, want) || !slices.Contains(got, backup.Table{Name: "test_kinds", Rows: 5000}) {
		t.Errorf("tables = %v, %v; want %v", got, err, want)
	}
	for _, table := range []string{"test_kinds", "river_job", "goose_db_version"} {
		if got, want := contentOf(t, url, table), contentOf(t, address(pool), table); got != want || got == "" {
			t.Errorf("%s is not the same after restoring", table)
		}
	}
}

// contentOf returns a hash of all values in a table.
func contentOf(t *testing.T, url, table string) (hash string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if err := conn.QueryRow(t.Context(), "SELECT md5(string_agg(md5(t::text), '' ORDER BY t::text)) FROM "+table+" AS t").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestDamagedBackupsAreNotRestored(t *testing.T) {
	t.Parallel()
	pool := testkit.Database(t)
	testkit.Exec(t, pool, "CREATE TABLE test_numbers AS SELECT md5(i::text) FROM generate_series(1, 20000) AS i")
	maker, storage, key := newMaker(t, address(pool), testkit.PGDump(t))
	url := testkit.EmptyDatabase(t)
	b, err := maker.Make(t.Context(), backup.Daily)
	if err != nil {
		t.Fatal(err)
	}
	whole := storage.File(b.Name)
	changed := bytes.Clone(whole)
	changed[len(changed)/2] ^= 1
	for name, c := range map[string]struct {
		content []byte
		key     age.Identity
		want    string
	}{
		"another key":        {whole, newKey(t), "another key"},
		"cut off":            {whole[:len(whole)/2], key, "damaged"},
		"last byte missing":  {whole[:len(whole)-1], key, "damaged"},
		"one bit is changed": {changed, key, "damaged"},
		"something else":     {[]byte("hello"), key, "cannot be decrypted"},
	} {
		storage.Save(b.Name, c.content)
		err := backup.Restore(t.Context(), maker.Storage(), b.Name, []age.Identity{c.key}, testkit.PGRestore(t, url))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Restore = %v, want %q", name, err, c.want)
		}
		if tables, err := backup.Tables(t.Context(), url); err != nil || len(tables) > 0 {
			t.Errorf("%s: the database has %v, %v; want nothing half restored", name, tables, err)
		}
	}
}

func TestFailedDumpIsNoBackup(t *testing.T) {
	server := testkit.ServerURL()
	for name, c := range map[string]struct {
		setting func(t *testing.T) string // of the path of pg_dump
		url     string
		before  func(http.ResponseWriter, *http.Request) bool
		want    string
	}{
		"not in PATH":       {func(t *testing.T) string { t.Setenv("PATH", t.TempDir()); return "" }, server, nil, "pg_dump is not in PATH"},
		"wrong setting":     {func(*testing.T) string { return "/s3cret/pg_dump" }, server, nil, "BACKUP_PG_DUMP is not the path"},
		"another program":   {func(*testing.T) string { return "/bin/echo" }, server, nil, "does not say its version"},
		"older than server": {old, server, nil, "pg_dump 9.6.1 is older than the database server"},
		"fails at once":     {script("echo 'no such lock' >&2; exit 1"), server, nil, "pg_dump failed: exit status 1: no such lock"},
		"fails halfway":     {script(long + "; echo 'connection lost' >&2; exit 1"), server, nil, "exit status 1: connection lost"},
		"is killed halfway": {script(long + "; kill -9 $$"), server, nil, "signal: killed"},
		"writes nothing":    {script("exit 0"), server, nil, "did not write a backup"},
		"writes other text": {script("echo hello"), server, nil, "did not write a backup"},
		"no database":       {script(good), "postgres://app:s3cret@127.0.0.1:1/app", nil, "cannot reach the database"},
		"storage refuses":   {script(good), server, answer("PUT", http.StatusForbidden), "403 Forbidden, AccessDenied"},
		"storage refuses it halfway while pg_dump is silent": {
			script(long + "; exec sleep 60"), server, answer("PUT", http.StatusForbidden), "403 Forbidden, AccessDenied"},
		"it is not there afterwards":     {script(good), server, list("<ListBucketResult/>"), "does not have daily/"},
		"it has another size afterwards": {script(good), server, list(""), "the storage has 7 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			maker, storage, _ := newMaker(t, c.url, c.setting(t))
			storage.Before = c.before
			start := time.Now()
			_, err := maker.Make(t.Context(), backup.Daily)
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("Make = %v, want %q", err, c.want)
			}
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("it took %v", took)
			}
			afterwards := strings.HasSuffix(name, "afterwards")
			if (storage.Files() != nil) != afterwards || storage.Unfinished() != 0 {
				t.Errorf("left %q and %d uploads", storage.Files(), storage.Unfinished())
			}
		})
	}
}

func script(s string) func(*testing.T) string {
	return func(t *testing.T) string { return fake(t, s) }
}

func old(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "pg_dump")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 'pg_dump (PostgreSQL) 9.6.1'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// answer refuses the requests with a method.
func answer(method string, status int) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == method {
			testkit.StorageError(w, status, "AccessDenied")
		}
		return r.Method == method
	}
}

// list answers what there is, or without a content that each file has 7 bytes.
func list(content string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "GET" {
			fmt.Fprint(w, cmp.Or(content, "<ListBucketResult><Contents><Key>"+r.URL.Query().Get("prefix")+"</Key><Size>7</Size></Contents></ListBucketResult>"))
		}
		return r.Method == "GET"
	}
}

// Other users of the server see the arguments of each program. Its environment they do
// not see, but no other secret belongs there.
func TestWhatPGDumpIsTold(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen")
	t.Setenv("APP_KEY", "s3cret-of-the-app")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("LANGUAGE", "de")
	t.Setenv("PGSSLMODE", "disable")
	maker, _, _ := newMaker(t, testkit.ServerURL(), fake(t, `echo "$@" > `+seen+`; env >> `+seen+"; "+good))
	if _, err := maker.Make(t.Context(), backup.Daily); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	arguments, env, _ := strings.Cut(string(content), "\n")
	if strings.Contains(arguments, "postgres://") || strings.Contains(arguments, "password=") {
		t.Errorf("arguments = %s", arguments)
	}
	for _, name := range []string{"PGPASSWORD=", "PGHOST=", "PATH=", "HOME=", "LC_ALL=C", "PGSSLMODE=disable"} {
		if !strings.Contains(env, name) {
			t.Errorf("the environment has no %s", name)
		}
	}
	if strings.Contains(env, "de_DE") || strings.Contains(env, "LANGUAGE") {
		t.Errorf("pg_dump would not speak English: %s", env)
	}
	if strings.Contains(env, "s3cret-of-the-app") {
		t.Error("pg_dump gets a secret of the app")
	}
}

func TestListAndCheck(t *testing.T) {
	t.Parallel()
	maker, storage, _ := newMaker(t, "", "")
	maker.SetClock(time.Date(2027, 1, 31, 9, 0, 0, 0, time.UTC))
	if b, problem, err := maker.Check(t.Context()); err != nil || problem == nil || b.Name != "" {
		t.Errorf("Check = %+v, %v, %v; want none", b, problem, err)
	}
	const app = settings.BackupName + "-app.example.com-"
	for _, name := range []string{
		"daily/" + app + "20270130T030000Z-v1.4.0.dump.age", "weekly/" + app + "20270131T030000Z-v1.4.0-2-gab12.dump.age",
		"other/" + app + "20270129T101500Z-dev.dump.age", "daily/notes.txt", "daily/" + app + "20279999T030000Z-v1.dump.age", "else/" + app + "20280131T030000Z-v1.dump.age",
		"daily/another-app.example.com-20270301T030000Z-v1.dump.age",
	} {
		storage.Save(name, []byte("content"))
	}
	storage.Save("daily/"+app+"20270201T030000Z-v1.4.0.dump.age", nil) // empty, so it is no good
	names := func() (names []string) {
		t.Helper()
		all, err := backup.List(t.Context(), maker.Storage())
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range all {
			names = append(names, b.Name)
		}
		return names
	}
	want := []string{"weekly/" + app + "20270131T030000Z-v1.4.0-2-gab12.dump.age", "daily/" + app + "20270130T030000Z-v1.4.0.dump.age", "other/" + app + "20270129T101500Z-dev.dump.age"}
	if got := names(); !slices.Equal(got, want) {
		t.Fatalf("List = %q, want %q", got, want)
	}

	// One of a test server with the same settings must not hide that this app's are old.
	const staging = "daily/" + settings.BackupName + "-staging.example.com-20270215T030000Z-v1.dump.age"
	storage.Save(staging, []byte("content"))
	if got := names(); len(got) != 4 || got[0] != staging {
		t.Errorf("List = %q, want also the one of the test server", got)
	}
	newest := backup.Backup{Name: want[0], Host: "app.example.com", Made: time.Date(2027, 1, 31, 3, 0, 0, 0, time.UTC), Version: "v1.4.0-2-gab12", Size: 7}
	if got, problem, err := maker.Check(t.Context()); err != nil || problem != nil || got != newest {
		t.Errorf("Check = %+v, %v, %v; want %+v", got, problem, err, newest)
	}
	maker.SetClock(newest.Made.Add(50 * time.Hour))
	if _, problem, err := maker.Check(t.Context()); err != nil || problem == nil || !strings.Contains(problem.Error(), "is 2 days old: "+newest.Name) {
		t.Errorf("Check = %v, %v; want that it is old", problem, err)
	}

	// After BASE_URL was changed there are only those of the old address.
	maker, storage, _ = newMaker(t, "", "")
	storage.Save(staging, []byte("content"))
	_, problem, err := maker.Check(t.Context())
	if err != nil || problem == nil || !strings.Contains(problem.Error(), "of staging.example.com: "+staging) || !strings.Contains(problem.Error(), "app backup") {
		t.Errorf("Check = %v, %v; want the newest of the other address, and what to do", problem, err)
	}
}

func TestBackupThatTakesTooLong(t *testing.T) {
	t.Parallel()
	maker, storage, _ := newMaker(t, testkit.ServerURL(), fake(t, long+"; exec sleep 60"))
	maker.SetTimeout(500 * time.Millisecond)
	start := time.Now()
	_, err := maker.Make(t.Context(), backup.Daily)
	if err == nil || !strings.Contains(err.Error(), "took longer than 500ms") || time.Since(start) > 5*time.Second {
		t.Errorf("Make = %v after %v, want that it took too long", err, time.Since(start))
	}
	if storage.Files() != nil || storage.Unfinished() != 0 {
		t.Errorf("left %q and %d uploads", storage.Files(), storage.Unfinished())
	}
}

func TestCheckAge(t *testing.T) {
	made := time.Date(2027, 1, 31, 3, 0, 0, 0, time.UTC)
	b := backup.Backup{Name: "daily/x", Made: made}
	for after, want := range map[time.Duration]string{0: "", 48 * time.Hour: "", 49 * time.Hour: "is 2 days old: daily/x", -2 * time.Hour: "from the future"} {
		err := backup.CheckAge(b, made.Add(after))
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("after %v: %v, want %q", after, err, want)
		}
	}
	if err := backup.CheckAge(backup.Backup{}, made); err == nil {
		t.Error("no backup at all is fine")
	}
}

func TestCheckPublicKey(t *testing.T) {
	key := newKey(t)
	if err := backup.CheckPublicKey(key.Recipient().String()); err != nil {
		t.Error(err)
	}
	for _, wrong := range []string{"", "age1xyz", "ssh-ed25519 AAAA", key.String(), key.Recipient().String() + "\n" + newKey(t).Recipient().String()} {
		err := backup.CheckPublicKey(wrong)
		if err == nil || wrong != "" && strings.Contains(err.Error(), wrong) {
			t.Errorf("CheckPublicKey(%q) = %v, want an error without the value", wrong, err)
		}
	}
	if err := backup.CheckPublicKey(key.String()); !strings.Contains(err.Error(), "never be on the server") {
		t.Errorf("a private key: %v, want a warning", err)
	}
}

// pg_dump takes no notice of a name that is wrong.
func TestTablesWithoutRowsExist(t *testing.T) {
	testkit.NeedsBackups(t)
	t.Parallel()
	pool := testkit.Database(t)
	for _, table := range settings.BackupWithoutRows {
		var exists bool
		if err := pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM pg_tables WHERE schemaname = 'public' AND tablename = $1)", table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Errorf("settings.BackupWithoutRows has %s, but there is no such table: correct the name, or take it out", table)
		}
	}
	// Restoring would fail at a row that refers to one that is not there.
	rows, _ := pool.Query(t.Context(), `SELECT conrelid::regclass || ' refers to ' || confrelid::regclass FROM pg_constraint
		WHERE contype = 'f' AND confrelid::regclass::text = ANY($1) AND NOT conrelid::regclass::text = ANY($1)`, settings.BackupWithoutRows)
	broken, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, reference := range broken {
		t.Errorf("%s, which has no rows in a backup, so the backup could not be restored: leave out the rows of both or of none", reference)
	}
}

// A column such as token_hash or code_hash lets somebody in, or did.
func TestTablesWithSecretsHaveNoRows(t *testing.T) {
	testkit.NeedsBackups(t)
	t.Parallel()
	rows, _ := testkit.Database(t).Query(t.Context(), `SELECT DISTINCT table_name::text FROM information_schema.columns
		WHERE table_schema = 'public' AND column_name LIKE '%\_hash' AND table_name <> ALL($1)`, settings.BackupWithoutRows)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		t.Errorf("%s seems to hold secrets, and its rows are in the backups: add it to settings.BackupWithoutRows", table)
	}
}

// The end of a dump waits in pg_dump's output while the storage takes the part before it,
// long after pg_dump itself has ended.
func TestSlowUploadLosesNoEndOfTheDump(t *testing.T) {
	t.Parallel()
	maker, storage, _ := newMaker(t, testkit.ServerURL(), fake(t, "printf PGDMP; head -c 8420000 /dev/zero"))
	storage.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("partNumber") == "1" {
			time.Sleep(1500 * time.Millisecond)
		}
		return false
	}
	b, err := maker.Make(t.Context(), backup.Daily)
	if err != nil || b.Size < 8420000 {
		t.Errorf("Make = %+v, %v; want all of the dump", b, err)
	}
}

// pg_restore may end before it has read all, and the rest has to be right too.
func TestRestoreReadsTheWholeFile(t *testing.T) {
	t.Parallel()
	maker, storage, key := newMaker(t, testkit.ServerURL(), fake(t, "printf PGDMP; head -c 3000000 /dev/zero"))
	b, err := maker.Make(t.Context(), backup.Daily)
	if err != nil {
		t.Fatal(err)
	}
	whole := storage.File(b.Name)
	restore := func() error {
		return backup.Restore(t.Context(), maker.Storage(), b.Name, []age.Identity{key}, exec.CommandContext(t.Context(), "head", "-c", "100"))
	}
	storage.Before = func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Length", strconv.Itoa(len(whole)))
		_, _ = w.Write(whole[:70000])
		w.(http.Flusher).Flush()
		time.Sleep(1500 * time.Millisecond) // the network is slow
		_, _ = w.Write(whole[70000:])
		return true
	}
	if err := restore(); err != nil {
		t.Errorf("Restore = %v, want no error", err)
	}
	storage.Before = nil
	storage.Save(b.Name, whole[:len(whole)-1])
	if err := restore(); err == nil || !strings.Contains(err.Error(), "is damaged") {
		t.Errorf("Restore of a file without its end = %v, want that it is damaged", err)
	}
}
