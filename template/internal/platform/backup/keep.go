package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"example.com/app/internal/settings"
)

// Kept is a backup in a folder of this computer. It is not encrypted: whoever can read it
// can read .env next to it too, and so the database.
type Kept struct {
	Path    string
	Made    time.Time
	Size    int64
	Deleted []string // the names of old ones in the folder that went for this one
}

// keptName is such as 20270131T030000Z-20270131-025500-1a2b3c4.dump: when it was made, in
// UTC, and by which version of the app. The names sort by time. One that a person has made
// ends with byHand, and nothing here ever deletes it.
var keptName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[A-Za-z0-9._-]+\.dump$`)

const byHand = ".by-hand.dump"

// unfinished ends the name of a backup that is still written.
const unfinished = ".partial"

// Keep saves the database for a person in a folder of this computer, which it makes if only
// that is missing. It deletes no other backup, whatever happens: on a bad day somebody may
// make several, and need the first. It needs no storage and no key. A folder that exists
// keeps its rights, but the files are only for their owner.
func Keep(ctx context.Context, folder, databaseURL, pgDump, version string) (Kept, error) {
	return keep(ctx, folder, databaseURL, pgDump, version, false)
}

// KeepForDeploy is Keep before migrations. It leaves settings.BackupsKept of those that
// deploys have made: deleteOld says which. An error together with a backup means that this
// one is good, but an old one could not be deleted.
func KeepForDeploy(ctx context.Context, folder, databaseURL, pgDump, version string) (Kept, error) {
	return keep(ctx, folder, databaseURL, pgDump, version, true)
}

func keep(ctx context.Context, folder, databaseURL, pgDump, version string, deploy bool) (Kept, error) {
	ctx, cancel := context.WithTimeout(ctx, settings.BackupTimeout)
	defer cancel()
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return Kept{}, fmt.Errorf("cannot make the folder for backups: %w", withoutPath(err))
	}
	ending := "-" + notInName.ReplaceAllString(version, "_")
	if deploy {
		ending += ".dump"
	} else {
		ending += byHand
	}
	k, name := Kept{}, ""
	for { // the name has the second, and must not be the one of another backup
		k.Made = time.Now().UTC().Truncate(time.Second)
		name = k.Made.Format(nameTime) + ending
		k.Path = filepath.Join(folder, name)
		if _, err := os.Lstat(k.Path); err != nil || ctx.Err() != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	// What killed processes left is no backup, and may be what fills the disk.
	leftErr := deleteUnfinished(folder)
	write := func(w io.Writer) error {
		cmd, err := dumpCommand(ctx, databaseURL, pgDump)
		if err != nil {
			return err
		}
		return runDump(ctx, cmd, w)
	}
	var err error
	if deploy {
		k.Size, k.Deleted, err = writeOrMakeRoom(folder, name, ending, write)
	} else {
		k.Size, err = writeWhole(k.Path, write)
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Kept{}, fmt.Errorf("the backup took longer than %v: %w", settings.BackupTimeout, ctx.Err())
	case ctx.Err() != nil:
		return Kept{}, fmt.Errorf("the backup was interrupted: %w", ctx.Err())
	case isFull(err):
		return Kept{}, fmt.Errorf("%w: make room there, such as by deleting old backups in %s", err, folder)
	case err != nil:
		return Kept{}, withoutConnection(err)
	}
	if deploy {
		var deleted []string
		deleted, err = deleteOld(folder, ending, name, settings.BackupsKept)
		k.Deleted = append(k.Deleted, deleted...)
	}
	if err = errors.Join(leftErr, err); err != nil {
		return k, fmt.Errorf("cannot delete old backups: %w", withoutPath(err))
	}
	return k, nil
}

// writeOrMakeRoom writes the backup. Only if the disk is full, it deletes old ones first and
// tries once more: a backup that fails for another reason must not cost a good one.
func writeOrMakeRoom(folder, name, ending string, write func(io.Writer) error) (size int64, deleted []string, err error) {
	path := filepath.Join(folder, name)
	size, err = writeWhole(path, write)
	if !isFull(err) {
		return size, nil, err
	}
	if deleted, _ = deleteOld(folder, ending, "", settings.BackupsKept); len(deleted) == 0 {
		return 0, nil, err
	}
	size, err = writeWhole(path, write)
	return size, deleted, err
}

func isFull(err error) bool { return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) }

// writeWhole makes a file that only its owner can read. It has its name only once all of
// it is on the disk, so what has the name of a backup is one, also after a full disk or a
// crash.
func writeWhole(path string, write func(io.Writer) error) (size int64, err error) {
	// What a killed process left has the same name only if it was made in this second.
	file, err := os.OpenFile(path+unfinished, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, fmt.Errorf("cannot write the backup: %w", withoutPath(err))
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(path + unfinished)
		}
	}()
	if err := write(file); err != nil {
		if _, ok := errors.AsType[*fs.PathError](err); ok {
			return 0, fmt.Errorf("cannot write the backup: %w", withoutPath(err))
		}
		return 0, err
	}
	info, err := file.Stat()
	if err == nil {
		err = errors.Join(file.Sync(), file.Close())
	}
	if err == nil {
		err = os.Rename(path+unfinished, path)
	}
	if err != nil {
		return 0, fmt.Errorf("cannot write the backup: %w", withoutPath(err))
	}
	return info.Size(), nil
}

// deleteUnfinished deletes what killed processes left. One that is still written has
// changed a moment ago, and stays.
func deleteUnfinished(folder string) error {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name, partial := strings.CutSuffix(e.Name(), unfinished)
		if !partial || !e.Type().IsRegular() || !keptName.MatchString(name) {
			continue
		}
		if info, infoErr := e.Info(); infoErr == nil && time.Since(info.ModTime()) > settings.BackupTimeout {
			err = errors.Join(err, os.Remove(filepath.Join(folder, e.Name())))
		}
	}
	return err
}

// deleteOld leaves the newest backups, and always the one that was just made: if the clock
// was wrong once, others may look newer. Without one that was just made, it leaves room for
// one, but never deletes the last good backup.
//
// A deploy that is tried again and again makes a backup each time. So that those do not
// push out the older ones, they share one place: of the version that runs now, the first
// backup stays, which is from before the first try, and the last one.
//
// Those that a person has made do not count, and stay, as do files with other names.
func deleteOld(folder, ending, made string, keep int) (deleted []string, err error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var others, same []string // ReadDir sorts them, so the oldest comes first
	for _, e := range entries {
		switch name := e.Name(); {
		case !e.Type().IsRegular() || !keptName.MatchString(name) || strings.HasSuffix(name, byHand) || name == made:
		case name[len(nameTime):] == ending:
			same = append(same, name)
		default:
			others = append(others, name)
		}
	}
	stay, sameStay := keep-1, 1
	if made == "" {
		stay, sameStay = max(1, stay), 2
	}
	old := others[:max(0, len(others)-stay)]
	if len(same) > sameStay {
		old = append(slices.Clone(old), same[1:len(same)-(sameStay-1)]...)
	}
	for _, name := range old {
		if removeErr := os.Remove(filepath.Join(folder, name)); removeErr != nil {
			err = errors.Join(err, removeErr)
			continue
		}
		deleted = append(deleted, name)
	}
	return deleted, err
}

// withoutPath leaves only the reason, such as "no space left on device".
func withoutPath(err error) error {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return e.Err
	}
	if e, ok := errors.AsType[*os.LinkError](err); ok {
		return e.Err
	}
	return err
}

// Upload encrypts a backup of Keep and saves it in the storage, among those made by hand.
func (m *Maker) Upload(ctx context.Context, k Kept) (Backup, error) {
	file, err := os.Open(k.Path)
	if err != nil {
		return Backup{}, err
	}
	defer file.Close()
	return m.save(ctx, Other, k.Made, func(_ context.Context, w io.Writer) error {
		return m.encrypt(w, func(encrypted io.Writer) error {
			_, err := io.Copy(encrypted, file)
			return err
		})
	})
}
