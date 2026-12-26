package config

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/s3"
)

// storageSettings are those of the bucket. BACKUP_PG_DUMP may be missing.
var storageSettings = []string{"BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY"}

// loadBackup returns nil if there is no bucket in the settings, which production does
// not allow. The constants are checked all the same: a mistake in them should show
// where it is made, and not only on the server.
func loadBackup(found *problems, getenv func(string) string, choice choices, baseURL string, production bool) *backup.Config {
	noBucket := !slices.ContainsFunc(storageSettings, func(name string) bool { return getenv(name) != "" })
	needed := production || !noBucket

	c := &backup.Config{Host: hostOf(baseURL), PublicKey: choice.backupPublicKey, PGDump: getenv("BACKUP_PG_DUMP"), AlertEmail: choice.alertEmail}
	if needed {
		if noBucket {
			found.all = append(found.all, errors.New("production needs backups: set what follows, or set UsesBackups in "+settingsFile+" to false"))
		}
		c.Storage = loadStorage(getenv, found.setting)
	}
	if c.PublicKey != "" {
		if err := backup.CheckPublicKey(c.PublicKey); err != nil {
			found.constant("BackupPublicKey", " "+err.Error())
		}
	} else if needed {
		found.constant("BackupPublicKey", " is empty: null backup keygen makes the key")
	}
	if c.AlertEmail != "" {
		checkAddress(found, "AlertEmail", c.AlertEmail, production)
	} else if needed {
		found.constant("AlertEmail", " is empty: it says who hears when a backup fails")
	}
	if !needed {
		return nil
	}
	return c
}

// hostOf returns the host of an address, in the letters that the name of a file may have.
func hostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return "unknown"
	}
	return notInHost.ReplaceAllString(strings.ToLower(u.Hostname()), "_")
}

var notInHost = regexp.MustCompile(`[^a-z0-9._-]+`)

// loadStorage reads the settings of the storage, and hands each problem to its caller. For
// the app they are part of all its settings, and Load lists every problem at once. The
// tools outside of the app have only these: they call LoadStorage.
func loadStorage(getenv func(string) string, problem func(name, msg string)) s3.Config {
	c := s3.Config{
		Endpoint: getenv("BACKUP_ENDPOINT"), Region: getenv("BACKUP_REGION"), Bucket: getenv("BACKUP_BUCKET"),
		AccessKey: getenv("BACKUP_ACCESS_KEY"), SecretKey: getenv("BACKUP_SECRET_KEY"),
	}
	for _, name := range storageSettings {
		if getenv(name) == "" {
			problem(name, name+" is required for backups")
		}
	}
	if err := s3.CheckEndpoint(c.Endpoint); err != nil && c.Endpoint != "" {
		problem("BACKUP_ENDPOINT", "BACKUP_ENDPOINT "+err.Error())
	}
	if err := s3.CheckBucket(c.Bucket); err != nil && c.Bucket != "" {
		problem("BACKUP_BUCKET", "BACKUP_BUCKET "+err.Error())
	}
	return c
}

// LoadStorage reads and checks only the settings of the storage, and returns the problems
// as an error. It is for the commands on a person's computer, such as null backup, which
// keep these settings apart from the app's and need no others.
func LoadStorage(getenv func(string) string) (s3.Config, error) {
	var found problems
	c := loadStorage(getenv, found.setting)
	return c, errors.Join(found.all...)
}
