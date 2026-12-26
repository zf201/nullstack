package main

import (
	"net/http"
	"strings"
	"testing"

	"filippo.io/age"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/testkit"
)

// useBackups gives the app a storage of the test's own.
func useBackups(t *testing.T, databaseURL string) *testkit.Storage {
	t.Helper()
	testkit.NeedsBackups(t)
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pgDump := testkit.PGDump(t)
	storage := testkit.NewStorage(t)
	setEnv(t, "DATABASE_URL", databaseURL)
	changeConfig(t, func(cfg *config.Config) {
		cfg.PGDump = pgDump
		cfg.Backup = &backup.Config{
			Storage: storage.Config, Host: "127.0.0.1", PublicKey: key.Recipient().String(), PGDump: pgDump, AlertEmail: "ana@example.com",
		}
	})
	return storage
}

func TestRunBackup(t *testing.T) {
	storage := useBackups(t, migratedDatabase(t))
	command := func(want int, args ...string) (stdout, stderr string) {
		t.Helper()
		var out, problems testkit.Buffer
		if code := run(t.Context(), args, &out, &problems); code != want {
			t.Errorf("run(%q) = %d, %q; want %d", args, code, problems.String(), want)
		}
		return out.String(), problems.String()
	}
	if _, stderr := command(1, "backup", "--status"); stderr != "there is no backup of this app yet\n" {
		t.Errorf("status without a backup = %q", stderr)
	}
	stdout, _ := command(0, "backup")
	files := storage.Files()
	if len(files) != 1 || !strings.HasPrefix(files[0], "other/") || !strings.HasPrefix(stdout, "made "+files[0]+", ") {
		t.Errorf("backup printed %q, and the storage has %q", stdout, files)
	}
	if stdout, _ := command(0, "backup", "--status"); !strings.HasPrefix(stdout, "last good backup: "+files[0]+", 0 min old, ") {
		t.Errorf("status = %q", stdout)
	}
	if stdout, _ := command(0, "backup", "--test-alarm"); !strings.Contains(stdout, "To: ana@example.com\nSubject: nullapp: a test of the alarm") || !strings.Contains(stdout, "look whether it has arrived") {
		t.Errorf("the test of the alarm printed %q, want the mail", stdout)
	}
	storage.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		testkit.StorageError(w, http.StatusForbidden, "InvalidAccessKeyId")
		return true
	}
	if _, stderr := command(1, "backup"); !strings.Contains(stderr, "InvalidAccessKeyId") || strings.Contains(stderr, storage.Config.SecretKey) {
		t.Errorf("a refused backup says %q", stderr)
	}
	changeConfig(t, func(cfg *config.Config) { cfg.Backup = nil })
	if _, stderr := command(1, "backup"); !strings.Contains(stderr, "backups are off") {
		t.Errorf("without backups it says %q", stderr)
	}
}

func TestRunServeMakesABackup(t *testing.T) {
	storage := useBackups(t, migratedDatabase(t))
	app := startServe(t)
	waitFor(t, "the first backup", func() bool { return len(storage.Files()) == 1 })
	app.stop()

	// One that cannot work is said at every start, and does not keep the app from it.
	changeConfig(t, func(cfg *config.Config) { cfg.Backup.PGDump = "/nowhere/pg_dump" })
	app = startServe(t)
	waitFor(t, "the reason why backups will fail", func() bool { return strings.Contains(app.stdout.String(), `"msg":"backups will fail"`) })
	app.stop()
	if log := app.stdout.String(); strings.Contains(log, "nowhere") {
		t.Errorf("log = %s, want it without the value", log)
	}
}
