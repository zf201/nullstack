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

`RegisterJobs` adds the worker with `jobs.Add`, and `addModules` in `cmd/app/app.go` calls `RegisterJobs`.

The service saves the job in the transaction that saves the customer:

```go
return s.jobs.InsertTx(ctx, tx, createdJob{CustomerID: row.ID})
```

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

Such a job needs no arguments: `type reminderJob struct{}`. In `RegisterJobs`, use one of these instead of `jobs.Add`:

```go
jobs.Daily(j, "07:00", &reminderWorker{service: s, sender: sender})
jobs.Every(j, time.Hour, &cleanupWorker{service: s})
```

| | `jobs.Daily` | `jobs.Every` |
|---|---|---|
| runs | each day at this time, also when the clocks change | once in each interval: each full hour, or for `7*24*time.Hour` on Mondays at 00:00 UTC |
| after a failure | tries again, for about four hours | waits for the next time |

The time zone is `TimeZone` in `internal/settings/settings.go`. It is `Europe/Ljubljana` until you change it.

Each time gives one job, also if several copies of the app run or if the app is started again. If no app ran at that time, the job runs at the next start, once. So a new job, or one whose `Kind` you changed, also runs once at its first start, whatever the hour. Changing only its time does not run it twice on one day.

For a job on some days only, use `jobs.Daily` and leave early on the others:

```go
if day.Today().Day() != 1 { // or Weekday() != time.Monday
	return nil
}
```

If no app runs on that whole day, the job is not made up for.

What day it is depends on the time zone too. `day.Today()` in `internal/platform/day` gives the right one, for example to find what is overdue.

## Run a job now

While you develop, do not wait until 7:00:

```sh
go run ./cmd/app job run customers.created
```

It runs the job at once and prints its mail and its error in this terminal. A job that is saved with data, such as this one, runs again with the data of the newest one. It works only in development.

In a test, `testkit.RunJob(t, client, "customers.created")` does the same.

## Send mail

Send mail from a job, not from a request, so that a slow mail server does not make the user wait. Use the `mail.Sender` that `addModules` passes on:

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
