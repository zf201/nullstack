package config

import (
	"errors"
	"net/mail"
	"net/url"
	"regexp"
	"strings"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/s3"
)

// backupSettings are those that a backup needs, besides BACKUP_PG_DUMP.
var backupSettings = []string{
	"BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY", "BACKUP_PUBLIC_KEY",
}

// loadBackup returns nil if there are to be no backups: with BACKUP=off, or if no
// setting is there, which production does not allow.
func loadBackup(getenv func(string) string, baseURL string, production bool, problem func(setting, msg string)) *backup.Config {
	switch strings.TrimSpace(getenv("BACKUP")) {
	case "off":
		return nil
	case "":
	default:
		problem("BACKUP", "BACKUP must be off, or empty")
		return nil
	}
	var missing []string
	for _, name := range backupSettings {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	switch {
	case len(missing) == len(backupSettings) && !production:
		return nil
	case len(missing) == len(backupSettings):
		problem("BACKUP", "production needs backups: set "+strings.Join(backupSettings, ", ")+" and ALERT_EMAIL, or switch them off with BACKUP=off")
		return nil
	}

	c := &backup.Config{
		Storage: loadStorage(getenv, problem), Host: hostOf(baseURL), PublicKey: getenv("BACKUP_PUBLIC_KEY"),
		PGDump: getenv("BACKUP_PG_DUMP"), AlertEmail: getenv("ALERT_EMAIL"),
	}
	if c.PublicKey == "" {
		problem("BACKUP_PUBLIC_KEY", "BACKUP_PUBLIC_KEY is required for backups")
	} else if err := backup.CheckPublicKey(c.PublicKey); err != nil {
		problem("BACKUP_PUBLIC_KEY", "BACKUP_PUBLIC_KEY "+err.Error())
	}
	if c.AlertEmail == "" {
		problem("ALERT_EMAIL", "ALERT_EMAIL is required for backups: who hears when one fails")
	} else if _, err := mail.ParseAddress(c.AlertEmail); err != nil {
		problem("ALERT_EMAIL", "ALERT_EMAIL must be an email address, alone or as Name <address>")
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

func loadStorage(getenv func(string) string, problem func(setting, msg string)) s3.Config {
	c := s3.Config{
		Endpoint: getenv("BACKUP_ENDPOINT"), Region: getenv("BACKUP_REGION"), Bucket: getenv("BACKUP_BUCKET"),
		AccessKey: getenv("BACKUP_ACCESS_KEY"), SecretKey: getenv("BACKUP_SECRET_KEY"),
	}
	for _, name := range backupSettings[:5] {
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

// LoadStorage reads and checks only the settings of the storage, which the commands on
// a person's computer keep apart from the app's.
func LoadStorage(getenv func(string) string) (s3.Config, error) {
	var problems []error
	c := loadStorage(getenv, func(setting, msg string) { problems = append(problems, invalid{setting, msg}) })
	return c, errors.Join(problems...)
}
