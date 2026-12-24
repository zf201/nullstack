package db

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// IsDuplicate reports whether err says that a row breaks the unique constraint or
// unique index of this name.
func IsDuplicate(err error, constraint string) bool {
	const uniqueViolation = "23505"
	e, ok := errors.AsType[*pgconn.PgError](err)
	return ok && e.Code == uniqueViolation && e.ConstraintName == constraint
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// EscapeLike makes LIKE and ILIKE take every character of s literally.
func EscapeLike(s string) string { return likeEscaper.Replace(s) }

// Cursor is a position in a list that is sorted by time and then by ID: that of
// the last row of a page, after which the next page starts.
type Cursor struct {
	Time time.Time
	ID   uuid.UUID
}

// String returns the cursor for an address. Callers of the API must not rely on
// what is inside.
func (c Cursor) String() string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.Time.UTC().Format(time.RFC3339Nano) + " " + c.ID.String()))
}

// ParseCursor reads what String returned. It accepts only times that Postgres can
// hold: RFC 3339 ends with the year 9999.
func ParseCursor(s string) (c Cursor, err error) {
	decoded, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Cursor{}, err
	}
	first, second, _ := strings.Cut(string(decoded), " ")
	if c.Time, err = time.Parse(time.RFC3339Nano, first); err != nil {
		return Cursor{}, err
	}
	if c.ID, err = uuid.Parse(second); err != nil {
		return Cursor{}, err
	}
	return c, nil
}
