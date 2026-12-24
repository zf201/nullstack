package db_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

func TestIsDuplicate(t *testing.T) {
	pool := testkit.Database(t)
	testkit.Exec(t, pool, "CREATE TABLE notes (title text CONSTRAINT one_title UNIQUE, body text NOT NULL CONSTRAINT one_body UNIQUE)")
	insert := func(title, body any) error {
		_, err := pool.Exec(t.Context(), "INSERT INTO notes VALUES ($1, $2)", title, body)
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

func TestCursor(t *testing.T) {
	want := db.Cursor{Time: time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC), ID: uuid.New()}
	got, err := db.ParseCursor(want.String())
	if err != nil || !got.Time.Equal(want.Time) || got.ID != want.ID {
		t.Errorf("ParseCursor = %+v, %v; want %+v", got, err, want)
	}
	if s := want.String(); url.QueryEscape(s) != s {
		t.Errorf("String = %q, want one that needs no escaping in an address", s)
	}
	local := db.Cursor{Time: want.Time.In(time.FixedZone("", 3600)), ID: want.ID}
	if local.String() != want.String() {
		t.Error("the same moment in another time zone gives another cursor")
	}
}

func TestParseCursorRefuses(t *testing.T) {
	id := uuid.NewString()
	encode := base64.RawURLEncoding.EncodeToString
	for _, s := range []string{
		"", "nope", "%%%", " ",
		encode([]byte("2026-01-02T03:04:05Z")),
		encode([]byte("yesterday " + id)),
		encode([]byte("2026-01-02T03:04:05Z not-a-uuid")),
		encode([]byte("294277-01-01T00:00:00Z " + id)), // later than Postgres can hold
		encode([]byte("2026-01-02T03:04:05Z " + id + "\x00")),
	} {
		if got, err := db.ParseCursor(s); err == nil {
			t.Errorf("ParseCursor(%q) = %+v, want an error", s, got)
		}
	}
}
