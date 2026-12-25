package db_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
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
	if _, err := pool.Exec(ctx, "CREATE TABLE test_notes (body text)"); err != nil {
		t.Fatal(err)
	}
	insert := func(body string, result error) error {
		return db.InTx(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO test_notes VALUES ($1)", body); err != nil {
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
	if err := pool.QueryRow(ctx, "SELECT string_agg(body, ',') FROM test_notes").Scan(&bodies); err != nil {
		t.Fatal(err)
	}
	if bodies != "kept" {
		t.Errorf("rows = %q, want only the committed one", bodies)
	}
}

// Errors of Open end up on standard error and in the log file. An address with a
// special character that is not percent-encoded is split in the wrong place, and
// what is left of the password then looks like a host, a port or a database.
func TestOpenNeverShowsThePassword(t *testing.T) {
	server, err := url.Parse(testkit.ServerURL())
	if err != nil {
		t.Fatal("TEST_DATABASE_URL is not a valid URL")
	}
	// The real server, so that what it says about an address is tested too.
	at := server.Host
	host, port, err := net.SplitHostPort(at)
	if err != nil {
		t.Fatal(err)
	}
	specials := []string{"/", "?", "#", ":", "@", "%", "%zz", "%41", "&", "=", " ", ",", "[", "]", "@/", "/@", "?x=", "#@", "&Wvut="}
	var passwords []string
	for _, c := range specials {
		for _, lead := range []string{"48151", "Hbnm"} {
			passwords = append(passwords, lead+c+"Zqxw", lead+c+"Zqxw"+c+"Jvkp", c+lead, lead+c)
		}
	}
	// What the server is sent only after it let the client in: a password that is
	// cut right after the server's own.
	real, _ := server.User.Password()
	passwords = append(passwords, real+"&Zqxw=1", real+" Zqxw=1")
	forms := map[string]func(password string) string{
		"before the @": func(p string) string { return "postgres://app:" + p + "@" + at + "/app?sslmode=disable" },
		"without a user": func(p string) string {
			return "postgresql://:" + p + "@" + at + "/app?sslmode=disable"
		},
		"in the query": func(p string) string {
			return "postgres://" + at + "/app?sslmode=disable&user=" + server.User.Username() + "&password=" + p
		},
		"key=value": func(p string) string {
			return "host=" + host + " port=" + port + " sslmode=disable dbname=app user=" + server.User.Username() + " password=" + p
		},
	}
	// Neither leading digits, which can pass for a port, nor the rest.
	parts := []string{"48151", "hbnm", "zqxw", "jvkp", "wvut"}
	for form, address := range forms {
		t.Run(form, func(t *testing.T) {
			t.Parallel()
			for _, password := range passwords {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				pool, err := db.Open(ctx, address(password))
				cancel()
				if err == nil {
					pool.Close()
					continue
				}
				for _, part := range parts {
					if strings.Contains(strings.ToLower(err.Error()), part) {
						t.Errorf("password %q: the error shows a part of it: %v", password, err)
						break
					}
				}
			}
		})
	}
}

func TestOpenSaysHowToWriteTheAddress(t *testing.T) {
	for _, address := range []string{
		"postgres://app:12/s3cret@127.0.0.1:1/app",
		"postgres://app:12/s3cret%40127.0.0.1:1/app", // the "@" after it encoded too
		"postgres://app:s3@cret@127.0.0.1:1/app",
		"postgres://127.0.0.1:1/app?user=app&password=s3cret",
		"host=127.0.0.1 port=1 password=s3cret",
	} {
		_, err := db.Open(context.Background(), address)
		if err == nil || !strings.Contains(err.Error(), "percent-encoded") || strings.Contains(err.Error(), "s3") {
			t.Errorf("Open(%s) = %v, want how to write it", address, err)
		}
	}
}

// Encoded, every character works: the address is taken apart where it should be.
func TestOpenTakesAnEncodedPassword(t *testing.T) {
	_, err := db.Open(context.Background(), "postgres://app:12%2Fs3%40cret%3F%23@127.0.0.1:1/my%40db?sslmode=disable")
	if err == nil || !strings.Contains(err.Error(), "cannot reach the database") || !strings.Contains(err.Error(), "database=my@db") {
		t.Errorf("error = %v, want an attempt to reach the database", err)
	}
}

func setting(t *testing.T, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, name string) string {
	t.Helper()
	var value string
	if err := q.QueryRow(t.Context(), "SELECT current_setting($1)", name).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestStatementsHaveATimeLimit(t *testing.T) {
	pool := open(t, testkit.EmptyDatabase(t))
	if got := setting(t, pool, "statement_timeout"); got != "30s" {
		t.Errorf("statement_timeout = %s, want 30s", got)
	}
	// Work that takes longer can ask for more, for its own transaction.
	err := db.InTx(t.Context(), pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "SET LOCAL statement_timeout = '5min'"); err != nil {
			return err
		}
		if got := setting(t, tx, "statement_timeout"); got != "5min" {
			t.Errorf("statement_timeout in the transaction = %s, want 5min", got)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	if got := setting(t, pool, "statement_timeout"); got != "30s" {
		t.Errorf("statement_timeout after the transaction = %s, want 30s", got)
	}
}

func TestServerVersion(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	var number int // such as 130023
	if err := open(t, url).QueryRow(t.Context(), "SELECT current_setting('server_version_num')::int").Scan(&number); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%d.%d", number/10000, number%10000)
	if got, err := db.ServerVersion(t.Context(), url); err != nil || got != want {
		t.Errorf("ServerVersion = %q, %v; want %q", got, err, want)
	}
}
