package users

import (
	"context"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/settings"
)

// codeJob mails a code, or that there is no account. The job makes the code itself, so
// that no code is ever in the database.
type codeJob struct {
	RequestID uuid.UUID `json:"requestId"`
}

func (codeJob) Kind() string { return "users.sign_in_code" }

type removeExpiredJob struct{}

func (removeExpiredJob) Kind() string { return "users.remove_expired" }

// RegisterJobs adds the module's workers. The mails link to pages below baseURL.
func RegisterJobs(j *jobs.Client, s *Service, sender mail.Sender, baseURL string) {
	jobs.Add(j, &codeWorker{service: s, sender: sender, baseURL: baseURL})
	jobs.Every(j, settings.SignInCleanInterval, &removeExpiredWorker{service: s})
}

type codeWorker struct {
	river.WorkerDefaults[codeJob]
	service *Service
	sender  mail.Sender
	baseURL string
}

func (w *codeWorker) Work(ctx context.Context, job *river.Job[codeJob]) error {
	email, code, ok, err := w.service.makeCode(ctx, job.Args.RequestID)
	if err != nil || !ok {
		return err
	}
	if code == "" {
		return w.sender.Send(ctx, noAccountMail(email, w.baseURL))
	}
	return w.sender.Send(ctx, codeMail(email, code))
}

type removeExpiredWorker struct {
	river.WorkerDefaults[removeExpiredJob]
	service *Service
}

func (w *removeExpiredWorker) Work(ctx context.Context, _ *river.Job[removeExpiredJob]) error {
	return w.service.removeExpired(ctx)
}
