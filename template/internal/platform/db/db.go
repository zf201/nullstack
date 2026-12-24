// Package db opens the Postgres database and migrates it.
package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxConns       = 5 // shared hosting allows few connections
	connectTimeout = 10 * time.Second
)

// Open returns a pool for the database at url, after checking that it answers.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The parser's own error can quote the address, password included.
		return nil, errors.New("the database address is not a valid Postgres URL")
	}
	config.MaxConns = maxConns
	config.ConnConfig.ConnectTimeout = connectTimeout

	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err == nil {
		if err = pool.Ping(ctx); err != nil {
			pool.Close()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("cannot reach the database: %w", err)
	}
	return pool, nil
}

// InTx runs fn in one transaction, committed only when fn returns nil.
func InTx(ctx context.Context, p *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, p, fn)
}
