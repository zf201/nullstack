package customers

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers/internal/db"
	"example.com/app/internal/platform/apperr"
	platformdb "example.com/app/internal/platform/db"
	"example.com/app/internal/settings"
)

// Service holds the use cases of customers.
type Service struct {
	pool     *pgxpool.Pool
	notifier Notifier
}

// NewService returns a service that stores customers in pool and tells n about
// new ones.
func NewService(pool *pgxpool.Pool, n Notifier) *Service {
	return &Service{pool: pool, notifier: n}
}

// Create saves a new customer. No two customers have the same email address, in
// any letter case.
func (s *Service) Create(ctx context.Context, in NewCustomer) (Customer, error) {
	in, err := clean(in)
	if err != nil {
		return Customer{}, err
	}
	var row db.Customer
	err = platformdb.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		row, err = db.New(tx).CreateCustomer(ctx, db.CreateCustomerParams{Name: in.Name, Email: in.Email})
		if isEmailTaken(err) {
			return apperr.Conflict("email_taken", "a customer with this email already exists")
		}
		if err != nil {
			return err
		}
		return s.notifier.CustomerCreated(ctx, tx, row.ID)
	})
	if err != nil {
		return Customer{}, err
	}
	return fromRow(row), nil
}

// Get returns one customer.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Customer, error) {
	row, err := db.New(s.pool).GetCustomer(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Customer{}, apperr.NotFound("customer")
	}
	if err != nil {
		return Customer{}, err
	}
	return fromRow(row), nil
}

// List returns customers whose name or email contains search, newest first. For
// the first page after is empty, for others it is the Next of the page before.
func (s *Service) List(ctx context.Context, search, after string) (CustomerPage, error) {
	if !readable(search) {
		return CustomerPage{}, apperr.Invalid("search", unreadable)
	}
	params := db.ListCustomersParams{
		Pattern: "%" + escapeLike.Replace(strings.TrimSpace(search)) + "%",
		MaxRows: settings.PageSize + 1, // the extra one shows that another page follows
	}
	if after != "" {
		createdAt, id, err := parsePosition(after)
		if err != nil {
			return CustomerPage{}, apperr.Invalid("after", "is not a position from an earlier page")
		}
		params.AfterCreatedAt, params.AfterID = &createdAt, &id
	}
	rows, err := db.New(s.pool).ListCustomers(ctx, params)
	if err != nil {
		return CustomerPage{}, err
	}

	page := CustomerPage{Items: []Customer{}} // not nil, which would be null in JSON
	if len(rows) > settings.PageSize {
		rows = rows[:settings.PageSize]
		page.Next = position(rows[len(rows)-1])
	}
	for _, row := range rows {
		page.Items = append(page.Items, fromRow(row))
	}
	return page, nil
}

const unreadable = "contains unreadable characters"

// The limits in characters, the same as in NewCustomer and in the table.
const (
	maxName  = 200
	maxEmail = 254
)

// clean returns the input as it is stored, or says what is wrong with it.
func clean(in NewCustomer) (NewCustomer, error) {
	// First, because ToLower hides invalid UTF-8.
	if !readable(in.Name) {
		return in, apperr.Invalid("name", unreadable)
	}
	if !readable(in.Email) {
		return in, apperr.Invalid("email", unreadable)
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	switch {
	case in.Name == "":
		return in, apperr.Invalid("name", "must not be blank")
	case strings.ContainsFunc(in.Name, isControl):
		return in, apperr.Invalid("name", "must not contain line breaks or other control characters")
	case utf8.RuneCountInString(in.Name) > maxName:
		return in, apperr.Invalid("name", fmt.Sprintf("must not be longer than %d characters", maxName))
	case in.Email == "":
		return in, apperr.Invalid("email", "must not be blank")
	case utf8.RuneCountInString(in.Email) > maxEmail:
		return in, apperr.Invalid("email", fmt.Sprintf("must not be longer than %d characters", maxEmail))
	case !isAddress(in.Email):
		return in, apperr.Invalid("email", "is not an email address")
	}
	return in, nil
}

// isControl finds characters with which a name could pass for several lines, for
// example in a mail: Unicode counts two line breaks apart from the others.
func isControl(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp)
}

// isAddress reports whether s is an email address and nothing else, such as a
// name in front of it.
func isAddress(s string) bool {
	address, err := mail.ParseAddress(s)
	return err == nil && address.Address == s
}

// readable reports whether s is text that Postgres accepts. U+FFFD, which
// ContainsRune also finds in place of invalid UTF-8, is refused because reading
// JSON has already put it where the text was broken.
func readable(s string) bool {
	return !strings.ContainsRune(s, utf8.RuneError) && !strings.ContainsRune(s, 0)
}

// escapeLike makes LIKE and ILIKE take every character literally.
var escapeLike = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func isEmailTaken(err error) bool {
	const uniqueViolation = "23505"
	e, ok := errors.AsType[*pgconn.PgError](err)
	return ok && e.Code == uniqueViolation && e.ConstraintName == "customers_email_key"
}

// position is where a page ends: the time and ID of its last customer. Callers
// must not rely on what is inside.
func position(last db.Customer) string {
	text := last.CreatedAt.UTC().Format(time.RFC3339Nano) + " " + last.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(text))
}

// parsePosition accepts only times that Postgres can hold: RFC 3339 ends with
// the year 9999.
func parsePosition(s string) (createdAt time.Time, id uuid.UUID, err error) {
	text, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return createdAt, id, err
	}
	first, second, _ := strings.Cut(string(text), " ")
	if createdAt, err = time.Parse(time.RFC3339Nano, first); err != nil {
		return createdAt, id, err
	}
	id, err = uuid.Parse(second)
	return createdAt, id, err
}

func fromRow(row db.Customer) Customer {
	return Customer{
		ID:        row.ID,
		Name:      row.Name,
		Email:     row.Email,
		CreatedAt: row.CreatedAt.UTC(),
	}
}
