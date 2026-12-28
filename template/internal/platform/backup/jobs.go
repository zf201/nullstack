package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/settings"
)

// RegisterJobs makes a backup each day, and looks each day whether the last good one
// is too old. The first alone would not do: nothing fails if the app is killed at
// each attempt, or if somebody empties the bucket.
func RegisterJobs(j *jobs.Client, m *Maker, sender mail.Sender, l *slog.Logger) {
	a := alarm{sender: sender, to: m.config.AlertEmail, host: m.config.Host, log: l}
	jobs.Daily(j, settings.BackupTime, &dailyWorker{maker: m, alarm: a, log: l})
	jobs.Daily(j, settings.BackupCheckTime, &checkWorker{maker: m, alarm: a})
}

// TestAlarm sends a mail as an alarm does, to try whether one arrives.
func TestAlarm(ctx context.Context, c Config, sender mail.Sender) error {
	return sender.Send(ctx, mail.New(c.AlertEmail, settings.BackupName+": a test of the alarm",
		mail.Title("A test of the alarm"),
		mail.Text(fmt.Sprintf("This is only a test. The app %s at %s sends a mail like this one when its backups fail.", settings.BackupName, c.Host))))
}

type dailyJob struct{}

func (dailyJob) Kind() string { return "backup.daily" }

type dailyWorker struct {
	river.WorkerDefaults[dailyJob]
	maker *Maker
	alarm alarm
	log   *slog.Logger
}

// Timeout is in place of settings.JobTimeout. River starts no second attempt before it
// is over, so it is a little longer than an attempt can take.
func (*dailyWorker) Timeout(*river.Job[dailyJob]) time.Duration {
	return settings.BackupTimeout + time.Minute
}

func (w *dailyWorker) Work(ctx context.Context, job *river.Job[dailyJob]) error {
	start := time.Now()
	b, err := w.maker.Make(ctx, folderOf(jobs.PlannedDay(job)))
	if err != nil {
		return w.alarm.ifLast(ctx, job.JobRow, "the daily backup failed", err)
	}
	w.log.Info("backup made", "name", b.Name, "bytes", b.Size, "seconds", int(time.Since(start).Seconds()))
	return nil
}

// folderOf returns where the backup planned for a day goes. Sunday's is only in
// weekly, which the bucket keeps longer than daily, so it is that day's one too.
func folderOf(day time.Time) string {
	if day.Weekday() == time.Sunday {
		return Weekly
	}
	return Daily
}

type checkJob struct{}

func (checkJob) Kind() string { return "backup.check" }

type checkWorker struct {
	river.WorkerDefaults[checkJob]
	maker *Maker
	alarm alarm
}

func (w *checkWorker) Work(ctx context.Context, job *river.Job[checkJob]) error {
	_, problem, err := w.maker.Check(ctx)
	if err != nil {
		return w.alarm.ifLast(ctx, job.JobRow, "the backups cannot be checked", err)
	}
	if problem == nil {
		return nil
	}
	// At the first start of the app, or after it was off for days, the backup that
	// repairs this may be under way. A job that was run by hand has no ID.
	if job.ID != 0 && time.Since(job.CreatedAt) < settings.BackupTimeout {
		return river.JobSnooze(10 * time.Minute)
	}
	return w.alarm.raise(ctx, "there is no recent backup", problem)
}

// alarm tells a person.
type alarm struct {
	sender mail.Sender
	to     string
	host   string // of the app
	log    *slog.Logger
}

// ifLast raises the alarm if the job will not be tried again. It returns err.
func (a alarm) ifLast(ctx context.Context, job *rivertype.JobRow, what string, err error) error {
	// An app that stops interrupts its jobs, and works them again at its next start.
	if job.Attempt < job.MaxAttempts || errors.Is(err, context.Canceled) {
		return err
	}
	// The job's own time may be over.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settings.MailTimeout)
	defer cancel()
	return errors.Join(err, a.raise(ctx, what, err))
}

func (a alarm) raise(ctx context.Context, what string, reason error) error {
	a.log.Error("backups need attention", "problem", what, "error", reason)
	return a.sender.Send(ctx, mail.New(a.to, settings.BackupName+": "+what,
		mail.Bad("Backups", "The backups need attention"),
		mail.Text(fmt.Sprintf("The app %s at %s has a problem with its backups: %s.", settings.BackupName, a.host, what)),
		mail.Text(log.MaskEmails(reason.Error())),
		mail.Text(`Until this is repaired, newer data would be lost with the database. On the server, "app backup" makes a backup at once and says what is wrong, and "app backup --status" shows the last good one.`)))
}
