package users_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

// The recipe "Records that belong to a user" of AGENTS.md, in SQL. A module has the
// table in a migration, the queries in queries.sql, and passes them the ID of
// httpx.CurrentUser.
const (
	notesTable = `
		CREATE TABLE test_notes (
		    id      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
		    text    text NOT NULL
		);
		CREATE INDEX test_notes_user ON test_notes (user_id);`
	createNote = `INSERT INTO test_notes (user_id, text) VALUES (@user_id, 'x') RETURNING id`
	getNote    = `SELECT id FROM test_notes WHERE id = @id AND user_id = @user_id`
	deleteNote = `DELETE FROM test_notes WHERE id = @id AND user_id = @user_id RETURNING id`
)

func TestRecordsThatBelongToAUser(t *testing.T) {
	r := newRig(t)
	testkit.Exec(t, r.pool, notesTable)
	ana := r.signUp(t, "ana") // whose account is deleted below
	var owner uuid.UUID
	if err := r.pool.QueryRow(t.Context(), "SELECT id FROM users").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	bor := testkit.User(t, r.pool, "Bor").ID

	one := func(sql string, id, user uuid.UUID) (found uuid.UUID, err error) {
		err = r.pool.QueryRow(t.Context(), sql, pgx.NamedArgs{"id": id, "user_id": user}).Scan(&found)
		return found, db.OrNotFound(err, "note")
	}
	note, err := one(createNote, uuid.Nil, owner)
	if err != nil {
		t.Fatal(err)
	}
	// Somebody else gets the answer for a record that does not exist.
	for _, sql := range []string{getNote, deleteNote} {
		_, theirs := one(sql, note, bor)
		_, missing := one(sql, uuid.New(), bor)
		if theirs == nil || missing == nil || theirs.Error() != missing.Error() {
			t.Errorf("another user's note: %v, one that does not exist: %v; want the same", theirs, missing)
		}
	}
	if _, err := one(getNote, note, owner); err != nil {
		t.Errorf("own note: %v", err)
	}
	ana.Delete("/api/profile").Want(http.StatusNoContent)
	if n := r.count(t, "SELECT count(*) FROM test_notes"); n != 0 {
		t.Errorf("%d notes are left without their user", n)
	}
}
