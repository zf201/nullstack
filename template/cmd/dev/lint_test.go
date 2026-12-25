package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// lintSamples is a small project with the layout of this one. The real linters
// check it with the real .golangci.yml. A line that has to be reported ends in
// "// want <linter> <part of the message>"; no other line may be. The module
// names are made up, so that a new module needs no change of the configuration.
var lintSamples = map[string]string{
	// What is allowed.
	"internal/settings/settings.go": `package settings

import "time"

const Timeout = time.Second
`,
	"internal/platform/httpx/httpx.go": `package httpx

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

func Handle(http.ResponseWriter, huma.API) {}
`,
	"internal/platform/s3/s3.go": `package s3

import "net/http"

var Client = http.DefaultClient
`,
	"internal/platform/testkit/testkit.go": `package testkit

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
)

func Clear(ctx context.Context, conn *pgx.Conn, _ *http.Client) error {
	_, err := conn.Exec(ctx, "DELETE FROM orders")
	return err
}
`,
	"internal/modules/billing/billing.go": `package billing

const Currency = "EUR"
`,
	"internal/modules/orders/internal/db/db.go": `package db

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DBTX is what sqlc writes: a pool or a transaction.
type DBTX interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func Count(ctx context.Context, tx pgx.Tx) (n int, err error) {
	err = tx.QueryRow(ctx, "SELECT count(*) FROM orders").Scan(&n)
	return n, err
}
`,
	"internal/modules/orders/http.go": `package orders

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/modules/billing"
)

func Register(huma.API) (int, string) { return http.StatusOK, billing.Currency }
`,
	"internal/modules/orders/count.go": `package orders

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/orders/internal/db"
)

func Count(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	n, err := db.Count(ctx, tx)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit(ctx)
}
`,
	"internal/modules/orders/count_test.go": `package orders_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCount(t *testing.T) {
	var pool *pgxpool.Pool
	if _, err := pool.Exec(t.Context(), http.MethodGet); err != nil {
		t.Fatal(err)
	}
}
`,

	// Boundaries.
	"internal/platform/reach/reach.go": `package reach

import "example.com/app/internal/modules/billing" // want depguard give platform what it needs

const Currency = billing.Currency
`,
	"internal/settings/reach.go": `package settings

import "example.com/app/internal/platform/httpx" // want depguard settings holds only constants

var Handle = httpx.Handle
`,
	"internal/modules/orders/service.go": `package orders

import (
	"context"
	"net/http" // want depguard http.go

	"github.com/danielgtaylor/huma/v2" // want depguard http.go
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const Status = http.StatusOK

var _ huma.API

func Queries(ctx context.Context, pool *pgxpool.Pool, held *pgxpool.Conn, conn *pgx.Conn, tx pgx.Tx) error {
	var n int
	if err := pool.QueryRow(ctx, "SELECT 1").Scan(&n); err != nil { // want forbidigo queries.sql
		return err
	}
	if _, err := pool.Exec(ctx, "SELECT 1"); err != nil { // want forbidigo queries.sql
		return err
	}
	if err := pool.SendBatch(ctx, &pgx.Batch{}).Close(); err != nil { // want forbidigo queries.sql
		return err
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"orders"}, nil, nil); err != nil { // want forbidigo queries.sql
		return err
	}
	if _, err := held.Exec(ctx, "SELECT 1"); err != nil { // want forbidigo queries.sql
		return err
	}
	if _, err := conn.Exec(ctx, "SELECT 1"); err != nil { // want forbidigo queries.sql
		return err
	}
	rows, err := tx.Query(ctx, "SELECT 1") // want forbidigo queries.sql
	if err != nil {
		return err
	}
	defer rows.Close()
	return rows.Err()
}
`,
	"internal/modules/orders/dbtx.go": `package orders

import (
	"context"

	"example.com/app/internal/modules/orders/internal/db"
)

func Direct(ctx context.Context, d db.DBTX) error {
	var n int
	if err := d.QueryRow(ctx, "SELECT 1").Scan(&n); err != nil { // want forbidigo queries.sql
		return err
	}
	if _, err := d.Exec(ctx, "SELECT 1"); err != nil { // want forbidigo queries.sql
		return err
	}
	rows, err := d.Query(ctx, "SELECT 1") // want forbidigo queries.sql
	if err != nil {
		return err
	}
	defer rows.Close()
	return rows.Err()
}
`,
	"internal/modules/orders/sql.go": `package orders

import (
	"database/sql" // want depguard queries.sql
	"database/sql/driver"
)

var (
	_ *sql.DB
	_ driver.Valuer
)
`,
	"cmd/dev/process.go": `package main

import (
	"os"
	"os/exec"
)

func Run() error { return exec.Command(os.Args[1], os.Args[2:]...).Run() }
`,
	"cmd/dev/shell.go": `package main

import (
	"os"
	"os/exec"
)

func Shell() error { return exec.Command("sh", "-c", "ls "+os.Args[1]).Run() } // want gosec G702
`,
	"internal/platform/shell/shell.go": `package shell

import (
	"net/http" // want depguard http.go
	"os/exec"
)

func Handle(_ http.ResponseWriter, r *http.Request) {
	_ = exec.Command("sh", "-c", "ls "+r.FormValue("folder")).Run() // want gosec G702
}
`,
	"cmd/dev/migrations.go": `package main

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	var pool *pgxpool.Pool
	if _, err := pool.Exec(context.Background(), "SELECT 1"); err != nil {
		fmt.Println(err)
	}
}
`,
	"internal/platform/loud/loud.go": `package loud

import (
	"fmt"
	"os"
)

func Say() {
	fmt.Println("x")            // want forbidigo *slog.Logger
	fmt.Print("x")              // want forbidigo *slog.Logger
	println("x")                // want forbidigo *slog.Logger
	fmt.Fprintln(os.Stdout, "") // want forbidigo *slog.Logger
	fmt.Fprintln(os.Stderr, "")
}
`,
	"internal/modules/orders/loud.go": `package orders

import "fmt"

func Say() string {
	fmt.Printf("%d", 1) // want forbidigo *slog.Logger
	return fmt.Sprint(1)
}
`,
	"cmd/app/main.go": `package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	var pool *pgxpool.Pool
	if _, err := pool.Exec(context.Background(), "SELECT 1"); err != nil { // want forbidigo queries.sql
		panic(err)
	}
}
`,

	// The other linters, which find bugs.
	"cmd/bugs/main.go": `package main

import (
	"context"
	"crypto/md5" // want gosec G501
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
)

func main() {
	os.Mkdir("a", 0o700)       // want errcheck Error return value
	var mu sync.Mutex
	copied := mu               // want govet copylocks
	copied.Lock()
	fmt.Println(md5.New())     // want gosec G401
	fmt.Println(1 == 1)        // want staticcheck SA4000
	n := 1                     // want ineffassign ineffectual assignment
	n = 2
	fmt.Println(n)
}

func unusedHere() {} // want unused unusedHere

var errEnd = errors.New("end")

func Ended(err error) bool {
	return err == errEnd // want errorlint errors.Is
}

func Fetch(r *http.Request) error {
	res, err := http.DefaultClient.Do(r) // want bodyclose response body must be closed
	if err != nil {
		return err
	}
	fmt.Println(res.Status)
	return nil
}

func List(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT 1") // want sqlclosecheck was not closed
	if err != nil {
		return err
	}
	return rows.Err()
}

func Unexplained() {
	os.Mkdir("a", 0o700) //nolint // want nolintlint should mention specific linter
}
`,
	"internal/platform/bugs/bugs.go": `package bugs

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func List(ctx context.Context, conn *pgx.Conn) error {
	rows, err := conn.Query(ctx, "SELECT 1") // want rowserrcheck rows.Err
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
	}
	return nil
}
`,
}

