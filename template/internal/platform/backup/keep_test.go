package backup_test

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

func filesIn(t *testing.T, folder string) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestKeptBackupIsWholeAndCanBeUploaded(t *testing.T) {
	pool := testkit.Database(t)
	testkit.Exec(t, pool, "CREATE TABLE test_numbers AS SELECT i FROM generate_series(1, 1000) AS i")
	maker, storage, key := newMaker(t, address(pool), testkit.PGDump(t))
	kept, err := backup.Keep(t.Context(), t.TempDir(), address(pool), testkit.PGDump(t), "20270131-025500-1a2b3c4")
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(kept.Path)
	if err != nil || !bytes.HasPrefix(content, []byte("PGDMP")) || int64(len(content)) != kept.Size {
		t.Errorf("Keep = %+v, and the file has %d bytes, %v", kept, len(content), err)
	}
	if want := kept.Made.Format("20060102T150405Z") + "-20270131-025500-1a2b3c4.dump"; filepath.Base(kept.Path) != want {
		t.Errorf("the name is %s, want %s", filepath.Base(kept.Path), want)
	}
	uploaded, err := maker.Upload(t.Context(), kept)
	if err != nil || !strings.HasPrefix(uploaded.Name, "other/") || !uploaded.Made.Equal(kept.Made) || !slices.Equal(storage.Files(), []string{uploaded.Name}) {
		t.Fatalf("Upload = %+v, %v; the storage has %q", uploaded, err, storage.Files())
	}
	url := testkit.EmptyDatabase(t)
	if err := backup.Restore(t.Context(), maker.Storage(), uploaded.Name, []age.Identity{key}, testkit.PGRestore(t, url)); err != nil {
		t.Fatal(err)
	}
	if tables, err := backup.Tables(t.Context(), url); err != nil || !slices.Contains(tables, backup.Table{Name: "test_numbers", Rows: 1000}) {
		t.Errorf("the restored tables are %v, %v", tables, err)
	}
}

func TestKeepDeletesOldOnes(t *testing.T) {
	folder := t.TempDir()
	write := func(name string, age time.Duration) {
		path := filepath.Join(folder, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, time.Now().Add(-age), time.Now().Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	var old []string
	for i := range 9 {
		old = append(old, fmt.Sprintf("2020010%dT000000Z-v1.dump", i+1))
		write(old[i], 0)
	}
	write("20200101T000000Z-v1.dump.partial", 2*settings.BackupTimeout) // of a killed process
	write("20200102T000000Z-v1.dump.partial", 0)                        // still written
	write("mine.dump", 2*settings.BackupTimeout)

	keep := func(script string) (backup.Kept, error) {
		return backup.Keep(t.Context(), folder, testkit.ServerURL(), fake(t, script), "v2")
	}
	before := filesIn(t, folder)
	if _, err := keep(long + "; echo 'connection lost' >&2; exit 1"); err == nil || !strings.Contains(err.Error(), "connection lost") {
		t.Errorf("Keep = %v, want why it failed", err)
	}
	if got := filesIn(t, folder); !slices.Equal(got, before) {
		t.Errorf("a failed backup left %q, want %q", got, before)
	}

	kept, err := keep(good)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{"20200102T000000Z-v1.dump.partial", "mine.dump", filepath.Base(kept.Path)}, old[9-(settings.BackupsKept-1):]...)
	slices.Sort(want)
	if got := filesIn(t, folder); !slices.Equal(got, want) {
		t.Errorf("the folder has %q, want %q", got, want)
	}
}

// If the clock was wrong once, the new backup is not the newest by its name.
func TestKeepNeverDeletesTheNewBackup(t *testing.T) {
	folder := t.TempDir()
	for i := range settings.BackupsKept + 2 {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("2099010%dT000000Z-v1.dump", i+1)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := backup.Keep(t.Context(), folder, testkit.ServerURL(), fake(t, good), "v2")
	if err != nil {
		t.Fatal(err)
	}
	if got := filesIn(t, folder); len(got) != settings.BackupsKept || !slices.Contains(got, filepath.Base(kept.Path)) {
		t.Errorf("the folder has %q, want %d with the new one", got, settings.BackupsKept)
	}
}

func TestKeepNeedsAFolder(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "missing", "s3cret")
	if _, err := backup.Keep(t.Context(), folder, testkit.ServerURL(), fake(t, good), "v2"); err == nil || !strings.Contains(err.Error(), "no such file or directory") || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("Keep = %v, want that the folder above is missing", err)
	}
}

// A full disk leaves nothing that looks like a backup, and says so.
func TestAFileThatCannotBeWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.dump")
	full := &fs.PathError{Op: "write", Path: path, Err: syscall.ENOSPC}
	_, err := backup.WriteWhole(path, func(w io.Writer) error {
		io.WriteString(w, "PGDMP")
		return full
	})
	if err == nil || err.Error() != "cannot write the backup: no space left on device" {
		t.Errorf("error = %v", err)
	}
	if left := filesIn(t, filepath.Dir(path)); left != nil {
		t.Errorf("it left %q", left)
	}
}
