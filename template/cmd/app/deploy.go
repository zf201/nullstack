package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/s3"
)

// These commands are for the script that deploys the app and watches over it. Their output
// leaves the server, so it has no values of settings.

// checkApp finds what would keep "app serve" from starting, and changes nothing. A pending
// migration is no problem here: a deploy checks before it migrates.
func checkApp(ctx context.Context, stdout io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if cfg.LogFile != "" {
		if err := log.CheckFile(cfg.LogFile); err != nil {
			return logFileProblem(err)
		}
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return errors.New(db.Reason(err))
	}
	pool.Close()
	app, err := open(ctx, cfg, io.Discard, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	app.close()
	fmt.Fprintln(stdout, "the settings are valid, and the database answers")
	return nil
}

// status is what "app status --json" prints. The names are an agreement with the script on
// the server and with null.
type status struct {
	Version string `json:"version"`
	// Database is "ok", or why the next two are not known.
	Database          string   `json:"database"`
	PendingMigrations []string `json:"pendingMigrations"`
	// FailedJobs24h counts the jobs whose last attempt failed in the last 24 hours.
	FailedJobs24h int `json:"failedJobs24h"`
	// Tables are the names of those in the database, without their rows; null if it cannot be
	// asked. The server remembers them, and notices if some are gone.
	Tables []string `json:"tables"`
	// LastBackup is the time of the last good one in the storage. Both are empty if the
	// app makes no backups.
	LastBackup    *time.Time `json:"lastBackup"`
	BackupProblem string     `json:"backupProblem"`
}

// Somebody waits for the answer, so each part has to come within this time.
const statusWait = 15 * time.Second

// printStatus says how the app is. What is wrong is in the answer, and no error.
func printStatus(ctx context.Context, stdout io.Writer) error {
	s := status{Version: version, PendingMigrations: []string{}}
	if cfg, err := loadConfig(); err != nil {
		s.Database = "not asked, because the settings are wrong: app check says why"
		if names := append(config.InvalidSettings(err), config.InvalidConstants(err)...); len(names) > 0 {
			s.Database += " (" + strings.Join(names, ", ") + ")"
		}
	} else {
		s.askDatabase(ctx, cfg.DatabaseURL)
		if cfg.Backup != nil {
			s.askStorage(ctx, cfg)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return json.NewEncoder(stdout).Encode(s)
}

func (s *status) askDatabase(ctx context.Context, url string) {
	ctx, cancel := context.WithTimeout(ctx, statusWait)
	defer cancel()
	failed, pending, tables := 0, []string(nil), []string(nil)
	pool, err := db.Open(ctx, url)
	if err == nil {
		defer pool.Close()
		failed, err = jobs.Failed(ctx, pool, 24*time.Hour)
	}
	if err == nil {
		pending, err = db.Pending(ctx, url)
	}
	if err == nil {
		tables, err = db.Tables(ctx, pool)
	}
	if err != nil {
		s.Database = db.Reason(err)
		return
	}
	s.Database, s.FailedJobs24h = "ok", failed
	s.PendingMigrations = append(s.PendingMigrations, pending...)
	s.Tables = append([]string{}, tables...)
}

func (s *status) askStorage(ctx context.Context, cfg config.Config) {
	ctx, cancel := context.WithTimeout(ctx, statusWait)
	defer cancel()
	b, problem, err := backup.New(*cfg.Backup, cfg.DatabaseURL, version).Check(ctx)
	switch {
	case err != nil:
		s.BackupProblem = "the backups cannot be checked: " + storageReason(err)
		return
	case problem != nil:
		s.BackupProblem = problem.Error()
	}
	if b.Name != "" {
		s.LastBackup = &b.Made
	}
}

// storageReason is db.Reason for the storage: its errors can name the host, the bucket or
// the key.
func storageReason(err error) string {
	if e, ok := errors.AsType[*s3.Error](err); ok {
		return strings.TrimSpace("the storage answered " + strconv.Itoa(e.Status) + " " + http.StatusText(e.Status) + " " + e.Code)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "the storage does not answer in time"
	}
	return "the storage cannot be used, app backup --status on the server says why"
}

// keepBackup makes a backup for a person, or the one of a deploy before migrations: a file in
// the folder, which stays on the server, and with it one in the storage if the app makes
// backups. Only a deploy deletes old files, and only those of deploys.
func keepBackup(ctx context.Context, folder string, deploy bool, stdout, stderr io.Writer) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	keep := backup.Keep
	if deploy {
		keep = backup.KeepForDeploy
	}
	kept, err := keep(ctx, folder, cfg.DatabaseURL, cfg.PGDump, version)
	switch {
	case kept.Path == "":
		return withoutSettings(err)
	case err != nil:
		fmt.Fprintln(stderr, err) // the backup is good, so whoever waits for it can go on
	}
	fmt.Fprintf(stdout, "kept %s, %d bytes\n", kept.Path, kept.Size)
	for _, name := range kept.Deleted {
		fmt.Fprintf(stdout, "deleted %s, an old one of a deploy\n", filepath.Join(folder, name))
	}
	if cfg.Backup == nil {
		return nil
	}
	b, err := backup.New(*cfg.Backup, cfg.DatabaseURL, version).Upload(ctx, kept)
	if err != nil {
		return fmt.Errorf("the backup is in the folder, but its upload failed: %s", storageReason(err))
	}
	fmt.Fprintf(stdout, "made %s, %d bytes\n", b.Name, b.Size)
	return nil
}
