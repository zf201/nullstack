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
	return w.sender.Send(ctx, mail.New(w.to, "New customer: "+customer.Name, mail.Title("New customer"), ...))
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

If the same job must not be saved twice, such as a mail for each user and day, use `InsertOnceTx` [with a key](#a-mail-for-each-user).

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

Do not use today's date for this: a job that is made up for, or repeated after midnight, runs later than the day it was planned for. The key of `InsertOnceTx` has the day that the mail is about: the planned day for a monthly report, and today for what is due today.

Only the last missed time is made up for. So if no app runs from that time on the 1st until the same time on the 2nd, nothing is sent that month. If you run the job by hand, the planned day is today.

For what depends on now, such as what is overdue, use `day.Today()` in `internal/platform/day`. It gives the day in your time zone.

### A mail for each user

A daily mail such as "your tasks for today" takes two jobs, so that one address that fails does not hold up the others: a daily one that saves a job for each user, and one that sends a mail to one user. Say there is a module `tasks`, made with `--owner user` and the fields `title:string due_on:date? done:bool`.

The daily job can run twice on one day: when it is new, or made up for in the morning, and again at its hour. So that nobody gets two mails, it saves the other job with `InsertOnceTx` and a key, here the user and the day. For each kind of job, a key works once, also after the job is done and gone from the queue.

In `queries.sql`:

```sql
-- name: ListUsersWithTasksDue :many
-- All users: everybody with an open task due on this day gets a mail.
SELECT DISTINCT user_id FROM tasks WHERE due_on = @day AND NOT done ORDER BY user_id;

-- name: ListTasksDue :many
SELECT title FROM tasks WHERE user_id = @user_id AND due_on = @day AND NOT done ORDER BY title;
```

In `jobs.go`:

```go
type dueJob struct{}

func (dueJob) Kind() string { return "tasks.due" }

type dueMailJob struct {
	UserID uuid.UUID `json:"userId"`
	Day    time.Time `json:"day"`
}

func (dueMailJob) Kind() string { return "tasks.due_mail" }

// RegisterJobs adds the module's workers. userService knows the addresses.
func RegisterJobs(j *jobs.Client, s *Service, userService *users.Service, sender mail.Sender) {
	jobs.Daily(j, "07:00", &dueWorker{service: s, jobs: j})
	jobs.Add(j, &dueMailWorker{service: s, users: userService, sender: sender})
}

type dueWorker struct {
	river.WorkerDefaults[dueJob]
	service *Service
	jobs    *jobs.Client
}

func (w *dueWorker) Work(ctx context.Context, _ *river.Job[dueJob]) error {
	today := day.Today()
	return platformdb.InTx(ctx, w.service.pool, func(tx pgx.Tx) error {
		userIDs, err := db.New(tx).ListUsersWithTasksDue(ctx, &today)
		if err != nil {
			return err
		}
		for _, userID := range userIDs {
			key := userID.String() + ":" + today.Format(time.DateOnly)
			if err := w.jobs.InsertOnceTx(ctx, tx, key, dueMailJob{UserID: userID, Day: today}); err != nil {
				return err
			}
		}
		return nil
	})
}

type dueMailWorker struct {
	river.WorkerDefaults[dueMailJob]
	service *Service
	users   *users.Service
	sender  mail.Sender
}

func (w *dueMailWorker) Work(ctx context.Context, job *river.Job[dueMailJob]) error {
	user, err := w.users.Get(ctx, job.Args.UserID)
	if e, ok := errors.AsType[*apperr.Error](err); ok && e.Kind == apperr.KindNotFound {
		return nil // the account was deleted in the meantime
	}
	if err != nil {
		return err
	}
	titles, err := db.New(w.service.pool).ListTasksDue(ctx, db.ListTasksDueParams{UserID: user.ID, Day: &job.Args.Day})
	if err != nil || len(titles) == 0 { // none if all were done in the meantime
		return err
	}
	return w.sender.Send(ctx, mail.New(user.Email, "Your tasks for today",
		mail.Title("Your tasks for today"), mail.Text(strings.Join(titles, "\n"))))
}
```

`db` is the package generated for tasks, and `platformdb` is `internal/platform/db`. In `addModules`, add:

```go
tasks.RegisterJobs(p.jobs, taskService, userService, p.sender)
```

- **What a key is.** It holds IDs and days, no address: it stays in the table `job_keys` and in the backups for 400 days. After that it works again, so put the day, the month or the year in it.
- **To send one again** while you develop, delete its key: `echo "DELETE FROM job_keys WHERE kind = 'tasks.due_mail'" | null db shell`.
- **It is about saving.** The one job that was saved may still [run twice](#add-a-job), and then sends a second mail. That is rare, and better than none.
- **If `InsertOnceTx` returns an error,** return it, so that the transaction is undone. Otherwise the key could be saved without its job.
- **For many thousands of users,** use one transaction for each part of them. Here all are in one, and a job has a minute (`JobTimeout` in `settings.go`): if that is too short, everything is undone, and each new attempt ends the same way. The keys make it safe to stop between two parts.
- **Test it** with `testkit.RunJob(t, client, "tasks.due")` twice: `testkit.WaitingJobs(t, pool, "tasks.due_mail")` must have one job for each user.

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
err := sender.Send(ctx, mail.New("ana@example.com", "Your invoice",
	mail.Title("Your invoice is ready"),
	mail.Text("Please pay it by Friday."),
	mail.Facts(mail.Fact{Name: "Number", Value: "2026-001"}, mail.Fact{Name: "Total", Value: "120.00 EUR"}),
	mail.Button("See the invoice", baseURL+"/invoices/"+id)))
```

`mail.New` writes the mail twice, as plain text and as HTML in the look of the app, so the two always say the same. These are its parts:

| Part | What it is |
|---|---|
| `Title` | a heading |
| `Bad`, `Good` | a heading below a red or green label, such as `mail.Bad("Down", "Our shop")` |
| `Text`, `Note` | a paragraph, and one in small print |
| `Facts` | a table of names and values |
| `Button` | a link that stands out; one in each mail is best |
| `Code` | something to copy, such as the code to sign in |
| `Line` | a line between two topics |
| `Preview` | what a list of mails shows after the subject; without it, the first `Text`. Phones show it while they are locked, so never put a code in it |

The parts are plain text. What users typed is safe in them, and HTML has no effect.

The layout is `internal/platform/mail/template.html`, and the colours are in `content.go` beside it. The template works around what mail programs cannot do, so keep to these rules when you change it:

- Tables for the layout, and styles on each element: some programs ignore `<style>`. Only the dark theme and small screens are in there, and a mail must be readable without them.
- No pictures, scripts or fonts from the internet. Many programs block them, and they tell the sender who reads the mail.
- Text has the contrast of the web app, and a colour never says something that no word says.
- Keep a mail below 100 KB, or Gmail cuts it off.

The headers of each mail also say that it is automatic, so that nobody's out-of-office mail answers it. For a newsletter this is not enough: that needs consent and a way to unsubscribe.

To write a mail without all this, fill in a `mail.Message` yourself. Its `HTML` is optional.

An amount is in cents. From 0 up, write it with `fmt.Sprintf("%d.%02d EUR", total/100, total%100)`.

Without `SMTP_URL`, nothing is sent. `null dev` prints the mail instead, but only its text, not its HTML:

```text
--- mail ---
To: Shop <app@example.com>
Subject: New customer: Ana Novak

New customer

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
