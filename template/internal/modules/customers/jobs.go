package customers

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/mail"
)

// createdJob announces a new customer. Jobs hold IDs only, because their
// arguments stay in the database and its backups.
type createdJob struct {
	CustomerID uuid.UUID `json:"customerId"`
}

func (createdJob) Kind() string { return "customers.created" }

type jobNotifier struct{ jobs *jobs.Client }

// NewNotifier returns a Notifier that saves a job for each new customer.
func NewNotifier(c *jobs.Client) Notifier {
	return jobNotifier{c}
}

func (n jobNotifier) CustomerCreated(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return n.jobs.InsertTx(ctx, tx, createdJob{CustomerID: id})
}

// RegisterJobs adds the module's workers. News of customers is sent to the
// address to.
func RegisterJobs(r *jobs.Registry, s *Service, sender mail.Sender, to string) {
	jobs.Add(r, &createdWorker{service: s, sender: sender, to: to})
}

type createdWorker struct {
	river.WorkerDefaults[createdJob]
	service *Service
	sender  mail.Sender
	to      string
}

func (w *createdWorker) Work(ctx context.Context, job *river.Job[createdJob]) error {
	customer, err := w.service.Get(ctx, job.Args.CustomerID)
	if e, ok := errors.AsType[*apperr.Error](err); ok && e.Kind == apperr.KindNotFound {
		return nil // deleted in the meantime
	}
	if err != nil {
		return err
	}
	// If the app stops right after this, the job runs again and sends a second
	// message. That is better than none.
	return w.sender.Send(ctx, mail.Message{
		To:      w.to,
		Subject: "New customer: " + customer.Name,
		Text:    "Name: " + customer.Name + "\nEmail: " + customer.Email + "\n",
	})
}
