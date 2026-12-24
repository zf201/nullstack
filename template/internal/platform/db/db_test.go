package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

func TestOpenUnreachable(t *testing.T) {
	start := time.Now()
	_, err := db.Open(context.Background(), "postgres://app:s3cret@127.0.0.1:1/app?sslmode=disable")
	if err == nil || !strings.Contains(err.Error(), "cannot reach the database") {
		t.Fatalf("error = %v, want it to say the database cannot be reached", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error shows the password: %v", err)
	}
	if took := time.Since(start); took > 11*time.Second {
		t.Errorf("Open took %v, want under 11 s", took)
	}
}

func TestOpenBadAddressHidesIt(t *testing.T) {
	_, err := db.Open(context.Background(), "postgres://app:s3cret@[bad")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v, want one without the password", err)
	}
}

func TestInTxCommitsOnlyWithoutError(t *testing.T) {
	ctx := context.Background()
	pool := testkit.Database(t)
	if _, err := pool.Exec(ctx, "CREATE TABLE notes (body text)"); err != nil {
		t.Fatal(err)
	}
	insert := func(body string, result error) error {
		return db.InTx(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO notes VALUES ($1)", body); err != nil {
				return err
			}
			return result
		})
	}

	failed := errors.New("no")
	if err := insert("kept", nil); err != nil {
		t.Fatal(err)
	}
	if err := insert("dropped", failed); !errors.Is(err, failed) {
		t.Errorf("InTx = %v, want the function's error", err)
	}

	var bodies string
	if err := pool.QueryRow(ctx, "SELECT string_agg(body, ',') FROM notes").Scan(&bodies); err != nil {
		t.Fatal(err)
	}
	if bodies != "kept" {
		t.Errorf("rows = %q, want only the committed one", bodies)
	}
}
