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
	kept, err := backup.KeepForDeploy(t.Context(), t.TempDir(), address(pool), testkit.PGDump(t), "20270131-025500-1a2b3c4")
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
		return backup.KeepForDeploy(t.Context(), folder, testkit.ServerURL(), fake(t, script), "v2")
	}
	if _, err := keep(long + "; echo 'connection lost' >&2; exit 1"); err == nil || !strings.Contains(err.Error(), "connection lost") {
		t.Errorf("Keep = %v, want why it failed", err)
	}
	// That cost no backup, only what the killed process left.
	rest := append([]string{"20200102T000000Z-v1.dump.partial", "mine.dump"}, old...)
	slices.Sort(rest)
	if got := filesIn(t, folder); !slices.Equal(got, rest) {
		t.Errorf("a failed backup left %q, want %q", got, rest)
	}

	kept, err := keep(good)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(kept.Deleted, old[:9-(settings.BackupsKept-1)]) {
		t.Errorf("it says that it deleted %q", kept.Deleted)
	}
	want := append([]string{"20200102T000000Z-v1.dump.partial", "mine.dump", filepath.Base(kept.Path)}, old[9-(settings.BackupsKept-1):]...)
	slices.Sort(want)
	if got := filesIn(t, folder); !slices.Equal(got, want) {
		t.Errorf("the folder has %q, want %q", got, want)
	}
}

// A deploy that fails is tried again, each time with the same version. The backup from
// before the first try is the one that counts, and older versions keep theirs.
func TestKeepAgainWithTheSameVersion(t *testing.T) {
	folder := t.TempDir()
	write := func(name string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	var stay []string
	for i := range settings.BackupsKept - 1 {
		stay = append(stay, write(fmt.Sprintf("2020010%dT000000Z-v1.dump", i+1)))
	}
	stay = append(stay, write("20200201T000000Z-v2.dump"))
	middle, last := write("20200202T000000Z-v2.dump"), write("20200203T000000Z-v2.dump")

	if _, err := backup.KeepForDeploy(t.Context(), folder, testkit.ServerURL(), fake(t, "exit 1"), "v2"); err == nil {
		t.Fatal("a pg_dump that failed made a backup")
	}
	if got, want := filesIn(t, folder), append(slices.Clone(stay), middle, last); !slices.Equal(got, want) {
		t.Errorf("after a failure the folder has %q, want %q", got, want)
	}
	kept, err := backup.KeepForDeploy(t.Context(), folder, testkit.ServerURL(), fake(t, good), "v2")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := filesIn(t, folder), append(slices.Clone(stay), filepath.Base(kept.Path)); !slices.Equal(got, want) {
		t.Errorf("the folder has %q, want %q", got, want)
	}
	// The next version counts all of them.
	if _, err := backup.KeepForDeploy(t.Context(), folder, testkit.ServerURL(), fake(t, good), "v3"); err != nil {
		t.Fatal(err)
	}
	if got := filesIn(t, folder); len(got) != settings.BackupsKept || !slices.Contains(got, "20200201T000000Z-v2.dump") {
		t.Errorf("after the next version the folder has %q, want %d", got, settings.BackupsKept)
	}
}

// What pg_dump says about a connection has the host, the user or the database in it.
func TestKeepDoesNotSayWhereTheDatabaseIs(t *testing.T) {
	for _, said := range []string{
		`pg_dump: error: connection to server at "s3cret.example.com" (192.0.2.1), port 5432 failed: Connection refused`,
		`pg_dump: error: connection to server at "192.0.2.1", port 5432 failed: FATAL:  password authentication failed for user "s3cret"`,
		`pg_dump: [archiver (db)] connection to database "s3cret" failed: could not connect to server: Connection refused`,
		`pg_dump: error: could not translate host name "s3cret.example.com" to address: nodename nor servname provided`,
	} {
		_, err := backup.KeepForDeploy(t.Context(), t.TempDir(), testkit.ServerURL(), fake(t, "cat >&2 <<'E'\n"+said+"\nE\nexit 3"), "v2")
		if err == nil || !strings.Contains(err.Error(), "pg_dump failed: exit status 3: it lost its connection") || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "192.0.2.1") {
			t.Errorf("Keep = %v, want the exit code and nothing of the address", err)
		}
	}
}

