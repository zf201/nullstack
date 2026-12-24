# Jobs and mail

This page shows how to do work after a request has been answered, and how to send mail.

A job is a row in Postgres. It is saved in the same transaction as the data it belongs to: if saving the customer fails, there is no job, and if it works, the job cannot get lost. The queue is [River](https://riverqueue.com/), which runs inside the app, so there is no other service to start.

## Add a job

The example sends a mail when a customer is created. All of it is in `internal/modules/customers/jobs.go`.

First, the job says what it needs and what it is called:

```go
type createdJob struct {
	CustomerID uuid.UUID `json:"customerId"`
}

func (createdJob) Kind() string { return "customers.created" }
```

A worker does the work:

```go
type createdWorker struct {
	river.WorkerDefaults[createdJob]
	service *Service
	sender  mail.Sender
	to      string
}

func (w *createdWorker) Work(ctx context.Context, job *river.Job[createdJob]) error {
	customer, err := w.service.Get(ctx, job.Args.CustomerID)
	// ...
	return w.sender.Send(ctx, mail.Message{To: w.to, Subject: "New customer: " + customer.Name, Text: "..."})
}
```

`RegisterJobs` adds the worker with `jobs.Add`, and `newApp` in `cmd/app/app.go` calls `RegisterJobs`.

The service saves the job inside its transaction, with `InsertTx`. In the example it does so through the `Notifier` interface, so that tests of the service need no jobs.

Two rules:

- **Save IDs only.** The job's data stays in the database and its backups. Read the rest when the job runs, and expect that it may be gone.
- **A job can run twice**, for example when the app stops at the wrong moment. A second run must do no harm.

## When a job fails

Return an error, and the job runs again: after 1 second, then 16, then 81, and so on, up to 25 attempts in about three weeks. Each failure is in the [log](logs.md) as `job failed`.

To see the jobs:

```sh
echo 'SELECT kind, state, attempt FROM river_job ORDER BY id DESC LIMIT 10' | null db shell
```

One attempt may take a minute, and two jobs run at a time. Both are [constants](settings.md#constants-in-settingsgo).

## Run a job at regular times

Register it with `jobs.Every` instead of `jobs.Add`. It runs when the app starts, and then at each interval:

```go
jobs.Every(r, time.Hour, &cleanupWorker{service: s})
```

If several copies of the app run, only one of them plans the job, so it still runs once per interval. After a restart, it can run sooner than the interval says, so it must do no harm when it runs more often. A failed run is not repeated, because the next one does the work.

## Send mail

Send mail from a job, not from a request, so that a slow mail server does not make the user wait. Use the `mail.Sender` that `newApp` passes on:

```go
err := sender.Send(ctx, mail.Message{
	To:      "ana@example.com",
	Subject: "Welcome",
	Text:    "Hello Ana",
	HTML:    "<p>Hello Ana</p>", // optional
})
```

Without `SMTP_URL`, nothing is sent. `null dev` prints the mail instead, but only its text, not its HTML:

```text
--- mail ---
To: Shop <app@example.com>
Subject: New customer: Ana Novak

Name: Ana Novak
Email: ana@example.com
--- end of mail ---
```

To send real mail, set [`SMTP_URL`](settings.md#smtp_url). Production requires it.
