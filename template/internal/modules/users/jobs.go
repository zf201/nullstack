package users

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/settings"
)

// planJob decides about the mails of all requests that wait for it. Only a job looks
// whether an address has an account, so that the answer to the browser never tells.
type planJob struct{}

func (planJob) Kind() string { return "users.plan_sign_in_mails" }

func (planJob) InsertOpts() river.InsertOpts { return river.InsertOpts{Priority: 2} }

// codeJob mails a code, or that there is no account. The job makes the code itself, so
// that no code is ever in the database.
type codeJob struct {
	RequestID  uuid.UUID `json:"requestId"`
	IsStranger bool      `json:"isStranger"` // has no account
}

func (codeJob) Kind() string { return "users.sign_in_code" }

// InsertOpts lets the mails to people with an account go first, also before plans.
func (j codeJob) InsertOpts() river.InsertOpts {
	if j.IsStranger {
		return river.InsertOpts{Priority: 3}
	}
	return river.InsertOpts{Priority: 1}
}

// removeExpiredJob removes sessions, requests and limits that are over. They have no
// effect by then, and only take up room.
type removeExpiredJob struct{}

func (removeExpiredJob) Kind() string { return "users.remove_expired" }

// RegisterJobs adds the module's workers. The mails link to pages below baseURL.
func RegisterJobs(j *jobs.Client, s *Service, sender mail.Sender, baseURL string, l *slog.Logger) {
	jobs.Add(j, &planWorker{service: s, log: l})
	jobs.Add(j, &codeWorker{service: s, sender: sender, baseURL: baseURL})
	jobs.Every(j, settings.SignInCleanInterval, &removeExpiredWorker{service: s})
}

// planWorker does the planJobs, each for all requests that wait. See planMails.
type planWorker struct {
	river.WorkerDefaults[planJob]
	service *Service
	log     *slog.Logger
}

func (w *planWorker) Work(ctx context.Context, _ *river.Job[planJob]) error {
	isUsedUp, err := w.service.planMails(ctx)
	if err == nil && isUsedUp {
		w.log.Warn("so many codes were asked for that addresses without an account get no mail for up to an hour", "mails", settings.SignInMailsPerHour)
	}
	return err
}

// codeWorker does the codeJobs. If a mail fails, the job is tried again with a new code.
type codeWorker struct {
	river.WorkerDefaults[codeJob]
	service *Service
	sender  mail.Sender
	baseURL string
}

func (w *codeWorker) Work(ctx context.Context, job *river.Job[codeJob]) error {
	m, ok, err := w.service.makeCode(ctx, job.Args.RequestID)
	if err != nil || !ok {
		return err
	}
	if m.code == "" {
		return w.sender.Send(ctx, noAccountMail(m.email, w.baseURL))
	}
	return w.sender.Send(ctx, codeMail(m))
}

type removeExpiredWorker struct {
	river.WorkerDefaults[removeExpiredJob]
	service *Service
}

func (w *removeExpiredWorker) Work(ctx context.Context, _ *river.Job[removeExpiredJob]) error {
	return w.service.removeExpired(ctx)
}
