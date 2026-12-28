package users

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"example.com/app/internal/modules/users/internal/db"
	"example.com/app/internal/platform/apperr"
	platformdb "example.com/app/internal/platform/db"
	"example.com/app/internal/platform/text"
	"example.com/app/internal/settings"
)

// Signing in takes two steps: somebody asks for a code, which a job mails, and types
// it in the same browser.
//
// The first step does the same for every address, and never looks whether it has an
// account. So neither the answer nor the time it takes says so. Only the mail does,
// which goes to the owner of the address.

// SignUp asks for a code that makes an account. If the address has one, the code signs
// in to it, and the name is not used. The token is for the browser: the code works only
// together with it.
func (s *Service) SignUp(ctx context.Context, in NewUser, from Origin) (token string, err error) {
	name, nameErr := cleanName(in.Name)
	email, emailErr := text.Email("email", in.Email)
	if err := cmp.Or(nameErr, emailErr); err != nil {
		return "", err
	}
	if err := s.checkDomain(email); err != nil {
		return "", err
	}
	return s.askForCode(ctx, email, &name, from)
}

// checkDomain refuses an address outside of AllowedDomains. It looks only at the address,
// so the answer does not say who has an account.
func (s *Service) checkDomain(email string) error {
	_, domain, _ := strings.Cut(email, "@")
	if len(s.AllowedDomains) == 0 || slices.ContainsFunc(s.AllowedDomains, func(d string) bool { return strings.EqualFold(d, domain) }) {
		return nil
	}
	return apperr.Invalid("email", "must be an address at "+strings.Join(s.AllowedDomains, " or "))
}

// SignIn asks for a code that signs in. If the address has no account, the mail says
// that instead.
func (s *Service) SignIn(ctx context.Context, address string, from Origin) (token string, err error) {
	email, err := text.Email("email", address)
	if err := cmp.Or(err, s.checkDomain(email)); err != nil {
		return "", err
	}
	return s.askForCode(ctx, email, nil, from)
}

// askForCode saves the request, and a job that decides about its mail. The name is nil
// when somebody signs in, and has an account already.
func (s *Service) askForCode(ctx context.Context, email string, name *string, from Origin) (token string, err error) {
	if err := s.countMail(ctx, email, from); err != nil {
		return "", err
	}
	token, hash := newToken()
	err = platformdb.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		err := db.New(tx).CreateRequest(ctx, db.CreateRequestParams{TokenHash: hash, Email: email, Name: name, Ttl: settings.SignInCodeTTL})
		if err != nil {
			return err
		}
		return s.jobs.InsertTx(ctx, tx, planJob{})
	})
	return token, err
}

// letters is what a code is made of: 32 letters and digits, without those that look
// alike.
const letters = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

const codeLength = 8

// newCode picks each letter with the same chance, because 256 is a multiple of 32.
func newCode() string {
	code := make([]byte, codeLength)
	rand.Read(code) // never fails
	for i, random := range code {
		code[i] = letters[int(random)%len(letters)]
	}
	return string(code)
}

// planMails decides about the mails of the oldest requests, and saves a job for each.
// Mails to people with an account go first, and always. The others, to people who sign up
// or have mistyped, go only while the budget of the hour lasts: anybody can ask for any
// number of these, and the mail server would be busy with them, or refuse to take more.
// It returns whether the budget has just been used up.
//
// Every mail counts, or else what is left of the budget after a request would tell
// whether the address has an account.
//
// It takes many requests at once, or a flood of them would wait in line only to find out
// which are more important.
func (s *Service) planMails(ctx context.Context) (isUsedUp bool, err error) {
	err = platformdb.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		requests, err := q.PlanRequests(ctx, db.PlanRequestsParams{Ttl: settings.SignInCodeTTL, MaxRows: 100})
		if err != nil {
			return err
		}
		for _, request := range requests {
			used, err := q.CountUse(ctx, db.CountUseParams{Key: s.keyed("limit", "all"), Period: time.Hour})
			if err != nil {
				return err
			}
			isUsedUp = isUsedUp || used.Used == settings.SignInMailsPerHour+1
			if used.Used > settings.SignInMailsPerHour && !request.HasAccount {
				continue
			}
			if err := s.jobs.InsertTx(ctx, tx, codeJob{RequestID: request.ID, IsStranger: !request.HasAccount}); err != nil {
				return err
			}
		}
		return nil
	})
	return isUsedUp, err
}