// The linters that have to report on the samples: every one that is switched on.
var lintersOn = []string{
	"bodyclose", "depguard", "errcheck", "errorlint", "forbidigo", "gosec", "govet", "ineffassign",
	"nolintlint", "rowserrcheck", "sqlclosecheck", "staticcheck", "unused",
}

func TestLintersReportWhatTheyShould(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	// Go keeps the result until a file that this test opened changes. These two
	// say which version of the linter runs, so that an upgrade runs it again.
	for _, name := range []string{"tools/go.mod", "tools/go.sum"} {
		if _, err := os.ReadFile(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	binary, err := output(t.Context(), root, "go", "tool", "-modfile=tools/go.mod", "-n", "golangci-lint")
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	for _, name := range []string{"go.mod", "go.sum", ".golangci.yml"} {
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		write(t, project, name, string(content))
	}
	for name, content := range lintSamples {
		write(t, project, name, content)
	}

	cmd := newCommand(t.Context(), project, strings.TrimSpace(string(binary)), "run",
		"--output.json.path=stdout", "--show-stats=false", "--issues-exit-code=0")
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := runCommand(cmd); err != nil {
		t.Fatalf("golangci-lint: %v\n%s%s", err, stdout.String(), stderr.String())
	}
	var report struct {
		Issues []struct {
			FromLinter, Text string
			Pos              struct {
				Filename string
				Line     int
			}
		}
	}
	if err := json.NewDecoder(strings.NewReader(stdout.String())).Decode(&report); err != nil {
		t.Fatalf("golangci-lint: %v\n%s%s", err, stdout.String(), stderr.String())
	}

	type want struct{ place, linter, message string }
	var wants []want
	for name, content := range lintSamples {
		for i, line := range strings.Split(content, "\n") {
			if _, expected, ok := strings.Cut(line, "// want "); ok {
				linter, message, _ := strings.Cut(expected, " ")
				wants = append(wants, want{fmt.Sprintf("%s:%d", name, i+1), linter, message})
			}
		}
	}
	for _, linter := range lintersOn {
		if !slices.ContainsFunc(wants, func(w want) bool { return w.linter == linter }) {
			t.Errorf("no sample for %s", linter)
		}
	}

	seen := make([]bool, len(report.Issues))
	for _, w := range wants {
		found := false
		for i, issue := range report.Issues {
			place := fmt.Sprintf("%s:%d", filepath.ToSlash(issue.Pos.Filename), issue.Pos.Line)
			if place == w.place && issue.FromLinter == w.linter && strings.Contains(issue.Text, w.message) {
				seen[i], found = true, true
			}
		}
		if !found {
			t.Errorf("%s: %s does not report %q", w.place, w.linter, w.message)
		}
	}
	for i, issue := range report.Issues {
		if !seen[i] {
			t.Errorf("%s:%d: unexpected from %s: %s", issue.Pos.Filename, issue.Pos.Line, issue.FromLinter, issue.Text)
		}
	}
}
