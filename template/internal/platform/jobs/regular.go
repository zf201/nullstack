package jobs

import (
	"fmt"
	"time"

	"github.com/riverqueue/river"

	"example.com/app/internal/platform/day"
	"example.com/app/internal/settings"
)

// A regular job is one that nobody saves. River saves it when its time comes, in
// one of the instances if several run. Each time gives one job: starting the app
// again gives no second one, and if no app ran at that time, the job is saved at
// the next start, once, however many times have passed. So it also runs at the
// first start of all.

// Every registers the worker of a job that runs once in each interval, such as
// each full hour. A failed attempt is not repeated, because the next run does the
// work. Like Add, it panics if the kind already has a worker, and it has to be
// called before Start.
func Every[A river.JobArgs](c *Client, interval time.Duration, w river.Worker[A]) {
	if interval < time.Second || interval >= settings.JobRetention {
		panic(fmt.Sprintf("a job cannot run every %v: use at least a second, and less than settings.JobRetention", interval))
	}
	add(c, w, 1, func(t time.Time) (last, next time.Time) {
		last = t.Truncate(interval)
		return last, last.Add(interval)
	})
}

// dailyAttempts are spread over about four hours: long enough for a mail server to
// come back, and over before the next day.
const dailyAttempts = 10

// Daily registers the worker of a job that runs each day at a time such as "07:00"
// in settings.TimeZone. A failed attempt is repeated, for about four hours. Apart
// from that it is as Every.
func Daily[A river.JobArgs](c *Client, at string, w river.Worker[A]) {
	clock, err := time.Parse("15:04", at)
	if err != nil {
		panic(fmt.Sprintf("a daily job cannot run at %q: use a time such as 07:00", at))
	}
	add(c, w, dailyAttempts, dailyAt(clock.Hour(), clock.Minute()))
}

func dailyAt(hour, minute int) schedule {
	return func(t time.Time) (last, next time.Time) {
		t = t.In(day.Zone())
		// By the calendar, as a day has 23 or 25 hours when the clocks change.
		on := func(days int) time.Time {
			return time.Date(t.Year(), t.Month(), t.Day()+days, hour, minute, 0, 0, t.Location())
		}
		if today := on(0); today.After(t) {
			return on(-1), today
		}
		return on(0), on(1)
	}
}

// schedule returns the last time for a job up to t, and the next one after it.
type schedule func(t time.Time) (last, next time.Time)

// Next makes it a river.PeriodicSchedule.
func (s schedule) Next(t time.Time) time.Time {
	_, next := s(t)
	return next
}

func add[A river.JobArgs](c *Client, w river.Worker[A], attempts int, s schedule) {
	if c == nil {
		return
	}
	Add(c, w)
	var args A
	c.regular[args.Kind()] = river.NewPeriodicJob(s, func() (river.JobArgs, *river.InsertOpts) {
		last, _ := s(time.Now().Add(time.Second)) // River asks a moment too early
		return planned{args.Kind(), last.UTC()}, &river.InsertOpts{MaxAttempts: attempts, UniqueOpts: river.UniqueOpts{ByArgs: true}}
	}, &river.PeriodicJobOpts{ID: args.Kind(), RunOnStart: true})
}

// planned are the arguments with which a regular job is saved. River saves no two
// jobs of a kind with the same ones.
type planned struct {
	kind string
	For  time.Time `json:"plannedFor"`
}

func (p planned) Kind() string { return p.kind }
