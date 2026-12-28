package customers

import (
	"context"
	"errors"

	"github.com/google/uuid"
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

// RegisterJobs adds the module's workers. News of customers is sent to the
// address to.
func RegisterJobs(j *jobs.Client, s *Service, sender mail.Sender, to string) {
	jobs.Add(j, &createdWorker{service: s, sender: sender, to: to})
}

// createdWorker does the createdJobs. If Work returns an error, the job is tried again
// later. nil means that it is done.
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
	return w.sender.Send(ctx, mail.New(w.to, "New customer: "+customer.Name,
		mail.Preview(customer.Email),
		mail.Title("New customer"),
		mail.Facts(mail.Fact{Name: "Name", Value: customer.Name}, mail.Fact{Name: "Email", Value: customer.Email})))
}
