package users

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/users/internal/db"
	"example.com/app/internal/platform/apperr"
	platformdb "example.com/app/internal/platform/db"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/text"
)

// Service holds the use cases of users. Signing in is in signin.go, and what comes
// after it in sessions.go.
type Service struct {
	pool *pgxpool.Pool
	jobs *jobs.Client
	key  []byte // see keyed

	// AllowedDomains are the domains whose addresses can sign up and sign in; none means all.
	AllowedDomains []string
}

// NewService returns a service that stores users in pool, and saves its jobs with j.
// The key is APP_KEY.
func NewService(pool *pgxpool.Pool, j *jobs.Client, key []byte) *Service {
	return &Service{pool: pool, jobs: j, key: key}
}

// Get returns one user.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (User, error) {
	row, err := db.New(s.pool).GetUser(ctx, id)
	return fromRow(row), platformdb.OrNotFound(err, "user")
}

// Update saves what somebody has changed in their own account.
func (s *Service) Update(ctx context.Context, id uuid.UUID, edit ProfileEdit) (User, error) {
	name, err := cleanName(edit.Name)
	if err != nil {
		return User{}, err
	}
	row, err := db.New(s.pool).RenameUser(ctx, db.RenameUserParams{ID: id, Name: name})
	return fromRow(row), platformdb.OrNotFound(err, "user")
}

// Delete removes an account for good, and with it its sessions. What other modules
// keep of the user goes too, or stops this: their foreign key decides.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := db.New(s.pool).DeleteUser(ctx, id)
	if others := platformdb.UsedBy(err); others != "" {
		return apperr.Conflict("account_in_use", others+" still belong to this account")
	}
	return platformdb.OrNotFound(err, "user")
}

// cleanName has the lengths of NewUser, ProfileEdit and the table.
func cleanName(name string) (string, error) {
	name, err := text.Line("name", name, 1, 100)
	// These would turn around the text after the name, wherever it is shown. The
	// marks and joiners that names in some scripts need are others.
	if err == nil && strings.ContainsFunc(name, func(r rune) bool { return r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069' }) {
		err = apperr.Invalid("name", "must not contain characters that change the direction of the text")
	}
	return name, err
}

func fromRow(row db.User) User {
	return User{ID: row.ID, Name: row.Name, Email: row.Email, CreatedAt: row.CreatedAt.UTC()}
}

// newToken returns a secret for a cookie. The database only gets its hash, so nobody
// who reads the database can sign in with what is there.
func newToken() (token string, hash []byte) {
	random := make([]byte, 32)
	rand.Read(random) // never fails
	token = base64.RawURLEncoding.EncodeToString(random)
	return token, hashToken(token)
}

// hashToken needs no key: nobody can try all tokens, unlike all codes.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// keyed returns a hash that only the app can make. The purpose keeps one that was made
// for something from being used for something else.
func (s *Service) keyed(purpose, value string) []byte {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte(purpose + "\x00" + value))
	return h.Sum(nil)
}
