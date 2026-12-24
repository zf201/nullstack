package testkit

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestDatabasesAreSeparate(t *testing.T) {
	ctx := context.Background()
	one, other := Database(t), Database(t)
	if _, err := one.Exec(ctx, "CREATE TABLE only_here (id int)"); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := other.QueryRow(ctx, "SELECT to_regclass('only_here') IS NOT NULL").Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Error("a table made in one database shows up in the other")
	}
}

func TestDatabaseIsMigratedAndDroppedAfterTheTest(t *testing.T) {
	ctx := context.Background()
	var name string
	t.Run("use", func(t *testing.T) {
		pool := Database(t)
		var migrated bool
		err := pool.QueryRow(ctx, "SELECT current_database(), to_regclass('river_job') IS NOT NULL").Scan(&name, &migrated)
		if err != nil {
			t.Fatal(err)
		}
		if !migrated {
			t.Error("database is not migrated")
		}
	})
	if exists(t, admin(t), name) {
		t.Errorf("database %s was not dropped", name)
	}
}

func TestDropOldTemplatesTouchesOnlyUnusedTemplates(t *testing.T) {
	ctx := context.Background()
	conn := admin(t)
	lock(t, conn) // other packages are creating databases from the real template
	suffix := shortSuffix()
	current := templatePrefix + "current_" + suffix
	unused := templatePrefix + "unused_" + suffix
	used := templatePrefix + "used_" + suffix
	foreign := "other_" + suffix
	for _, name := range []string{current, unused, used, foreign} {
		execute(t, conn, "CREATE DATABASE "+name)
		t.Cleanup(func() { drop(t, name) })
	}
	user, err := pgx.Connect(ctx, at(t, used))
	if err != nil {
		t.Fatal(err)
	}
	defer user.Close(ctx)

	// Keeps the real template, so the other test processes need not rebuild it.
	begin := time.Now()
	dropOldTemplates(t, conn, current, templateName(t))
	if took := time.Since(begin); took > 4*time.Second {
		t.Errorf("it took %v, want no waiting for the one in use", took)
	}

	for name, want := range map[string]bool{current: true, unused: false, used: true, foreign: true} {
		if got := exists(t, conn, name); got != want {
			t.Errorf("%s exists = %t, want %t", name, got, want)
		}
	}
}

// fatalRecorder stands in for a test that is expected to fail.
type fatalRecorder struct {
	testing.TB
	message string
}

func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.message = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func TestDatabaseSaysHowToStartTheServer(t *testing.T) {
	t.Setenv("TEST_DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app?sslmode=disable")
	r := &fatalRecorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		Database(r)
	}()
	<-done
	if !strings.Contains(r.message, "run: null db up") || strings.Contains(r.message, "s3cret") {
		t.Errorf("failure = %q, want the command to run and no password", r.message)
	}
}

func exists(t *testing.T, conn *pgx.Conn, name string) bool {
	t.Helper()
	var found bool
	err := conn.QueryRow(context.Background(), "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&found)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// admin is a connection to the test server for the length of the test.
func admin(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := dial(t)
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

func drop(t *testing.T, name string) {
	t.Helper()
	conn := dial(t)
	defer conn.Close(context.Background())
	execute(t, conn, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
}

// shortSuffix makes names unique that already have a long prefix: Postgres cuts
// them off after 63 bytes.
func shortSuffix() string {
	return strings.TrimPrefix(testName(), testPrefix)[:10]
}
