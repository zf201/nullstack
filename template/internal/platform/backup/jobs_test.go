package backup_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// startJobs starts the jobs of an app that makes backups.
func startJobs(t *testing.T, pool *pgxpool.Pool, maker *backup.Maker, outbox *testkit.Outbox) *jobs.Client {
	t.Helper()
	client := testkit.Jobs(t, pool)
	backup.RegisterJobs(client, maker, outbox, slog.New(slog.DiscardHandler))
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(t, client, time.Second) })
	return client
}

func stop(t *testing.T, client *jobs.Client, wait time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := client.Stop(ctx); err != nil {
		t.Errorf("Stop = %v", err)
	}
}

func waitForState(t *testing.T, pool *pgxpool.Pool, kind, state string) (attempt int) {
	t.Helper()
	var id int64
	for deadline := time.Now().Add(10 * time.Second); id == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no job %s was saved", kind)
		}
		_ = pool.QueryRow(t.Context(), "SELECT id FROM river_job WHERE kind = $1", kind).Scan(&id) // none yet
	}
	return testkit.WaitForJob(t, pool, id, state)
}

// At the first start a backup is made at once, but one, also if two copies of the app
// start together. That there is none yet alarms nobody.
func TestFirstStartOfTwoInstancesMakesOneBackup(t *testing.T) {
	t.Parallel()
	pool := testkit.Database(t)
	maker, storage, _ := newMaker(t, address(pool), fake(t, "sleep 0.5; "+good))
	var outbox testkit.Outbox
	for range 2 {
		startJobs(t, pool, maker, &outbox)
	}
	waitForState(t, pool, "backup.check", "scheduled")
	waitForState(t, pool, "backup.daily", "completed")
	time.Sleep(500 * time.Millisecond) // for a second one, if there were one
	var saved int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = 'backup.daily'").Scan(&saved); err != nil || saved != 1 {
		t.Errorf("%d jobs, %v; want one", saved, err)
	}
	if files := storage.Files(); len(files) != 1 {
		t.Errorf("backups = %q, want one", files)
	}
	if mails := outbox.Sent(); len(mails) > 0 {
		t.Errorf("sent %+v, want nothing", mails)
	}
}

func TestStopDuringABackup(t *testing.T) {
	t.Parallel()
	pool := testkit.Database(t)
	pid := filepath.Join(t.TempDir(), "pid")
	maker, storage, _ := newMaker(t, address(pool), fake(t, "echo $$ > "+pid+"; "+long+"; exec sleep 60"))
	uploading := make(chan bool, 1)
	storage.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Has("partNumber") {
			uploading <- true
		}
		return false
	}
	var outbox testkit.Outbox
	client := startJobs(t, pool, maker, &outbox)
	select {
	case <-uploading:
	case <-time.After(10 * time.Second):
		t.Fatal("no upload has begun")
	}
	start := time.Now()
	stop(t, client, 100*time.Millisecond)
	if took := time.Since(start); took > 100*time.Millisecond+settings.JobInterruptTimeout {
		t.Errorf("stopping took %v", took)
	}
	if attempt := waitForState(t, pool, "backup.daily", "available"); attempt != 0 {
		t.Errorf("attempt = %d, want 0, because the next start makes the backup", attempt)
	}
	if storage.Files() != nil || storage.Unfinished() != 0 || len(outbox.Sent()) != 0 {
		t.Errorf("left %q, %d uploads and %+v", storage.Files(), storage.Unfinished(), outbox.Sent())
	}
	content, err := os.ReadFile(pid)
	if err != nil {
		t.Fatal(err)
	}
	process, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(process, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("pg_dump still runs: %v", err)
	}
}

