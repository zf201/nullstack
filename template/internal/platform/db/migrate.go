package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"path"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	appdb "example.com/app/db"
	"example.com/app/internal/settings"
)

// migrationLock is the advisory lock that lets one process migrate at a time.
const migrationLock int64 = 0x6d696772617465 // "migrate"

// Migrate applies the app's migrations and then River's, and returns the names of
// those it applied, also when a later one fails.
func Migrate(ctx context.Context, url string, l *slog.Logger) (applied []string, err error) {
	applied, err = migrate(ctx, url, appdb.Migrations, l)
	return applied, connectionBroke(err)
}

func migrate(ctx context.Context, url string, fsys fs.FS, l *slog.Logger) ([]string, error) {
	if err := refuseNoTransaction(fsys); err != nil {
		return nil, err
	}
	pool, err := open(ctx, url, "lock_timeout", settings.DatabaseLockTimeout)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	unlock, err := lock(ctx, pool)
	if err != nil {
		return nil, fmt.Errorf("waiting for another migration: %w", err)
	}
	defer unlock()

	applied, err := migrateApp(ctx, pool, fsys, l)
	if err != nil {
		return applied, explainLock(err)
	}
	// River commits each version alone and reports nothing when a later one
	// fails, so it is asked for one at a time.
	for {
		river, err := migrateRiver(ctx, pool, l, &rivermigrate.MigrateOpts{MaxSteps: 1})
		if err != nil || len(river) == 0 {
			return applied, explainLock(err)
		}
		applied = append(applied, river...)
	}
}

func explainLock(err error) error {
	const lockNotAvailable = "55P03"
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == lockNotAvailable {
		return fmt.Errorf("%w; the table is in use, so run migrate again, best when there is little traffic", err)
	}
	return err
}

// Pending returns the names of the migrations that Migrate would apply. It changes
// nothing.
func Pending(ctx context.Context, url string) ([]string, error) {
	names, err := pending(ctx, url)
	return names, connectionBroke(err)
}

// connectionBroke marks an error of the network as Unreachable too: it names the address of
// the database, which the commands do not say.
func connectionBroke(err error) error {
	if _, ok := errors.AsType[*net.OpError](err); ok && !Unreachable(err) {
		return fmt.Errorf("%w: %w", errUnreachable, err)
	}
	return err
}

func pending(ctx context.Context, url string) ([]string, error) {
	pool, err := Open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer pool.Close()

	pending, err := PendingApp(ctx, pool)
	if err != nil {
		return nil, err
	}
	river, err := migrateRiver(ctx, pool, slog.New(slog.DiscardHandler), &rivermigrate.MigrateOpts{DryRun: true})
	return append(pending, river...), err
}

// PendingApp is Pending without River's migrations, for a pool that is open.
func PendingApp(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	provider, err := newProvider(sqlDB, appdb.Migrations, slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, err
	}
	// Status would create goose's table in a database that has none.
	var migrated bool
	const exists = "SELECT EXISTS (SELECT FROM pg_tables WHERE schemaname = current_schema() AND tablename = 'goose_db_version')"
	if err := pool.QueryRow(ctx, exists).Scan(&migrated); err != nil {
		return nil, err
	}
	var pending []string
	if !migrated {
		for _, s := range provider.ListSources() {
			pending = append(pending, path.Base(s.Path))
		}
		return pending, nil
	}
	statuses, err := provider.Status(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range statuses {
		if s.State == goose.StatePending {
			pending = append(pending, path.Base(s.Source.Path))
		}
	}
	return pending, nil
}

// refuseNoTransaction keeps every migration all-or-nothing: goose runs a file
// outside a transaction when it carries this annotation.
func refuseNoTransaction(fsys fs.FS) error {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return err
	}
	for _, name := range names {
		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(content)) {
			// Read the annotation the way goose does, in any letter case.
			comment, found := strings.CutPrefix(strings.TrimSpace(line), "--")
			annotation := strings.TrimSpace(strings.Replace(strings.ReplaceAll(comment, "--", ""), "+goose", "", 1))
			if found && strings.Contains(comment, "+goose") && strings.EqualFold(annotation, "NO TRANSACTION") {
				return fmt.Errorf("migration %s: NO TRANSACTION is not allowed, a failed migration must leave nothing behind", name)
			}
		}
	}
	return nil
}

// lock takes a session lock on a connection of its own. Closing that connection
// is what releases the lock, so it cannot go back to the pool.
func lock(ctx context.Context, pool *pgxpool.Pool) (unlock func(), err error) {
	pooled, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	conn := pooled.Hijack()
	unlock = func() { _ = conn.Close(context.WithoutCancel(ctx)) }
	// The limit is for tables. Another migration may rightly take longer.
	_, err = conn.Exec(ctx, "SET lock_timeout = 0")
	if err == nil {
		_, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLock)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func newProvider(sqlDB *sql.DB, fsys fs.FS, l *slog.Logger) (*goose.Provider, error) {
	return goose.NewProvider(goose.DialectPostgres, sqlDB, fsys,
		goose.WithSlog(l), goose.WithDisableGlobalRegistry(true))
}

func migrateApp(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS, l *slog.Logger) ([]string, error) {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	provider, err := newProvider(sqlDB, fsys, l)
	if err != nil {
		return nil, err
	}
	results, err := provider.Up(ctx)
	var partial *goose.PartialError
	if errors.As(err, &partial) {
		results = partial.Applied
		err = fmt.Errorf("migration %s: %w", path.Base(partial.Failed.Source.Path), partial.Err)
	}
	var applied []string
	for _, r := range results {
		applied = append(applied, path.Base(r.Source.Path))
	}
	return applied, err
}

// migrateRiver creates the job queue's tables. With opts.DryRun it only reports.
func migrateRiver(ctx context.Context, pool *pgxpool.Pool, l *slog.Logger, opts *rivermigrate.MigrateOpts) ([]string, error) {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Logger: l})
	if err != nil {
		return nil, err
	}
	result, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, opts)
	if err != nil {
		return nil, fmt.Errorf("river migration: %w", err)
	}
	var names []string
	for _, v := range result.Versions {
		names = append(names, fmt.Sprintf("river %03d", v.Version))
	}
	return names, nil
}
