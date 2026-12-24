// Package testkit gives tests what they need to run against real services.
package testkit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	appdb "example.com/app/db"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/log"
)

const (
	// Only databases with these prefixes are ever dropped. No project's own database
	// has "__" in its name, so on a server with several projects none can match.
	testPrefix     = "nullapp__test_"
	templatePrefix = "nullapp__template_"
	// unfinishedSuffix marks a template that is still being made.
	unfinishedSuffix = "_new"

	// defaultServerURL is the database of compose.yaml.
	defaultServerURL = "postgres://nullapp:nullapp-password@127.0.0.1:55432/nullapp?sslmode=disable" //nolint:gosec // the local database, for tests only
	templateLock     = 0x74656d706c617465                                                            // "template"
)

// Database returns a pool for a new migrated database of the test's own, which is
// dropped after the test. The server is TEST_DATABASE_URL, or the compose one.
func Database(t testing.TB) *pgxpool.Pool {
	t.Helper()
	conn := dial(t)
	defer conn.Close(context.Background()) // releases the lock
	lock(t, conn)
	name := testName()
	// Migrating is slow, so it is done once, and each test copies the result.
	create(t, name, " TEMPLATE "+template(t, conn))

	pool, err := db.Open(context.Background(), at(t, name))
	if err != nil {
		t.Fatalf("test database: %v", err)
	}
	t.Cleanup(pool.Close) // runs before the drop
	return pool
}

// EmptyDatabase returns the address of a new database without any tables, which
// is dropped after the test.
func EmptyDatabase(t testing.TB) string {
	t.Helper()
	name := testName()
	create(t, name, "")
	return at(t, name)
}

// DatabaseOfOwnUser is EmptyDatabase with a superuser of the test's own in the address,
// for tests that change users, which all databases of a server share. It has the name of
// the database.
func DatabaseOfOwnUser(t testing.TB) string {
	t.Helper()
	u, err := url.Parse(EmptyDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	conn := dial(t)
	defer conn.Close(context.Background())
	name, password := strings.TrimPrefix(u.Path, "/"), rand.Text()
	execute(t, conn, "CREATE ROLE "+name+" LOGIN SUPERUSER PASSWORD '"+password+"'")
	t.Cleanup(func() {
		conn := dial(t)
		defer conn.Close(context.Background())
		execute(t, conn, dropUsers(name))
	})
	u.User = url.UserPassword(name, password)
	return u.String()
}

// dropUsers also drops the user that db.CreateLimited makes for the first one.
func dropUsers(name string) string {
	return "DROP ROLE IF EXISTS " + pgx.Identifier{name}.Sanitize() + ", " + pgx.Identifier{name + "_restored"}.Sanitize()
}

// create keeps a connection until the database is dropped. Its lock tells
// DropLeftovers that the test still runs.
func create(t testing.TB, name, options string) {
	t.Helper()
	conn := dial(t)
	t.Cleanup(func() { conn.Close(context.Background()) })
	execute(t, conn, "SELECT pg_advisory_lock($1)", useLock(name))
	execute(t, conn, "CREATE DATABASE "+name+options)
	t.Cleanup(func() { execute(t, conn, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") })
}

func testName() string {
	return testPrefix + strings.ToLower(rand.Text())
}

// testOf returns the name of the test's database for one that was made next to it, as a
// restored backup is, whose name starts the same.
func testOf(name string) string { return name[:min(len(name), len(testPrefix)+len(rand.Text()))] }

// template returns the name of an up to date template database, creating it first
// if needed. The caller holds the template lock.
func template(t testing.TB, conn *pgx.Conn) string {
	t.Helper()
	name := templateName(t)
	var ready bool
	err := conn.QueryRow(context.Background(), "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&ready)
	if err != nil {
		t.Fatalf("test database: %v", err)
	}
	if ready {
		return name
	}

	// It gets its name only when complete, so a killed run leaves no half-made template.
	unfinished := name + unfinishedSuffix
	execute(t, conn, "DROP DATABASE IF EXISTS "+unfinished+" WITH (FORCE)")
	execute(t, conn, "CREATE DATABASE "+unfinished)
	if _, err := db.Migrate(context.Background(), at(t, unfinished), log.New(io.Discard)); err != nil {
		t.Fatalf("migrate the template database: %v", err)
	}
	execute(t, conn, "ALTER DATABASE "+unfinished+" RENAME TO "+name)
	dropOldTemplates(t, conn, name)
	return name
}

// templateName changes whenever a migration of the app or of River does.
func templateName(t testing.TB) string {
	t.Helper()
	hash := sha256.New()
	names, err := fs.Glob(appdb.Migrations, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		content, err := fs.ReadFile(appdb.Migrations, name)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(hash, name)
		hash.Write(content)
	}
	river, err := rivermigrate.New(riverpgxv5.New(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range river.AllVersions() {
		io.WriteString(hash, m.SQLUp)
	}
	return templatePrefix + hex.EncodeToString(hash.Sum(nil)[:8])
}

// dropOldTemplates removes templates of earlier migrations. One that is in use
// stays: Postgres would wait five seconds for it, and with it every other test.
func dropOldTemplates(t testing.TB, conn *pgx.Conn, keep ...string) {
	t.Helper()
	rows, _ := conn.Query(context.Background(),
		`SELECT datname FROM pg_database WHERE starts_with(datname, $1) AND datname <> ALL($2)
			AND NOT EXISTS (SELECT FROM pg_stat_activity AS used WHERE used.datname = pg_database.datname)`, templatePrefix, keep)
	old, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("list old templates: %v", err)
	}
	for _, name := range old {
		if _, err := conn.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()); err != nil {
			t.Logf("kept old template %s: %v", name, err)
		}
	}
}

// lock keeps other test processes out until conn is closed.
func lock(t testing.TB, conn *pgx.Conn) {
	t.Helper()
	execute(t, conn, "SELECT pg_advisory_lock($1)", int64(templateLock))
}

func execute(t testing.TB, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("test database: %s: %v", sql, err)
	}
}

// dial connects to the database from which the others are created and dropped.
func dial(t testing.TB) *pgx.Conn {
	t.Helper()
	conn, err := connect(context.Background(), ServerURL())
	if err != nil {
		t.Fatalf("cannot reach the test database, run: null db up (%v)", err)
	}
	return conn
}

// connect is pgx.Connect for an address whose errors cannot show the password.
func connect(ctx context.Context, url string) (*pgx.Conn, error) {
	if err := db.CheckAddress(url); err != nil {
		return nil, err
	}
	return pgx.Connect(ctx, url)
}

// ServerURL is where the test databases are made: TEST_DATABASE_URL, or the database
// of compose.yaml.
func ServerURL() string {
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	return defaultServerURL
}

// at returns the server's address with another database name.
func at(t testing.TB, name string) string {
	t.Helper()
	u, err := url.Parse(ServerURL())
	if err != nil {
		t.Fatal("TEST_DATABASE_URL is not a valid URL") // the error would show the password
	}
	u.Path = "/" + name
	return u.String()
}
