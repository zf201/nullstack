package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/db"
)

// seedFile holds sample data, so that a new project has something to look at.
const seedFile = "db/seed.sql"

// dbSeed can run again and again, if each INSERT of the file has ON CONFLICT DO NOTHING.
func dbSeed(ctx context.Context, t *tool, _ []string) error {
	cfg, _, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	if cfg.Env != "development" {
		return errors.New("null db seed works only with ENV=development")
	}
	if !isFile(seedFile) {
		fmt.Fprintln(t.out, "there is no "+seedFile+", so there is nothing to add")
	}
	return addSamples(ctx, t.out, cfg.DatabaseURL)
}

// addSamples does nothing in a project that has none.
func addSamples(ctx context.Context, out io.Writer, url string) error {
	content, err := os.ReadFile(seedFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	local, err := db.ParseLocal(url)
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	rows, err := runSeed(ctx, pool, string(content))
	if err != nil {
		return err
	}
	finding{mark: fine, what: "Sample data", text: fmt.Sprintf("%s added to %s on %s:%s", count(rows, "row"), local.Name, local.Host, local.Port)}.write(out)
	return nil
}

// runSeed adds everything or nothing, and returns the number of new rows.
func runSeed(ctx context.Context, pool *pgxpool.Pool, sql string) (rows int, err error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	results, err := conn.Conn().PgConn().Exec(ctx, sql).ReadAll() // takes several statements
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok {
		line, hint := "", ""
		if at := int(refused.Position); at > 0 {
			before := string([]rune(sql)[:at-1])
			line = fmt.Sprintf(":%d", strings.Count(before, "\n")+1)
		}
		if refused.Code == "42P01" || refused.Code == "42703" { // no such table, or column
			hint = "; if a migration adds it, run null db migrate first"
		}
		return 0, fmt.Errorf("%s%s: %s%s", seedFile, line, refused.Message, hint)
	}
	for _, result := range results {
		if result.CommandTag.Insert() {
			rows += int(result.CommandTag.RowsAffected())
		}
	}
	return rows, err
}

// isNew reports whether nothing was ever migrated, as goose notes it. Only then
// null dev adds the samples, so they do not come back after somebody deleted them.
func isNew(ctx context.Context, url string) (yes bool, err error) {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return false, err
	}
	defer pool.Close()
	return yes, pool.QueryRow(ctx, "SELECT to_regclass('goose_db_version') IS NULL").Scan(&yes)
}
