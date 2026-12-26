package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/settings"
)

// backupNow makes a backup by hand, and names it on stdout.
func backupNow(ctx context.Context, stdout io.Writer) error {
	cfg, err := backupConfig()
	if err != nil {
		return err
	}
	maker := backup.New(*cfg.Backup, cfg.DatabaseURL, version)
	b, err := maker.Make(ctx, backup.Other)
	if err != nil {
		return withoutSettings(err)
	}
	fmt.Fprintf(stdout, "made %s, %d bytes\n", b.Name, b.Size)
	return nil
}

// backupStatus names the last good backup. That it is missing or too old is an error.
func backupStatus(ctx context.Context, stdout io.Writer) error {
	cfg, err := backupConfig()
	if err != nil {
		return err
	}
	maker := backup.New(*cfg.Backup, cfg.DatabaseURL, version)
	b, problem, err := maker.Check(ctx)
	if err != nil {
		return err
	}
	if b.Name != "" {
		fmt.Fprintf(stdout, "last good backup: %s, %s old, %d bytes\n", b.Name, backup.Age(time.Since(b.Made)), b.Size)
	}
	return problem
}

// backupTestAlarm sends a mail to whoever hears of failures. Whether it arrives only a
// person can see.
func backupTestAlarm(ctx context.Context, stdout io.Writer) error {
	cfg, err := backupConfig()
	if err != nil {
		return err
	}
	sender, err := newSender(cfg, stdout)
	if err != nil {
		return err
	}
	if err := backup.TestAlarm(ctx, *cfg.Backup, sender); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "sent a test to AlertEmail of internal/settings/settings.go; look whether it has arrived")
	return nil
}

// backupConfig returns the settings of an app that makes backups.
func backupConfig() (config.Config, error) {
	cfg, err := loadConfig()
	if err == nil && cfg.Backup == nil {
		err = errors.New("backups are off: .env.example says which settings they need")
		if !settings.UsesBackups {
			err = errors.New("backups are off: UsesBackups in internal/settings/settings.go is false")
		}
	}
	return cfg, err
}

// warnBackup reports at the start what would make each backup fail. The app starts all
// the same: people can work without backups for a day, but not without the app.
func warnBackup(ctx context.Context, cfg config.Config, l *slog.Logger) {
	if cfg.Backup == nil {
		if cfg.Env == "production" {
			l.Warn("backups are off")
		}
		return
	}
	server, err := db.ServerVersion(ctx, cfg.DatabaseURL)
	if err == nil {
		_, _, err = backup.FindPGDump(ctx, cfg.Backup.PGDump, server)
	}
	if err != nil && ctx.Err() == nil {
		l.Error("backups will fail", "error", withoutSettings(err))
	}
}