// A backup may take longer than settings.JobRescueAfter, when River takes other jobs
// for left behind.
func TestLongBackupIsNotStartedTwice(t *testing.T) {
	t.Parallel()
	pool := testkit.Database(t)
	maker, storage, _ := newMaker(t, address(pool), fake(t, good))
	client := testkit.Jobs(t, pool)
	backup.RegisterJobs(client, maker, &testkit.Outbox{}, slog.New(slog.DiscardHandler))
	// One runs in another instance, and one was left behind by a crash.
	testkit.Exec(t, pool, `INSERT INTO river_job (kind, args, max_attempts, state, attempt, attempted_at) VALUES
		('backup.daily', '{"plannedFor":"2020-01-01"}', 10, 'running', 1, now() - $1::interval),
		('backup.daily', '{"plannedFor":"2020-01-02"}', 10, 'running', 1, now() - $2::interval)`,
		settings.BackupTimeout, settings.BackupTimeout+2*time.Minute)
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer stop(t, client, time.Second)
	if attempts := testkit.WaitForJob(t, pool, 2, "completed"); attempts != 2 {
		t.Errorf("the one that was left behind has %d attempts, want 2", attempts)
	}
	if attempts := testkit.WaitForJob(t, pool, 1, "running"); attempts != 1 {
		t.Errorf("the one that still runs has %d attempts, want 1", attempts)
	}
	if n := len(storage.Files()); n == 0 {
		t.Error("no backup was made")
	}
}

// The day is the one for which the job was planned, where the users are. The time in
// the name is UTC.
func TestSundaysBackupIsTheWeeklyOne(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ planned, now, want string }{
		{"2027-03-27", "2027-03-27T04:00:00+01:00", "daily/nullapp-app.example.com-20270327T030000Z"},
		{"2027-03-28", "2027-03-28T04:00:00+02:00", "weekly/nullapp-app.example.com-20270328T020000Z"}, // the clocks changed an hour ago
		{"2027-10-31", "2027-10-31T04:00:00+01:00", "weekly/nullapp-app.example.com-20271031T030000Z"}, // and back
		{"2027-03-28", "2027-03-29T01:30:00+02:00", "weekly/nullapp-app.example.com-20270328T233000Z"}, // repeated after midnight
		{"2027-03-29", "2027-03-29T04:00:00+02:00", "daily/nullapp-app.example.com-20270329T020000Z"},
		{"2027-03-28", "2027-03-27T23:00:00Z", "weekly/nullapp-app.example.com-20270327T230000Z"}, // still Saturday in UTC
	} {
		maker, storage, _ := newMaker(t, testkit.ServerURL(), fake(t, good))
		now, err := time.Parse(time.RFC3339, c.now)
		if err != nil {
			t.Fatal(err)
		}
		maker.SetClock(now)
		row := &rivertype.JobRow{Attempt: 1, MaxAttempts: 10, EncodedArgs: []byte(`{"plannedFor":"` + c.planned + `"}`)}
		if err := backup.WorkDaily(t.Context(), maker, nil, row); err != nil {
			t.Fatal(err)
		}
		if got := storage.Files(); len(got) != 1 || got[0] != c.want+"-v1.2.3_dirty.dump.age" {
			t.Errorf("planned for %s at %s: %q, want %s", c.planned, c.now, got, c.want)
		}
	}
}

