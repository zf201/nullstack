package testkit

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/settings"
)

// NeedsBackups skips a test in an app that makes none.
func NeedsBackups(t testing.TB) {
	t.Helper()
	if !settings.UsesBackups {
		t.Skip("settings.UsesBackups is false")
	}
}

// PGDump returns the path of a pg_dump of the version of the test databases, so that
// what it writes can be restored there: the one in PATH, or else a script that runs the
// one in the server's container.
func PGDump(t testing.TB) string {
	t.Helper()
	server, err := db.ServerVersion(context.Background(), ServerURL())
	if err != nil {
		t.Fatalf("cannot reach the test database, run: null db up (%v)", err)
	}
	if path, version, err := backup.FindPGDump(context.Background(), "", server); err == nil && db.Major(version) == db.Major(server) {
		return path
	}
	local, err := db.ParseLocal(ServerURL())
	if err != nil {
		t.Fatal(err)
	}
	id, err := local.Container(context.Background())
	if err != nil {
		t.Fatalf("the test needs the pg_dump and pg_restore of Postgres %d in PATH: %v", db.Major(server), err)
	}
	path := filepath.Join(t.TempDir(), "pg_dump")
	// Without PGHOST it uses the socket, where the image lets everyone in.
	script := "#!/bin/sh\nexec docker exec --env PGUSER --env PGDATABASE " + id + " pg_dump \"$@\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// PGRestore returns a pg_restore into the test database at url, which reads the backup
// from its standard input.
func PGRestore(t testing.TB, url string) *exec.Cmd {
	t.Helper()
	cmd, err := backup.RestoreCommand(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	return cmd
}
