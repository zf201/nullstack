package jobs

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"example.com/app/internal/platform/day"
	"example.com/app/internal/settings"
)

// A regular job is one that nobody saves. River saves it when its time comes, in
// one of the instances if several run. Each time gives one job: starting the app
// again gives no second one, and if no app ran at that time, the job is saved at
// the next start, once, however many times have passed. So a new job, or one with a
// new kind, also runs at its first start.

// Every registers the worker of a job that runs once in each interval, counted in
// UTC: each full hour, or for seven days each Monday at midnight. A failed attempt is
// not repeated, because the next run does the work. Like Add, it panics if the kind
// already has a worker, and it has to be called before Start.
func Every[A river.JobArgs](c *Client, interval time.Duration, w river.Worker[A]) {
	if interval < time.Second || interval >= settings.JobRetention {
		panic(fmt.Sprintf("a job cannot run every %v, only from each second to less than settings.JobRetention; "+
			"for a longer time use jobs.Daily, with a worker that does nothing unless jobs.PlannedDay is the right day", interval))
	}
	add(c, w, 1, func(t time.Time) (last string, next time.Time) {
		begun := t.UTC().Truncate(interval)
		return begun.Format(time.RFC3339Nano), begun.Add(interval)
	})
}

// dailyAttempts are spread over about four hours: long enough for a mail server to
// come back, and over before the next day.
const dailyAttempts = 10

// Daily registers the worker of a job that runs each day at a time such as "07:00"
// in settings.TimeZone. A failed attempt is repeated, for about four hours. Each
// day is planned once, also if the time changes. Apart from that it is as Every.
func Daily[A river.JobArgs](c *Client, at string, w river.Worker[A]) {
	clock, err := time.Parse("15:04", at)
	if err != nil {
		panic(fmt.Sprintf("a daily job cannot run at %q: use a time such as 07:00", at))
	}
	add(c, w, dailyAttempts, dailyAt(clock.Hour(), clock.Minute(), day.Zone()))
}

func dailyAt(hour, minute int, zone *time.Location) schedule {
	return func(t time.Time) (last string, next time.Time) {
		year, month, today := t.In(zone).Date()
		// By the calendar, as a day has 23 or 25 hours when the clocks change. If that
		// skips the time, Go takes one an hour off, which may be on the day before.
		on := func(d int) time.Time { return time.Date(year, month, d, hour, minute, 0, 0, zone) }
		d := today + 1
		for on(d).After(t) {
			d--
		}
		return time.Date(year, month, d, 0, 0, 0, 0, time.UTC).Format(time.DateOnly), on(d + 1)
	}
}

// schedule returns the name of the last time for a job up to t, and the next time.
type schedule func(t time.Time) (last string, next time.Time)

// lookAgain is how soon River tries to save a job again. It forgets a time at which
// that failed, for example because Postgres was starting. A job that is saved
// already is not saved twice.
const lookAgain = 5 * time.Minute

// Next makes it a river.PeriodicSchedule. River goes on from the time before, which
// is long ago if the computer was asleep.
func (s schedule) Next(before time.Time) time.Time {
	t := before
	if now := time.Now(); now.After(t) {
		t = now
	}
	_, next := s(t)
	if again := t.Add(lookAgain); again.Before(next) {
		return again
	}
	return next
}

func add[A river.JobArgs](c *Client, w river.Worker[A], attempts int, s schedule) {
	if c == nil {
		return
	}
	Add(c, w)
	var args A
	once := river.UniqueOpts{ByArgs: true, ByState: rivertype.JobStates()} // also if it failed for good
	c.regular[args.Kind()] = river.NewPeriodicJob(s, func() (river.JobArgs, *river.InsertOpts) {
		last, _ := s(time.Now().Add(time.Second)) // River asks a moment too early
		return planned{args.Kind(), last}, &river.InsertOpts{MaxAttempts: attempts, UniqueOpts: once}
	}, &river.PeriodicJobOpts{ID: args.Kind(), RunOnStart: true})
}

// planned are the arguments with which a regular job is saved. River saves no two
// jobs of a kind with the same ones.
type planned struct {
	kind string
	For  string `json:"plannedFor"`
}

func (p planned) Kind() string { return p.kind }

// PlannedDay returns the day for which a regular job was planned. That may be before
// day.Today(), if the job is made up for or repeated after midnight. For a job that
// was run by hand it is today.
func PlannedDay[A river.JobArgs](job *river.Job[A]) time.Time {
	var p planned
	if err := json.Unmarshal(job.EncodedArgs, &p); err != nil {
		return day.Today()
	}
	if d, err := time.Parse(time.DateOnly, p.For); err == nil { // of Daily
		return d
	}
	if begun, err := time.Parse(time.RFC3339Nano, p.For); err == nil { // of Every
		return day.Of(begun)
	}
	return day.Today()
}
