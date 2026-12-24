package customers

import (
	"cmp"
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers/internal/db"
	"example.com/app/internal/platform/apperr"
	platformdb "example.com/app/internal/platform/db"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/text"
	"example.com/app/internal/settings"
)

// Service holds the use cases of customers.
type Service struct {
	pool *pgxpool.Pool
	jobs *jobs.Client
}

// NewService returns a service that stores customers in pool, and saves its jobs
// with j.
func NewService(pool *pgxpool.Pool, j *jobs.Client) *Service {
	return &Service{pool: pool, jobs: j}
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
		if platformdb.IsDuplicate(err, "customers_email_key") {
			return apperr.Conflict("email_taken", "a customer with this email already exists")
		}
		if err != nil {
			return err
		}
		return s.jobs.InsertTx(ctx, tx, createdJob{CustomerID: row.ID})
	})
	if err != nil {
		return Customer{}, err
	}
	return fromRow(row), nil
}

// Get returns one customer.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Customer, error) {
	row, err := db.New(s.pool).GetCustomer(ctx, id)
	return fromRow(row), platformdb.OrNotFound(err, "customer")
}

// List returns customers whose name or email contains search, newest first. For
// the first page after is empty, for others it is the Next of the page before.
func (s *Service) List(ctx context.Context, search, after string) (CustomerPage, error) {
	search, searchErr := text.Line("search", search, 0, 254)
	afterCreatedAt, afterID, afterErr := platformdb.After(after)
	if err := cmp.Or(searchErr, afterErr); err != nil {
		return CustomerPage{}, err
	}
	rows, err := db.New(s.pool).ListCustomers(ctx, db.ListCustomersParams{
		Pattern:        "%" + platformdb.EscapeLike(search) + "%",
		AfterCreatedAt: afterCreatedAt,
		AfterID:        afterID,
		MaxRows:        settings.PageSize + 1, // for platformdb.Page
	})
	if err != nil {
		return CustomerPage{}, err
	}
	rows, next := platformdb.Page(rows, func(last db.Customer) (time.Time, uuid.UUID) { return last.CreatedAt, last.ID })
	items := make([]Customer, 0, len(rows)) // not nil, which would be null in JSON
	for _, row := range rows {
		items = append(items, fromRow(row))
	}
	return CustomerPage{Items: items, Next: next}, nil
}

// clean returns the input as it is stored, or says what is wrong with it. The
// lengths are those of NewCustomer and of the table.
func clean(in NewCustomer) (NewCustomer, error) {
	name, nameErr := text.Line("name", in.Name, 1, 200)
	email, emailErr := text.Email("email", in.Email)
	return NewCustomer{Name: name, Email: email}, cmp.Or(nameErr, emailErr)
}

func fromRow(row db.Customer) Customer {
	return Customer{
		ID:        row.ID,
		Name:      row.Name,
		Email:     row.Email,
		CreatedAt: row.CreatedAt.UTC(),
	}
}
