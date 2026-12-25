package config

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
)

var publicKey = func() string {
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		panic(err)
	}
	return key.Recipient().String()
}()

// withBackup returns valid settings with backups, and with what is to be changed.
func withBackup(overrides map[string]string) func(string) string {
	env := map[string]string{
		"ENV": "production", "BASE_URL": "https://app.example.com", "BACKUP": "", "BACKUP_ENDPOINT": "https://s3.example.com",
		"BACKUP_REGION": "eu-1", "BACKUP_BUCKET": "shop-backups", "BACKUP_ACCESS_KEY": "access", "BACKUP_SECRET_KEY": "s3cret",
		"BACKUP_PUBLIC_KEY": publicKey, "ALERT_EMAIL": "Ana <ana@example.com>",
	}
	maps.Copy(env, overrides)
	return valid(env)
}

func TestLoadBackup(t *testing.T) {
	c, err := Load(withBackup(map[string]string{"BACKUP_PG_DUMP": "/usr/bin/pg_dump"}))
	if err != nil {
		t.Fatal(err)
	}
	b := c.Backup
	if b == nil || b.Storage.Endpoint != "https://s3.example.com" || b.Storage.Region != "eu-1" || b.Storage.Bucket != "shop-backups" ||
		b.Storage.AccessKey != "access" || b.Storage.SecretKey != "s3cret" || b.PublicKey != publicKey ||
		b.Host != "app.example.com" || b.PGDump != "/usr/bin/pg_dump" || b.AlertEmail != "Ana <ana@example.com>" {
		t.Errorf("Backup = %+v", b)
	}
}

func TestHostOf(t *testing.T) {
	for address, want := range map[string]string{
		"https://App.example.com:8443/x": "app.example.com", "http://[::1]:8080": "_1", "https://trgovina-š.example": "trgovina-_.example", "": "unknown",
	} {
		if got := hostOf(address); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", address, got, want)
		}
	}
}

func none(env string) map[string]string {
	settings := map[string]string{"ENV": env, "BASE_URL": "https://app.example.com", "BACKUP": ""}
	if env != "production" {
		settings["BASE_URL"] = "http://127.0.0.1:8080"
	}
	return settings
}

func TestOnlyProductionNeedsBackups(t *testing.T) {
	for _, env := range []string{"development", "test"} {
		if c, err := Load(valid(none(env))); err != nil || c.Backup != nil {
			t.Errorf("%s: %+v, %v; want no backups and no error", env, c.Backup, err)
		}
	}
	_, err := Load(valid(none("production")))
	wantError(t, err, "production needs backups")
	wantError(t, err, "BACKUP=off")

	if c, err := Load(withBackup(map[string]string{"BACKUP": "off", "BACKUP_BUCKET": ""})); err != nil || c.Backup != nil {
		t.Errorf("switched off: %+v, %v; want no backups and no error", c.Backup, err)
	}
	_, err = Load(withBackup(map[string]string{"BACKUP": "no"}))
	wantError(t, err, "BACKUP must be off, or empty")
}

// Half of the settings is a mistake everywhere.
func TestLoadChecksEachBackupSetting(t *testing.T) {
	for _, name := range append(slices.Clone(backupSettings), "ALERT_EMAIL") {
		for _, env := range []map[string]string{{"ENV": "production"}, {"ENV": "test", "BASE_URL": "http://127.0.0.1:8080"}} {
			env[name] = ""
			_, err := Load(withBackup(env))
			wantError(t, err, name+" is required for backups")
			if got := InvalidSettings(err); !slices.Equal(got, []string{name}) {
				t.Errorf("InvalidSettings = %q, want %q", got, name)
			}
		}
	}
	for name, wrong := range map[string][2]string{
		"BACKUP_ENDPOINT":   {"http://wr0ng.example.com", "BACKUP_ENDPOINT must start with https://"},
		"BACKUP_BUCKET":     {"Wr0ng/wr0ng", "BACKUP_BUCKET must be the name of a bucket"},
		"BACKUP_PUBLIC_KEY": {"age1wr0ng", "BACKUP_PUBLIC_KEY must be the public key"},
		"ALERT_EMAIL":       {"wr0ng", "ALERT_EMAIL must be an email address"},
	} {
		_, err := Load(withBackup(map[string]string{name: wrong[0], "PORT": "x"}))
		wantError(t, err, wrong[1])
		wantError(t, err, "PORT") // listed with the others
		if err != nil && strings.Contains(err.Error(), "wr0ng") {
			t.Errorf("error shows the value: %v", err)
		}
	}
}
