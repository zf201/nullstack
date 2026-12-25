package users

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"example.com/app/internal/modules/users/internal/db"
	"example.com/app/internal/settings"
)

// SessionUser returns who is signed in with the token of a session, without the time
// when the account was made. For a session that has ended it returns nil.
func (s *Service) SessionUser(ctx context.Context, token string) (*User, error) {
	q, hash := db.New(s.pool), hashToken(token)
	row, err := q.GetSessionUser(ctx, db.GetSessionUserParams{
		TokenHash: hash, Idle: settings.SessionIdle, Longest: settings.SessionLongest, TouchAfter: settings.SessionTouch,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err == nil && row.IsStale {
		err = q.TouchSession(ctx, hash)
	}
	return &User{ID: row.ID, Name: row.Name, Email: row.Email}, err
}

// SignOut ends one session.
func (s *Service) SignOut(ctx context.Context, token string) error {
	return db.New(s.pool).DeleteSession(ctx, hashToken(token))
}

// SignOutEverywhere ends all sessions of a user, in every browser.
func (s *Service) SignOutEverywhere(ctx context.Context, id uuid.UUID) error {
	return db.New(s.pool).DeleteSessionsOf(ctx, id)
}

// removeExpired removes what nobody can use any more.
func (s *Service) removeExpired(ctx context.Context) error {
	q := db.New(s.pool)
	return errors.Join(
		q.DeleteExpiredSessions(ctx, db.DeleteExpiredSessionsParams{Idle: settings.SessionIdle, Longest: settings.SessionLongest}),
		q.DeleteExpiredRequests(ctx),
		q.DeleteExpiredLimits(ctx),
	)
}
