package db

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/settings"
)

// OrNotFound returns the error of a query for one row. If there was no such row,
// it is an apperr.NotFound for what, such as "customer".
func OrNotFound(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound(what)
	}
	return err
}

// The codes of Postgres for a broken constraint.
const (
	restrictViolation   = "23001"
	foreignKeyViolation = "23503"
	uniqueViolation     = "23505"
)

// IsDuplicate reports whether err says that a row breaks the unique constraint or
// unique index of this name.
func IsDuplicate(err error, constraint string) bool {
	e, ok := errors.AsType[*pgconn.PgError](err)
	return ok && e.Code == uniqueViolation && e.ConstraintName == constraint
}

// IsMissing reports whether err says that a new or changed row refers to one that
// does not exist, through the foreign key of this name.
func IsMissing(err error, constraint string) bool {
	e, ok := errors.AsType[*pgconn.PgError](err)
	return ok && e.Code == foreignKeyViolation && e.ConstraintName == constraint
}

// UsedBy returns what still refers to a row, if err says that this is why it cannot be
// deleted, and otherwise "". It is the name of the table, in words: order lines.
func UsedBy(err error) string {
	e, ok := errors.AsType[*pgconn.PgError](err)
	// Newer versions of Postgres have a code of its own for ON DELETE RESTRICT.
	if !ok || !slices.Contains([]string{foreignKeyViolation, restrictViolation}, e.Code) {
		return ""
	}
	return strings.ReplaceAll(e.TableName, "_", " ")
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// EscapeLike makes LIKE and ILIKE take every character of s literally.
func EscapeLike(s string) string { return likeEscaper.Replace(s) }

// Page cuts rows to one page. They come from a query that asked for one more than
// PageSize, which shows that another page follows. Its start is next, made of the
// time and the ID by which the list is sorted; on the last page next is empty.
func Page[R any](rows []R, position func(R) (time.Time, uuid.UUID)) (page []R, next string) {
	if len(rows) <= settings.PageSize {
		return rows, ""
	}
	rows = rows[:settings.PageSize]
	at, id := position(rows[len(rows)-1])
	return rows, cursor{at, id}.String()
}

// After reads the next of the page before, as the query takes it. For the first
// page it is empty, and so are the results.
func After(next string) (*time.Time, *uuid.UUID, error) {
	if next == "" {
		return nil, nil, nil
	}
	c, err := parseCursor(next)
	if err != nil {
		return nil, nil, apperr.Invalid("after", "is not a position from an earlier page")
	}
	return &c.Time, &c.ID, nil
}

// cursor is a position in a list that is sorted by time and then by ID.
type cursor struct {
	Time time.Time
	ID   uuid.UUID
}

// String returns the cursor for an address. Callers of the API must not rely on
// what is inside.
func (c cursor) String() string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.Time.UTC().Format(time.RFC3339Nano) + " " + c.ID.String()))
}

// parseCursor reads what String returned. It accepts only times that Postgres can
// hold: RFC 3339 ends with the year 9999.
func parseCursor(s string) (c cursor, err error) {
	decoded, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, err
	}
	first, second, _ := strings.Cut(string(decoded), " ")
	if c.Time, err = time.Parse(time.RFC3339Nano, first); err != nil {
		return cursor{}, err
	}
	if c.ID, err = uuid.Parse(second); err != nil {
		return cursor{}, err
	}
	return c, nil
}