// What a person has made may be the only good one on a bad day. Nothing deletes it but they,
// also not a copy of the same second or a full disk.
func TestCopiesOfAPersonStay(t *testing.T) {
	folder := t.TempDir()
	var stay []string
	for i := range settings.BackupsKept + 2 {
		stay = append(stay, fmt.Sprintf("2020010%dT000000Z-v2.by-hand.dump", i+1))
		if err := os.WriteFile(filepath.Join(folder, stay[i]), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	deploys := []string{"20200101T000000Z-v1.dump", "20200102T000000Z-v2.dump"}
	for _, name := range deploys {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // in the same second, or not
		kept, err := backup.Keep(t.Context(), folder, testkit.ServerURL(), fake(t, good), "v2")
		if err != nil || len(kept.Deleted) > 0 || !strings.HasSuffix(kept.Path, "Z-v2.by-hand.dump") {
			t.Fatalf("Keep = %+v, %v", kept, err)
		}
		stay = append(stay, filepath.Base(kept.Path))
	}
	kept, err := backup.KeepForDeploy(t.Context(), folder, testkit.ServerURL(), fake(t, good), "v3")
	if err != nil || len(kept.Deleted) > 0 {
		t.Fatalf("KeepForDeploy = %+v, %v; two copies of deploys are not too many", kept, err)
	}
	want := slices.Concat(stay, deploys, []string{filepath.Base(kept.Path)})
	slices.Sort(want)
	if got := filesIn(t, folder); !slices.Equal(got, want) {
		t.Errorf("the folder has %q, want %q", got, want)
	}
	full := &fs.PathError{Op: "write", Err: syscall.ENOSPC}
	if _, deleted, err := backup.WriteOrMakeRoom(folder, "20200901T000000Z-v9.dump", "-v9.dump", func(io.Writer) error { return full }); err == nil || len(deleted) > 0 {
		t.Errorf("a full disk: deleted %q, %v; want nothing", deleted, err)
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
	kept, err := backup.KeepForDeploy(t.Context(), folder, testkit.ServerURL(), fake(t, good), "v2")
	if err != nil {
		t.Fatal(err)
	}
	if got := filesIn(t, folder); len(got) != settings.BackupsKept || !slices.Contains(got, filepath.Base(kept.Path)) {
		t.Errorf("the folder has %q, want %d with the new one", got, settings.BackupsKept)
	}
}

func TestKeepNeedsAFolder(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "missing", "s3cret")
	if _, err := backup.KeepForDeploy(t.Context(), folder, testkit.ServerURL(), fake(t, good), "v2"); err == nil || !strings.Contains(err.Error(), "no such file or directory") || strings.Contains(err.Error(), "s3cret") {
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

// Old backups may be what fills the disk. Then they go for the new one, but not the last.
func TestAFullDiskCostsOldBackups(t *testing.T) {
	const name, ending = "20200901T000000Z-v2.dump", "-v2.dump"
	full := &fs.PathError{Op: "write", Err: syscall.ENOSPC}
	for has, stay := range map[int]int{0: 0, 1: 1, settings.BackupsKept + 2: max(1, settings.BackupsKept-1)} {
		for _, helps := range []bool{true, false} {
			folder := t.TempDir()
			for i := range has {
				if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("202001%02dT000000Z-v1.dump", i+1)), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			tries, want := 0, stay
			_, deleted, err := backup.WriteOrMakeRoom(folder, name, ending, func(w io.Writer) error {
				if tries++; tries == 1 || !helps {
					return full
				}
				_, err := io.WriteString(w, "PGDMP")
				return err
			})
			if made := helps && has > stay; made {
				want++
			} else if err == nil {
				t.Errorf("%d backups, room helps %t: no error", has, helps)
			}
			if len(deleted) != has-stay {
				t.Errorf("%d backups: it says that it deleted %q", has, deleted)
			}
			if got := filesIn(t, folder); len(got) != want || err != nil && !strings.Contains(err.Error(), "no space left") {
				t.Errorf("%d backups, room helps %t: %q, %v; want %d", has, helps, got, err, want)
			}
		}
	}
}