func TestLastFailureRaisesTheAlarm(t *testing.T) {
	t.Parallel()
	maker, _, _ := newMaker(t, testkit.ServerURL(), fake(t, "echo 'role eva@example.com is gone' >&2; exit 1"))
	var outbox testkit.Outbox
	for _, attempt := range []int{1, 9} {
		if err := backup.WorkDaily(t.Context(), maker, &outbox, &rivertype.JobRow{Attempt: attempt, MaxAttempts: 10}); err == nil {
			t.Error("a failed backup is no error, so it is not repeated")
		}
	}
	if mails := outbox.Sent(); len(mails) != 0 {
		t.Errorf("sent %+v before the last attempt", mails)
	}
	if err := backup.WorkDaily(t.Context(), maker, &outbox, &rivertype.JobRow{Attempt: 10, MaxAttempts: 10}); err == nil {
		t.Error("a failed backup is no error")
	}
	mails := outbox.Sent()
	if len(mails) != 1 || mails[0].To != "ana@example.com" || mails[0].Subject != "nullapp: the daily backup failed" ||
		!strings.Contains(mails[0].Text, "is gone") || !strings.Contains(mails[0].Text, "nullapp at app.example.com") || strings.Contains(mails[0].Text, "eva@example.com") {
		t.Errorf("sent %+v, want one with the reason, and no address in it", mails)
	}

	// The app stops during the last attempt, which it will repeat.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := backup.WorkDaily(ctx, maker, &outbox, &rivertype.JobRow{Attempt: 10, MaxAttempts: 10}); !errors.Is(err, context.Canceled) || len(outbox.Sent()) != 1 {
		t.Errorf("interrupted: %v and %d mails, want no second one", err, len(outbox.Sent()))
	}
}

func TestOldBackupRaisesTheAlarm(t *testing.T) {
	t.Parallel()
	const last = "daily/" + settings.BackupName + "-app.example.com-20270130T030000Z-v1.4.0.dump.age"
	made := time.Date(2027, 1, 30, 3, 0, 0, 0, time.UTC)
	long := time.Now().Add(-2 * settings.BackupTimeout)
	for name, c := range map[string]struct {
		file   string
		now    time.Time
		job    rivertype.JobRow
		before func(http.ResponseWriter, *http.Request) bool
		want   string // in the mail
		again  bool
	}{
		"fresh":                       {last, made.Add(47 * time.Hour), rivertype.JobRow{ID: 1, CreatedAt: long}, nil, "", false},
		"old":                         {last, made.Add(49 * time.Hour), rivertype.JobRow{ID: 1, CreatedAt: long}, nil, last, false},
		"none":                        {"", made, rivertype.JobRow{ID: 1, CreatedAt: long}, nil, "there is no backup of this app yet", false},
		"none, by hand":               {"", made, rivertype.JobRow{CreatedAt: time.Now()}, nil, "there is no backup of this app yet", false},
		"none, but it may be made":    {"", made, rivertype.JobRow{ID: 1, CreatedAt: time.Now()}, nil, "", true},
		"storage refuses":             {last, made, rivertype.JobRow{ID: 1, Attempt: 1, MaxAttempts: 10}, answer("GET", 403), "", true},
		"storage refuses for the end": {last, made, rivertype.JobRow{ID: 1, Attempt: 10, MaxAttempts: 10}, answer("GET", 403), "403 Forbidden", true},
	} {
		maker, storage, _ := newMaker(t, "", "")
		storage.Before = c.before
		if c.file != "" {
			storage.Save(c.file, []byte("content"))
		}
		maker.SetClock(c.now)
		var outbox testkit.Outbox
		err := backup.WorkCheck(t.Context(), maker, &outbox, &c.job)
		if (err != nil) != c.again {
			t.Errorf("%s: %v, want an error = %t", name, err, c.again)
		}
		if _, snoozed := errors.AsType[*river.JobSnoozeError](err); snoozed != (name == "none, but it may be made") {
			t.Errorf("%s: %v, want that it waits = %t", name, err, !snoozed)
		}
		mails := outbox.Sent()
		if (len(mails) == 1) != (c.want != "") || len(mails) == 1 && !strings.Contains(mails[0].Text, c.want) {
			t.Errorf("%s: sent %+v, want %q", name, mails, c.want)
		}
	}
	// The mail server is down: the job tries again.
	maker, _, _ := newMaker(t, "", "")
	if err := backup.WorkCheck(t.Context(), maker, &testkit.Outbox{Err: errors.New("no mail today")}, &rivertype.JobRow{ID: 1}); err == nil {
		t.Error("an alarm that was not sent is no error")
	}
}