// waitingMail is what codeWorker needs to write a mail.
type waitingMail struct {
	email string
	code  string        // empty if the address has no account to sign in to
	left  time.Duration // until the request ends
}

// makeCode makes the code of a request when its mail is about to be sent. It replaces
// an earlier one, whose mail may have failed. ok is false if nobody waits for a mail
// any more.
func (s *Service) makeCode(ctx context.Context, requestID uuid.UUID) (m waitingMail, ok bool, err error) {
	q := db.New(s.pool)
	request, err := q.GetRequest(ctx, requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, false, nil
	}
	if err != nil {
		return m, false, err
	}
	code := newCode()
	hash := s.hashCode(requestID, code)
	if request.Name == nil {
		_, err := q.GetUserByEmail(ctx, request.Email)
		if errors.Is(err, pgx.ErrNoRows) {
			code, hash = "", nil
		} else if err != nil {
			return m, false, err
		}
	}
	saved, err := q.SetCode(ctx, db.SetCodeParams{ID: requestID, CodeHash: hash})
	return waitingMail{request.Email, code, time.Until(request.ExpiresAt)}, saved == 1, err
}

// hashCode needs the key: without it, whoever reads the database could try all codes.
func (s *Service) hashCode(requestID uuid.UUID, code string) []byte {
	return s.keyed("code", requestID.String()+code)
}

// errCodeOver is for a code that was used, is too old, was tried too often or never
// existed. The caller does not learn which. The web app knows it by its code.
var errCodeOver = apperr.Conflict("code_expired", "this code no longer works; ask for a new one")

// EnterCode signs in whoever has the code of the request to which the token belongs. It
// makes the account of somebody who signs up. A code works once.
func (s *Service) EnterCode(ctx context.Context, token, typed string) (SignedIn, error) {
	code, err := cleanCode(typed)
	if err != nil {
		return SignedIn{}, err // which does not count as an attempt
	}
	var in SignedIn
	refused := errCodeOver
	err = platformdb.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		request, err := q.CountAttempt(ctx, db.CountAttemptParams{TokenHash: hashToken(token), MaxAttempts: settings.SignInCodeAttempts})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !hmac.Equal(request.CodeHash, s.hashCode(request.ID, code)) {
			if left := settings.SignInCodeAttempts - request.Attempts; left > 0 {
				refused = wrongCode(left)
			}
			return nil // an error would undo the count
		}
		user, err := account(ctx, q, request)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // deleted since the mail was sent
		}
		if err != nil {
			return err
		}
		session, hash := newToken()
		if err := errors.Join(q.DeleteRequest(ctx, request.ID), q.CreateSession(ctx, db.CreateSessionParams{TokenHash: hash, UserID: user.ID})); err != nil {
			return err
		}
		in, refused = SignedIn{User: fromRow(user), Session: session, Known: s.newKnown(user.Email)}, nil
		return nil
	})
	if err := cmp.Or(err, refused); err != nil {
		return SignedIn{}, err
	}
	return in, nil
}

// account returns the user who asked, and makes the account of a new one. Two who sign
// up with one address at once get the same account.
func account(ctx context.Context, q *db.Queries, request db.SignInRequest) (db.User, error) {
	if request.Name != nil {
		user, err := q.CreateUser(ctx, db.CreateUserParams{Name: *request.Name, Email: request.Email})
		if !errors.Is(err, pgx.ErrNoRows) {
			return user, err
		}
	}
	return q.GetUserByEmail(ctx, request.Email)
}

// wrongCode is an error of the field, and says how many tries are left.
func wrongCode(left int32) error {
	tries := "tries"
	if left == 1 {
		tries = "try"
	}
	return apperr.Invalid("code", fmt.Sprintf("is not the one from the newest mail; you have %d more %s", left, tries))
}

// cleanCode takes a code in any letter case, with spaces and any kind of dash.
func cleanCode(typed string) (string, error) {
	code := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Pd, r) {
			return -1
		}
		return unicode.ToUpper(r)
	}, typed)
	if len(code) != codeLength || strings.Trim(code, letters) != "" {
		return "", apperr.Invalid("code", "must have 8 letters and digits, and never has 0, O, 1 or I")
	}
	return code, nil
}
