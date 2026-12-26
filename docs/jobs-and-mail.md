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

Each time gives one job, also if several copies of the app run or if the app is started again. If no app ran at that time, the job runs at the next start, once. So a new job, or one whose `Kind` you changed, also runs once at its first start, whatever the hour.

For a job on some days only, use `jobs.Daily` and leave early on the others:

```go
planned := jobs.PlannedDay(job)
if planned.Day() != 1 { // or Weekday() != time.Monday
	return nil
}
```

Do not use today's date for this: a job that is made up for, or repeated after midnight, runs later than the day it was planned for. If you save what was already sent, save the planned day with it.

Only the last missed time is made up for. So if no app runs from that time on the 1st until the same time on the 2nd, nothing is sent that month. If you run the job by hand, the planned day is today.

For what depends on now, such as what is overdue, use `day.Today()` in `internal/platform/day`. It gives the day in your time zone.

### A mail for each user

A daily mail such as "your tasks for today" takes two jobs, so that one address that fails does not hold up the others:

1. The daily job finds the users who get a mail, and saves a job with the `UserID` and the day for each, with `InsertTx`. Its query is for all users, so it says so: `-- All users: everybody with a task due on this day gets a mail.`
2. The other job gets the user with `Get` of the module `users`, reads what is due, and sends the mail to `user.Email`. If the user is not found, the account was deleted: return `nil`. Never save the address in the job; a test refuses text there.

The daily job can run twice on one day: when it is new, or made up for in the morning, and again at its hour. So that nobody gets two mails, note what was planned, in the transaction that saves the jobs:

```sql
CREATE TABLE task_reminders (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    day     date NOT NULL,
    PRIMARY KEY (user_id, day)
);
```

```sql
-- name: PlanReminders :many
-- All users: everybody with a task due on this day gets a mail.
INSERT INTO task_reminders (user_id, day)
SELECT DISTINCT user_id, @day::date FROM tasks WHERE due_on = @day AND NOT done
ON CONFLICT DO NOTHING
RETURNING user_id;
```

It returns only the users who have no mail planned for this day yet.

## Run a job now

While you develop, do not wait until 7:00:

```sh
null job run customers.created
```

It runs the job at once and prints its mail and its error in this terminal. A job that is saved with data, such as this one, runs again with the data of the newest one. Without a kind, `null job run` lists the jobs. It works only in development.

In a test, `testkit.RunJob(t, client, "customers.created")` does the same. If a job saves other jobs, such as a daily one that orders a mail for each invoice, `testkit.WaitingJobs(t, pool, "invoices.overdue")` returns the data of those that wait: check that there is one for each, and that a second run adds none.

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

An amount is in cents. From 0 up, write it with `fmt.Sprintf("%d.%02d EUR", total/100, total%100)`.

Without `SMTP_URL`, nothing is sent. `null dev` prints the mail instead, but only its text, not its HTML:

```text
--- mail ---
To: Shop <app@example.com>
Subject: New customer: Ana Novak

Name: Ana Novak
Email: ana@example.com
--- end of mail ---
```

To send real mail, set [`SMTP_URL`](settings.md#smtp_url), or [use the API of a mail service](#use-a-mail-service). Production requires one of them.

## Use a mail service

Most mail services also offer SMTP. Then put their address, user and password into `SMTP_URL`, and you are done.

To use the API of a service instead, for example because your server may not connect to mail servers, write your own `mail.Sender`. All mail goes through it: the codes to sign in, the mails of your modules and the alarm of the backups. Nothing else changes.

1. Add `internal/platform/mail/service.go`. Address and fields differ between services, so take them from the documentation of yours:

```go
package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"example.com/app/internal/settings"
)

const serviceURL = "https://api.mail-service.example/emails"

type service struct{ url, key, from string }

// NewService returns a sender that uses the API of our mail service.
func NewService(key, from string) Sender {
	return service{url: serviceURL, key: key, from: from}
}

func (s service) Send(ctx context.Context, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, settings.MailTimeout)
	defer cancel()
	body, err := json.Marshal(map[string]string{
		"from": s.from, "to": m.To, "subject": oneLine(m.Subject), "text": m.Text, "html": m.HTML,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("send mail: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		// Without the answer, which could quote the mail and so the code in it.
		return fmt.Errorf("send mail: the mail service answered %s", res.Status)
	}
	return nil
}
```

2. In `internal/settings/settings.go`, set `UsesSMTP = false`. Production then requires [`MAIL_API_KEY`](settings.md#mail_api_key) in place of `SMTP_URL`, and the tests of SMTP are skipped.
3. In `cmd/app/mail.go`, return your sender in place of the error that is there. Without a key, `null dev` still prints the mail:

```go
return mail.NewService(cfg.MailKey, cfg.MailFrom), nil
```

4. Test the sender with `httptest.NewServer`: what it sends, and that a refusal is an error.

An error makes the job run again, so return one whenever the mail was not accepted.
