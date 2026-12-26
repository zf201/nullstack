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

const production = "production"

// backupEnv returns valid settings with backups, and with what is to be changed.
func backupEnv(overrides map[string]string) func(string) string {
	env := map[string]string{
		"ENV": production, "BASE_URL": "https://app.example.com", "BACKUP_ENDPOINT": "https://s3.example.com",
		"BACKUP_REGION": "eu-1", "BACKUP_BUCKET": "shop-backups", "BACKUP_ACCESS_KEY": "access", "BACKUP_SECRET_KEY": "s3cret",
	}
	maps.Copy(env, overrides)
	return valid(env)
}

func withBackup(alertEmail, publicKey string) choices {
	return chosen(func(c *choices) { c.usesBackups, c.alertEmail, c.backupPublicKey = true, alertEmail, publicKey })
}

const ana = "Ana <ana@shop.test>"

func TestLoadBackup(t *testing.T) {
	c, err := load(backupEnv(map[string]string{"BACKUP_PG_DUMP": "/usr/bin/pg_dump"}), withBackup(ana, publicKey))
	if err != nil {
		t.Fatal(err)
	}
	b := c.Backup
	if b == nil || b.Storage.Endpoint != "https://s3.example.com" || b.Storage.Region != "eu-1" || b.Storage.Bucket != "shop-backups" ||
		b.Storage.AccessKey != "access" || b.Storage.SecretKey != "s3cret" || b.PublicKey != publicKey ||
		b.Host != "app.example.com" || b.PGDump != "/usr/bin/pg_dump" || b.AlertEmail != ana {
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

// noStorage are settings without those of backups.
func noStorage(env string) func(string) string {
	address := "http://127.0.0.1:8080"
	if env == production {
		address = "https://app.example.com"
	}
	return valid(map[string]string{"ENV": env, "BASE_URL": address})
}

func TestOnlyProductionNeedsBackups(t *testing.T) {
	for _, env := range []string{"development", "test"} {
		// As settings.go comes, and as a project leaves it.
		for _, choice := range []choices{withBackup("", ""), withBackup(ana, publicKey)} {
			if c, err := load(noStorage(env), choice); err != nil || c.Backup != nil {
				t.Errorf("%s: %+v, %v; want no backups and no error", env, c.Backup, err)
			}
		}
	}
	_, err := load(noStorage(production), withBackup("", ""))
	wantError(t, err, "production needs backups")
	wantError(t, err, "UsesBackups in internal/settings/settings.go to false")
	if got := InvalidSettings(err); !slices.Equal(got, storageSettings) {
		t.Errorf("InvalidSettings = %q, want %q", got, storageSettings)
	}
	if got, want := InvalidConstants(err), []string{"BackupPublicKey", "AlertEmail"}; !slices.Equal(got, want) {
		t.Errorf("InvalidConstants = %q, want %q", got, want)
	}
}

func TestBackupsThatAreOffNeedNothing(t *testing.T) {
	off := chosen(func(c *choices) { c.usesBackups = false })
	for _, env := range []func(string) string{noStorage(production), noStorage("test"), backupEnv(nil), backupEnv(map[string]string{"BACKUP_BUCKET": ""})} {
		if c, err := load(env, off); err != nil || c.Backup != nil {
			t.Errorf("switched off: %+v, %v; want no backups and no error", c.Backup, err)
		}
	}
}

// Half of the settings is a mistake everywhere.
func TestLoadChecksEachBackupSetting(t *testing.T) {
	for _, env := range []map[string]string{{"ENV": production}, {"ENV": "test", "BASE_URL": "http://127.0.0.1:8080"}} {
		for _, name := range storageSettings {
			env := maps.Clone(env)
			env[name] = ""
			_, err := load(backupEnv(env), withBackup(ana, publicKey))
			wantError(t, err, name+" is required for backups")
			if got := InvalidSettings(err); !slices.Equal(got, []string{name}) {
				t.Errorf("InvalidSettings = %q, want %q", got, name)
			}
		}
		_, err := load(backupEnv(env), withBackup("", publicKey))
		wantError(t, err, "AlertEmail in internal/settings/settings.go is empty")
		_, err = load(backupEnv(env), withBackup(ana, ""))
		wantError(t, err, "BackupPublicKey in internal/settings/settings.go is empty")
		wantError(t, err, "null backup keygen")
	}
	for name, wrong := range map[string][2]string{
		"BACKUP_ENDPOINT": {"http://wr0ng.example.com", "BACKUP_ENDPOINT must start with https://"},
		"BACKUP_BUCKET":   {"Wr0ng/wr0ng", "BACKUP_BUCKET must be the name of a bucket"},
	} {
		_, err := load(backupEnv(map[string]string{name: wrong[0], "PORT": "x"}), withBackup(ana, publicKey))
		wantError(t, err, wrong[1])
		wantError(t, err, "PORT") // listed with the others
		if err != nil && strings.Contains(err.Error(), "wr0ng") {
			t.Errorf("error shows the value: %v", err)
		}
	}
}

// A mistake shows where it is made, not only on the server.
func TestLoadChecksTheConstantsOfBackupsEverywhere(t *testing.T) {
	for _, env := range []string{"development", "test", production} {
		_, err := load(noStorage(env), withBackup("wr0ng", "age1wr0ng"))
		wantError(t, err, "AlertEmail in internal/settings/settings.go must be an email address")
		wantError(t, err, "BackupPublicKey in internal/settings/settings.go must be the public key")
		if err != nil && strings.Contains(err.Error(), "wr0ng") {
			t.Errorf("error shows the value: %v", err)
		}
	}
}

func TestAlertEmailIsNoExampleInProduction(t *testing.T) {
	const example = "Ana <ana@example.com>"
	_, err := load(backupEnv(nil), withBackup(example, publicKey))
	wantError(t, err, "AlertEmail in internal/settings/settings.go is still an example")
	test := backupEnv(map[string]string{"ENV": "test", "BASE_URL": "http://127.0.0.1:8080"})
	if c, err := load(test, withBackup(example, publicKey)); err != nil || c.Backup == nil {
		t.Errorf("in a test: %+v, %v; want backups", c.Backup, err)
	}
}
