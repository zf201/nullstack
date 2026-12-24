package users

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"fmt"
	"time"

	"example.com/app/internal/modules/users/internal/db"
	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/settings"
)

// countMail counts a mail that somebody asks for, or refuses it. The limits keep the
// app from filling the mailbox of a stranger. The settings say what each is for.
//
// A limit for an address could keep its owner out while somebody else uses it up. So a
// browser in which the owner has signed in before has a limit of its own.
func (s *Service) countMail(ctx context.Context, email string, from Origin) error {
	if hmac.Equal([]byte(from.Known), []byte(s.known(email))) {
		return s.count(ctx, "browser "+email, settings.SignInMailsPerPerson)
	}
	// In this order, because what one limit refuses does not count for the next: a
	// single network cannot use up the limit of an address.
	for _, limit := range []struct {
		key  string
		most int32
	}{
		{"network " + from.Network, settings.SignInMailsPerNetwork},
		{"network " + from.Network + " address " + email, settings.SignInMailsPerPerson},
		{"address " + email, settings.SignInMailsPerAddress},
	} {
		if err := s.count(ctx, limit.key, limit.most); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) count(ctx context.Context, key string, most int32) error {
	limit, err := db.New(s.pool).CountUse(ctx, db.CountUseParams{Key: s.keyed("limit", key), Period: settings.SignInMailPeriod})
	if err != nil || limit.Used <= most {
		return err
	}
	minutes, unit := int(limit.Wait/time.Minute)+1, "minutes"
	if minutes == 1 {
		unit = "minute"
	}
	return apperr.TooMany(fmt.Sprintf("You asked for too many codes. Try again in %d %s.", minutes, unit), limit.Wait)
}

// known is what a browser keeps to show that this address has signed in there.
func (s *Service) known(email string) string {
	return base64.RawURLEncoding.EncodeToString(s.keyed("browser", email))
}
