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
)

// backupNow makes a backup by hand, and names it on stdout.
func backupNow(ctx context.Context, stdout io.Writer) error {
	maker, err := backupMaker()
	if err != nil {
		return err
	}
	b, err := maker.Make(ctx, backup.Other)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "made %s, %d bytes\n", b.Name, b.Size)
	return nil
}

// backupStatus names the last good backup. That it is missing or too old is an error.
func backupStatus(ctx context.Context, stdout io.Writer) error {
	maker, err := backupMaker()
	if err != nil {
		return err
	}
	b, err := maker.Newest(ctx)
	if err != nil {
		return err
	}
	if b.Name != "" {
		fmt.Fprintf(stdout, "last good backup: %s, %s old, %d bytes\n", b.Name, backup.Age(time.Since(b.Made)), b.Size)
	}
	return backup.CheckAge(b, time.Now())
}

func backupMaker() (*backup.Maker, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	if cfg.Backup == nil {
		return nil, errors.New("backups are off: .env.example says which settings they need")
	}
	return backup.New(*cfg.Backup, cfg.DatabaseURL, version), nil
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
		l.Error("backups will fail", "error", err)
	}
}
