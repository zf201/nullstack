// Package backup saves the database, encrypted, in S3-compatible storage, and finds
// out whether that works.
//
// The app only has the public key, with which it can write a backup but not read one,
// and needs no right to delete: the rules of the bucket remove old backups.
package backup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"example.com/app/internal/platform/s3"
	"example.com/app/internal/settings"
)

// Config says where backups go, and who can read them.
type Config struct {
	Storage    s3.Config
	Host       string // of the app's address, for the names of its backups
	PublicKey  string // of age
	PGDump     string // empty: the pg_dump in PATH
	AlertEmail string // who hears of failures
}

// The folders of the bucket. The bucket keeps the files of each for another time.
const (
	Daily  = "daily"
	Weekly = "weekly"
	Other  = "other" // made by hand, or before migrations
)

// Backup is one in the storage.
type Backup struct {
	Name    string // with its folder
	Host    string // of the app that made it
	Made    time.Time
	Version string // of that app
	Size    int64
}

// Maker makes backups of one database.
type Maker struct {
	config      Config
	storage     *s3.Client
	databaseURL string
	version     string
	timeout     time.Duration
	now         func() time.Time // tests have another clock
}

// New returns a Maker for a config that was checked. The version is that of the app.
func New(c Config, databaseURL, version string) *Maker {
	return &Maker{config: c, storage: s3.New(c.Storage), databaseURL: databaseURL, version: version, timeout: settings.BackupTimeout, now: time.Now}
}

// CheckPublicKey says what is wrong with a public key, without showing it. The rest of
// the message follows the name of the setting.
func CheckPublicKey(key string) error {
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(key)), "AGE-SECRET-KEY-") {
		return errors.New("holds a private key, which must never be on the server or in the project: set the public one, which starts with age1pq1")
	}
	_, err := recipient(key)
	return err
}

func recipient(key string) (age.Recipient, error) {
	all, err := age.ParsePostQuantumRecipients(strings.NewReader(key))
	if err != nil || len(all) != 1 {
		return nil, errors.New("must be the public key that null backup keygen printed, which starts with age1pq1")
	}
	return all[0], nil
}

// Make saves the database into a folder of the storage: pg_dump writes, age encrypts
// and the upload sends at the same time, so nothing is on the disk, and little in
// memory. If anything fails, no backup appears.
func (m *Maker) Make(ctx context.Context, folder string) (Backup, error) {
	return m.save(ctx, folder, m.now(), m.dump)
}

// save uploads what dump writes, as a backup made at that time.
func (m *Maker) save(ctx context.Context, folder string, made time.Time, dump func(context.Context, io.Writer) error) (Backup, error) {
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	b := Backup{Host: m.config.Host, Made: made.UTC().Truncate(time.Second), Version: m.version}
	b.Name = folder + "/" + name(b.Host, b.Made, m.version)

	// Ends pg_dump too, if the upload fails while it says nothing.
	dumping, stop := context.WithCancel(ctx)
	defer stop()
	r, w := io.Pipe()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		w.CloseWithError(dump(dumping, w)) // nil is the end of the file, and any error fails the upload
	}()
	size, err := m.storage.Put(ctx, b.Name, r)
	stop()
	r.Close()
	<-ended

	if err == nil {
		b.Size, err = m.storage.Size(ctx, b.Name)
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Backup{}, fmt.Errorf("the backup took longer than %v: %w", m.timeout, ctx.Err())
	case ctx.Err() != nil: // River knows an interrupted job by this error
		return Backup{}, fmt.Errorf("the backup was interrupted: %w", ctx.Err())
	case err != nil:
		return Backup{}, err
	case b.Size != size:
		return Backup{}, fmt.Errorf("the storage has %d bytes of the backup %s, but %d were sent", b.Size, b.Name, size)
	}
	return b, nil
}

// Check returns the last good backup of any folder, and what is wrong if it is missing
// or too old. Those of the app at another address do not count: they may be of a test
// server, and say nothing about this one.
func (m *Maker) Check(ctx context.Context) (newest Backup, problem, err error) {
	all, err := List(ctx, m.storage)
	if err != nil {
		return Backup{}, nil, err
	}
	for _, b := range all {
		if b.Host == m.config.Host {
			return b, CheckAge(b, m.now()), nil
		}
	}
	if len(all) == 0 {
		return Backup{}, CheckAge(Backup{}, m.now()), nil
	}
	return Backup{}, fmt.Errorf("there is no backup of this app at %s yet. The newest one is of %s: %s. "+
		"If BASE_URL was changed, all is well after the next backup; app backup makes one now", m.config.Host, all[0].Host, all[0].Name), nil
}

// CheckAge says what is wrong if b, the newest backup, is missing or too old.
func CheckAge(b Backup, now time.Time) error {
	switch age := now.Sub(b.Made); {
	case b.Name == "":
		return errors.New("there is no backup of this app yet")
	case age > settings.BackupMaxAge:
		return fmt.Errorf("the last good backup is %s old: %s", Age(age), b.Name)
	case age < -time.Hour:
		return fmt.Errorf("the last backup is from the future, so a clock was or is wrong: %s", b.Name)
	}
	return nil
}

// Age prints how old a backup is.
func Age(d time.Duration) string {
	switch hours := int(d.Hours()); {
	case hours >= 48:
		return fmt.Sprintf("%d days", hours/24)
	case hours >= 1:
		return fmt.Sprintf("%d h", hours)
	}
	return fmt.Sprintf("%d min", int(d.Minutes()))
}

// List returns the backups of this app in the storage, of all its addresses, the newest
// first. It leaves out files that are none, and empty ones.
func List(ctx context.Context, storage *s3.Client) (all []Backup, err error) {
	for _, folder := range []string{Daily, Weekly, Other} {
		files, err := storage.List(ctx, folder+"/")
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if b, ok := parse(f); ok && f.Size > 0 {
				all = append(all, b)
			}
		}
	}
	slices.SortFunc(all, func(a, b Backup) int {
		return cmp.Or(b.Made.Compare(a.Made), strings.Compare(b.Name, a.Name))
	})
	return all, nil
}

const nameTime = "20060102T150405Z"

var (
	backupName = regexp.MustCompile(`^[a-z]+/` + regexp.QuoteMeta(settings.BackupName) + `-([A-Za-z0-9._-]+)-([0-9]{8}T[0-9]{6}Z)-([A-Za-z0-9._-]+)\.dump\.age$`)
	notInName  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// name is such as shop-app.example.com-20270131T030000Z-v1.4.0.dump.age.
func name(host string, made time.Time, version string) string {
	return settings.BackupName + "-" + host + "-" + made.UTC().Format(nameTime) + "-" + notInName.ReplaceAllString(version, "_") + ".dump.age"
}

func parse(f s3.Object) (Backup, bool) {
	parts := backupName.FindStringSubmatch(f.Key)
	if parts == nil {
		return Backup{}, false
	}
	made, err := time.Parse(nameTime, parts[2])
	return Backup{Name: f.Key, Host: parts[1], Made: made, Version: parts[3], Size: f.Size}, err == nil
}
