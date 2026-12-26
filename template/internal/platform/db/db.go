// Package db opens the Postgres database and migrates it.
package db

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/settings"
)

// errInvalidURL replaces the parser's own error, which can quote the address,
// password included.
var errInvalidURL = errors.New("the database address is not a valid postgres:// URL; special characters in it, " +
	"above all in the password, must be percent-encoded, such as / as %2F and @ as %40")

// CheckAddress refuses an address that pgx would take apart in the wrong place.
// Parts of the password would then pass for a host, a port, a database or a
// setting of the server, and errors name those. Call it before pgx gets an
// address.
//
// It only takes URLs, as the key=value form cannot be checked, and a raw "@" only
// once, after the user and the password: in a database name or a query it has to
// be written as %40 too.
func CheckAddress(address string) error {
	rest, found := strings.CutPrefix(address, "postgres://")
	if !found {
		rest, found = strings.CutPrefix(address, "postgresql://")
	}
	if !found {
		return errInvalidURL
	}
	// pgx ends the user and the password at the first "@", unless a "/" comes
	// first.
	if at := strings.IndexByte(rest, '@'); at >= 0 {
		if strings.Contains(rest[:at], "/") || strings.Contains(rest[at+1:], "@") {
			return errInvalidURL
		}
		rest = rest[at+1:]
	} else {
		// Without one, an encoded "@" in the database name is what is left when
		// the "@" before the host was encoded along with the password.
		_, name, _ := strings.Cut(rest, "/")
		name, _, _ = strings.Cut(name, "?")
		if strings.Contains(name, "%40") {
			return errInvalidURL
		}
	}
	// A "&" in a password in the query would start the next setting.
	_, query, _ := strings.Cut(rest, "?")
	for pair := range strings.SplitSeq(query, "&") {
		key, _, _ := strings.Cut(pair, "=")
		if key, err := url.QueryUnescape(key); err != nil || strings.Contains(key, "password") {
			return errInvalidURL
		}
	}
	return nil
}

// errUnreachable marks that Open could not connect.
var errUnreachable = errors.New("cannot reach the database")

// Unreachable reports whether the error says that a connection could not be made: by Open,
// or later by its pool.
func Unreachable(err error) bool {
	if _, ok := errors.AsType[*pgconn.ConnectError](err); ok {
		return true
	}
	return errors.Is(err, errUnreachable) || errors.Is(err, errInvalidURL)
}

// Open returns a pool for the database at url, after checking that it answers. No
// statement on it may take longer than DatabaseStatementTimeout.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return open(ctx, url, "statement_timeout", settings.DatabaseStatementTimeout)
}

// open gives every connection a time limit of the server. It does so with SET and
// not while connecting, because a connection pooler such as PgBouncer refuses
// parameters there that it does not know. The pooler has to keep one server
// connection for each of ours (session mode), which the jobs and the migrations
// need anyway: with others the limit would reach connections of other clients.
func open(ctx context.Context, url, setting string, limit time.Duration) (*pgxpool.Pool, error) {
	if err := CheckAddress(url); err != nil {
		return nil, err
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errInvalidURL
	}
	config.MaxConns = settings.DatabaseConns
	config.ConnConfig.ConnectTimeout = settings.DatabaseConnectTimeout
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, fmt.Sprintf("SET %s = %d", setting, limit.Milliseconds()))
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, settings.DatabaseConnectTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err == nil {
		if err = pool.Ping(ctx); err != nil {
			pool.Close()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnreachable, err)
	}
	return pool, nil
}

// ServerVersion returns the version of Postgres at url, such as 13.23.
func ServerVersion(ctx context.Context, url string) (string, error) {
	pool, err := Open(ctx, url)
	if err != nil {
		return "", err
	}
	defer pool.Close()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Release()
	// Some add their own to it: "13.23 (Debian 13.23-1.pgdg120+1)".
	version, _, _ := strings.Cut(conn.Conn().PgConn().ParameterStatus("server_version"), " ")
	return version, nil
}

// Tables returns the names of all tables, sorted, as SQL needs them: quoted if they have to be,
// and with their schema if it is not public.
func Tables(ctx context.Context, p *pgxpool.Pool) ([]string, error) {
	rows, _ := p.Query(ctx, `SELECT CASE schemaname WHEN 'public' THEN '' ELSE quote_ident(schemaname) || '.' END || quote_ident(tablename)
		FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema') ORDER BY 1`)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// InTx runs fn in one transaction, committed only when fn returns nil.
func InTx(ctx context.Context, p *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, p, fn)
}
