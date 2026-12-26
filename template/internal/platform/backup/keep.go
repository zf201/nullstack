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
	"time"

	"example.com/app/internal/settings"
)

// Kept is a backup in a folder of this computer. It is not encrypted: whoever can read it
// can read .env next to it too, and so the database.
type Kept struct {
	Path string
	Made time.Time
	Size int64
}

// keptName is such as 20270131T030000Z-20270131-025500-1a2b3c4.dump: when it was made, in
// UTC, and by which version of the app. The names sort by time.
var keptName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[A-Za-z0-9._-]+\.dump$`)

// unfinished ends the name of a backup that is still written.
const unfinished = ".partial"

// Keep saves the database in a folder of this computer, which it makes if only that is
// missing, and deletes all but the newest settings.BackupsKept there. It needs no storage
// and no key. If the backup fails, nothing is deleted. An error together with a backup
// means that this one is good, but an old one could not be deleted.
func Keep(ctx context.Context, folder, databaseURL, pgDump, version string) (Kept, error) {
	ctx, cancel := context.WithTimeout(ctx, settings.BackupTimeout)
	defer cancel()
	cmd, err := dumpCommand(ctx, databaseURL, pgDump)
	if err != nil {
		return Kept{}, err
	}
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return Kept{}, fmt.Errorf("cannot make the folder for backups: %w", withoutPath(err))
	}
	k := Kept{Made: time.Now().UTC().Truncate(time.Second)}
	name := k.Made.Format(nameTime) + "-" + notInName.ReplaceAllString(version, "_") + ".dump"
	k.Path = filepath.Join(folder, name)
	k.Size, err = writeWhole(k.Path, func(w io.Writer) error { return runDump(ctx, cmd, w) })
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Kept{}, fmt.Errorf("the backup took longer than %v: %w", settings.BackupTimeout, ctx.Err())
	case ctx.Err() != nil:
		return Kept{}, fmt.Errorf("the backup was interrupted: %w", ctx.Err())
	case err != nil:
		return Kept{}, err
	}
	if err := deleteOld(folder, name, settings.BackupsKept); err != nil {
		return k, fmt.Errorf("cannot delete old backups: %w", withoutPath(err))
	}
	return k, nil
}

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

// deleteOld leaves the newest backups, and always the one that was just made: if the clock
// was wrong once, others may look newer. It also deletes what killed processes left.
// Files with other names are not from here, and stay.
func deleteOld(folder, made string, keep int) error {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	var old []string
	for _, e := range entries {
		name, partial := strings.CutSuffix(e.Name(), unfinished)
		if !e.Type().IsRegular() || !keptName.MatchString(name) || name == made {
			continue
		}
		if !partial {
			old = append(old, name)
			continue
		}
		// One that is still written has changed a moment ago.
		if info, infoErr := e.Info(); infoErr == nil && time.Since(info.ModTime()) > settings.BackupTimeout {
			err = errors.Join(err, os.Remove(filepath.Join(folder, e.Name())))
		}
	}
	slices.Sort(old)
	for _, name := range old[:max(0, len(old)-(keep-1))] {
		err = errors.Join(err, os.Remove(filepath.Join(folder, name)))
	}
	return err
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
