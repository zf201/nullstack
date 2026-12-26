package customers

import (
	"cmp"
	"context"
	"errors"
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
	values, err := clean(in)
	if err != nil {
		return Customer{}, err
	}
	var row db.Customer
	err = platformdb.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		row, err = db.New(tx).CreateCustomer(ctx, values)
		if err != nil {
			return refused(err)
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

// List returns the customers that pass the filter, newest first. For the first page
// after is empty, for others it is the Next of the page before.
func (s *Service) List(ctx context.Context, filter CustomerFilter, after string) (CustomerPage, error) {
	search, searchErr := text.Line("search", filter.Search, 0, 254)
	afterCreatedAt, afterID, afterErr := platformdb.After(after)
	if err := cmp.Or(searchErr, afterErr); err != nil {
		return CustomerPage{}, err
	}
	rows, err := db.New(s.pool).ListCustomers(ctx, db.ListCustomersParams{
		Pattern:        "%" + platformdb.EscapeLike(search) + "%",
		Status:         string(filter.Status),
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

// Update saves an edit, unless the customer has changed since the user saw it:
// it would undo what somebody else has done.
func (s *Service) Update(ctx context.Context, id uuid.UUID, edit CustomerEdit) (Customer, error) {
	values, err := clean(NewCustomer{Name: edit.Name, Email: edit.Email, Notes: edit.Notes})
	if err != nil {
		return Customer{}, err
	}
	row, err := db.New(s.pool).UpdateCustomer(ctx, db.UpdateCustomerParams{
		ID:      id,
		Version: edit.Version,
		Name:    values.Name,
		Email:   values.Email,
		Notes:   values.Notes,
		Status:  string(edit.Status),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.Get(ctx, id); err != nil {
			return Customer{}, err
		}
		return Customer{}, apperr.Conflict("customer_changed", "somebody else has changed this customer; load it again")
	}
	return fromRow(row), refused(err)
}

// Delete removes a customer for good, whatever its version: who deletes a customer
// means all of it. One to whom data of other modules belongs stays.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := db.New(s.pool).DeleteCustomer(ctx, id)
	if others := platformdb.UsedBy(err); others != "" {
		return apperr.Conflict("customer_in_use", others+" still belong to this customer")
	}
	return platformdb.OrNotFound(err, "customer")
}

// refused says it in words when the table refuses to save a customer.
func refused(err error) error {
	if platformdb.IsDuplicate(err, "customers_email_key") {
		return apperr.Conflict("email_taken", "a customer with this email already exists")
	}
	return err
}

// clean returns the input as it is stored, or says what is wrong with it. The
// lengths are those of NewCustomer and of the table.
func clean(in NewCustomer) (db.CreateCustomerParams, error) {
	name, nameErr := text.Line("name", in.Name, 1, 200)
	email, emailErr := text.Email("email", in.Email)
	notes, notesErr := text.Lines("notes", in.Notes, 0, 2000)
	return db.CreateCustomerParams{Name: name, Email: email, Notes: notes}, cmp.Or(nameErr, emailErr, notesErr)
}

// fromRow makes what the API shows of a row. A new column shows up only once it is here.
func fromRow(row db.Customer) Customer {
	return Customer{
		ID:        row.ID,
		Name:      row.Name,
		Email:     row.Email,
		Status:    Status(row.Status),
		Notes:     row.Notes,
		Version:   row.Version,
		CreatedAt: row.CreatedAt.UTC(),
	}
}
