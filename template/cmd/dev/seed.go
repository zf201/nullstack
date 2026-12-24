package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/db"
)

// seedFile holds sample data, so that a new project has something to look at.
const seedFile = "db/seed.sql"

func dbSeed(ctx context.Context, t *tool, _ []string) error {
	cfg, _, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	if cfg.Env != "development" {
		return errors.New("null db seed works only with ENV=development")
	}
	return addSamples(ctx, t.out, cfg.DatabaseURL)
}

func addSamples(ctx context.Context, out io.Writer, url string) error {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	content, err := os.ReadFile(seedFile)
	if err != nil {
		return err
	}
	if err := runSeed(ctx, pool, string(content)); err != nil {
		return err
	}
	finding{mark: fine, what: "Sample data", text: "added from " + seedFile}.write(out)
	return noteSamples(ctx, url)
}

// runSeed adds everything or nothing.
func runSeed(ctx context.Context, pool *pgxpool.Pool, sql string) error {
	// Only the simple protocol takes several statements.
	_, err := pool.Exec(ctx, sql, pgx.QueryExecModeSimpleProtocol)
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok {
		line := ""
		if at := int(refused.Position); at > 0 {
			before := string([]rune(sql)[:at-1])
			line = fmt.Sprintf(":%d", strings.Count(before, "\n")+1)
		}
		hint := ""
		if refused.Code == "42P01" || refused.Code == "42703" { // no such table, or column
			hint = "; if a migration adds it, run null db migrate first"
		}
		return fmt.Errorf("%s%s: %s%s", seedFile, line, refused.Message, hint)
	}
	return err
}

// noteSamples remembers that this database had its samples, so that they do not
// come back after somebody deleted them.
func noteSamples(ctx context.Context, url string) error {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, devTable); err != nil {
		return err
	}
	_, err = pool.Exec(ctx, "INSERT INTO null_dev_migrations VALUES (0, $1, '') ON CONFLICT DO NOTHING", seedFile)
	return err
}

// addSamplesOnce is for null dev: only a database that never had them and holds
// nothing gets them. The app works without, so a failure is only a warning.
func addSamplesOnce(ctx context.Context, out io.Writer, url string) {
	fresh, err := isFresh(ctx, url)
	if err == nil && isFile(seedFile) {
		if fresh {
			err = addSamples(ctx, out, url)
		} else {
			err = noteSamples(ctx, url)
		}
	}
	if err != nil && ctx.Err() == nil {
		finding{warn, "Sample data", err.Error(), "correct " + seedFile + ", then run null db seed"}.write(out)
	}
}

func isFresh(ctx context.Context, url string) (bool, error) {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return false, err
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, devTable); err != nil {
		return false, err
	}
	var noted bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM null_dev_migrations WHERE version = 0)").Scan(&noted); err != nil || noted {
		return false, err
	}
	rows, _ := pool.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = current_schema()
		AND tablename !~ '^(goose_db_version|cache_entries|river_.*|null_dev_.*)$'`)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string]) // also returns the error of Query
	if err != nil {
		return false, err
	}
	for _, table := range tables {
		var used bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+pgx.Identifier{table}.Sanitize()+")").Scan(&used); err != nil || used {
			return false, err
		}
	}
	return true, nil
}
