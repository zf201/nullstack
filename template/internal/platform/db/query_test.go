package db_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

func TestIsDuplicate(t *testing.T) {
	pool := testkit.Database(t)
	testkit.Exec(t, pool, "CREATE TABLE test_notes (title text CONSTRAINT one_title UNIQUE, body text NOT NULL CONSTRAINT one_body UNIQUE)")
	insert := func(title, body any) error {
		_, err := pool.Exec(t.Context(), "INSERT INTO test_notes VALUES ($1, $2)", title, body)
		return err
	}
	if err := insert("a", "a"); err != nil || db.IsDuplicate(err, "one_title") {
		t.Fatalf("first insert = %v, want no error and no duplicate", err)
	}
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"same title":  {insert("a", "b"), true},
		"wrapped":     {fmt.Errorf("save: %w", insert("a", "b")), true},
		"same body":   {insert("b", "a"), false},
		"no body":     {insert("b", nil), false},
		"other error": {errors.New("one_title"), false},
	} {
		if got := db.IsDuplicate(c.err, "one_title"); c.err == nil || got != c.want {
			t.Errorf("%s: IsDuplicate(%v) = %t, want %t", name, c.err, got, c.want)
		}
	}
}

func TestEscapeLike(t *testing.T) {
	pool := testkit.Database(t)
	for _, c := range []struct {
		text, search string
		want         bool
	}{
		{"100% cotton", "%", true}, {"cotton", "%", false},
		{"snake_case", "_", true}, {"snake", "_", false},
		{`back\slash`, `\`, true}, {"back", `\`, false},
		{`a\%b`, `\%`, true}, {"a%b", `\%`, false},
		{"Ana Novak", "a n", true}, {"Ana Novak", "ana%ovak", false},
	} {
		var got bool
		err := pool.QueryRow(t.Context(), "SELECT $1::text ILIKE $2", c.text, "%"+db.EscapeLike(c.search)+"%").Scan(&got)
		if err != nil || got != c.want {
			t.Errorf("%q contains %q = %t, %v; want %t", c.text, c.search, got, err, c.want)
		}
	}
}

type row struct {
	at time.Time
	id uuid.UUID
}

func (r row) position() (time.Time, uuid.UUID) { return r.at, r.id }

func TestPage(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.FixedZone("", 3600))
	rows := make([]row, settings.PageSize+1)
	for i := range rows {
		rows[i] = row{at, uuid.New()}
	}
	for _, n := range []int{0, settings.PageSize} {
		if page, next := db.Page(rows[:n], row.position); len(page) != n || next != "" {
			t.Errorf("%d rows give a page of %d and next %q, want all and none", n, len(page), next)
		}
	}

	page, next := db.Page(rows, row.position)
	if len(page) != settings.PageSize || url.QueryEscape(next) != next {
		t.Fatalf("page of %d with next %q, want a full one, and a next that needs no escaping in an address", len(page), next)
	}
	last := page[len(page)-1]
	if after, id, err := db.After(next); err != nil || !after.Equal(last.at) || *id != last.id {
		t.Errorf("After = %v, %v, %v; want the last row of the page, %+v", after, id, err, last)
	}
	if after, id, err := db.After(""); after != nil || id != nil || err != nil {
		t.Errorf("After of nothing = %v, %v, %v; want nothing", after, id, err)
	}
}

func TestAfterRefuses(t *testing.T) {
	id := uuid.NewString()
	encode := base64.RawURLEncoding.EncodeToString
	for _, s := range []string{
		"nope", "%%%", " ",
		encode([]byte("2026-01-02T03:04:05Z")),
		encode([]byte("yesterday " + id)),
		encode([]byte("2026-01-02T03:04:05Z not-a-uuid")),
		encode([]byte("294277-01-01T00:00:00Z " + id)), // later than Postgres can hold
		encode([]byte("2026-01-02T03:04:05Z " + id + "\x00")),
	} {
		_, _, err := db.After(s)
		testkit.WantError(t, err, apperr.KindInvalid, "invalid", "after")
	}
}

func TestForeignKeys(t *testing.T) {
	pool := testkit.Database(t)
	testkit.Exec(t, pool, `CREATE TABLE test_parents (id int PRIMARY KEY);
		CREATE TABLE test_children (parent int CONSTRAINT child_parent REFERENCES test_parents);
		CREATE TABLE test_strict_children (parent int REFERENCES test_parents ON DELETE RESTRICT);
		INSERT INTO test_parents VALUES (1), (2), (3);
		INSERT INTO test_children VALUES (1);
		INSERT INTO test_strict_children VALUES (2)`)
	run := func(sql string) error {
		_, err := pool.Exec(t.Context(), sql)
		return err
	}
	if err := run("INSERT INTO test_children VALUES (4)"); !db.IsMissing(err, "child_parent") || db.IsMissing(err, "other") {
		t.Errorf("a child without its parent: %v, want it missing through child_parent only", err)
	}
	for sql, want := range map[string]string{
		"DELETE FROM test_parents WHERE id = 1":  "test children",
		"DELETE FROM test_parents WHERE id = 2":  "test strict children",
		"DELETE FROM test_parents WHERE id = 3":  "",
		"INSERT INTO test_parents VALUES (NULL)": "",
	} {
		if err := run(sql); db.UsedBy(err) != want {
			t.Errorf("%s: %v, used by %q, want %q", sql, err, db.UsedBy(err), want)
		}
	}
}

func TestOrNotFound(t *testing.T) {
	testkit.WantError(t, db.OrNotFound(fmt.Errorf("get: %w", pgx.ErrNoRows), "note"), apperr.KindNotFound, "not_found", "")
	other := errors.New("other")
	if db.OrNotFound(nil, "note") != nil || !errors.Is(db.OrNotFound(other, "note"), other) {
		t.Error("OrNotFound changes what is no missing row")
	}
}
