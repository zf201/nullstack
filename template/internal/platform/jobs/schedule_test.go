package jobs

import (
	"testing"
	"time"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	z, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return z
}

func TestDailyFollowsTheClockOnTheWall(t *testing.T) {
	ljubljana := zone(t, "Europe/Ljubljana")
	at := func(month time.Month, d, hour, minute int) time.Time {
		return time.Date(2027, month, d, hour, minute, 0, 0, ljubljana)
	}
	daily := dailyAt(7, 0, ljubljana)
	for _, c := range []struct {
		now  time.Time
		last string
		next time.Time
	}{
		{at(1, 1, 6, 59), "2026-12-31", at(1, 1, 7, 0)},
		{at(1, 10, 7, 0), "2027-01-10", at(1, 11, 7, 0)},
		{at(1, 10, 23, 59), "2027-01-10", at(1, 11, 7, 0)},
		{at(3, 27, 12, 0), "2027-03-27", at(3, 28, 7, 0)},   // the night has an hour less
		{at(10, 30, 12, 0), "2027-10-30", at(10, 31, 7, 0)}, // and one more
	} {
		for _, now := range []time.Time{c.now, c.now.UTC()} {
			if last, next := daily(now); last != c.last || !next.Equal(c.next) {
				t.Errorf("at %v: last %v, next %v; want %v and %v", now, last, next, c.last, c.next)
			}
		}
	}
}

// Some times do not exist on one day of the year, and come twice on another. In
// Santiago that is so at midnight.
func TestDailyRunsOnEachDayOfTheYear(t *testing.T) {
	for name, clock := range map[string]struct{ hour, minute int }{
		"Europe/Ljubljana": {2, 30}, "America/Santiago": {0, 30}, "Atlantic/Azores": {0, 0},
	} {
		z := zone(t, name)
		daily := dailyAt(clock.hour, clock.minute, z)
		t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, z)
		want := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		for range 365 {
			last, next := daily(t0)
			if last != want.Format(time.DateOnly) || !next.After(t0) {
				t.Fatalf("%s at %v: last %v, next %v; want last %v, and a later next", name, t0, last, next, want)
			}
			t0, want = next, want.AddDate(0, 0, 1)
		}
	}
}

func TestRegularJobIsSavedAgainSoon(t *testing.T) {
	yearly := schedule(func(t time.Time) (string, time.Time) { return "", t.AddDate(1, 0, 0) })
	soon := schedule(func(t time.Time) (string, time.Time) { return "", t.Add(time.Second) })
	now := time.Now().Add(time.Minute) // later than the clock during the test
	if got := yearly.Next(now); !got.Equal(now.Add(5 * time.Minute)) {
		t.Errorf("Next = %v, want 5 minutes after %v, in case saving the job failed", got, now)
	}
	if got := soon.Next(now); !got.Equal(now.Add(time.Second)) {
		t.Errorf("Next = %v, want the next time, a second after %v", got, now)
	}
	if got := soon.Next(now.AddDate(0, 0, -3)); time.Until(got) < 0 {
		t.Errorf("Next = %v after three days of sleep, want one from now on", got)
	}
}
