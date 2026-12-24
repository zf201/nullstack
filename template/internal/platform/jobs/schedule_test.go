package jobs

import (
	"testing"
	"time"

	"example.com/app/internal/platform/day"
)

func TestDailyFollowsTheClockOnTheWall(t *testing.T) {
	zone := day.Zone()
	at := func(month time.Month, d, hour, minute int) time.Time {
		return time.Date(2027, month, d, hour, minute, 0, 0, zone)
	}
	daily := dailyAt(7, 0)
	for _, c := range []struct{ now, last, next time.Time }{
		{at(1, 10, 6, 59), at(1, 9, 7, 0), at(1, 10, 7, 0)},
		{at(1, 10, 7, 0), at(1, 10, 7, 0), at(1, 11, 7, 0)},
		{at(1, 10, 23, 59), at(1, 10, 7, 0), at(1, 11, 7, 0)},
		{at(3, 27, 12, 0), at(3, 27, 7, 0), at(3, 28, 7, 0)},    // the night has an hour less
		{at(10, 30, 12, 0), at(10, 30, 7, 0), at(10, 31, 7, 0)}, // and one more
	} {
		for _, now := range []time.Time{c.now, c.now.UTC()} {
			if last, next := daily(now); !last.Equal(c.last) || !next.Equal(c.next) {
				t.Errorf("at %v: last %v, next %v; want %v and %v", now, last, next, c.last, c.next)
			}
		}
	}
	if _, next := daily(at(3, 27, 12, 0)); next.Sub(at(3, 27, 7, 0)) != 23*time.Hour {
		t.Errorf("the day in March on which the clocks change has %v, want 23 hours", next.Sub(at(3, 27, 7, 0)))
	}
}

// 02:30 does not exist on one day of the year, and comes twice on another.
func TestDailyAtAnHourThatChanges(t *testing.T) {
	daily := dailyAt(2, 30)
	runs := 0
	for at := time.Date(2027, 1, 1, 12, 0, 0, 0, day.Zone()); at.Year() == 2027; runs++ {
		last, next := daily(at)
		if !next.After(at) || last.After(at) {
			t.Fatalf("at %v: last %v, next %v", at, last, next)
		}
		if again, _ := daily(next); !again.Equal(next) {
			t.Fatalf("at %v the last one is %v, want the same time", next, again)
		}
		at = next
	}
	if runs != 365 {
		t.Errorf("%d runs from January 1 to the next, want 365", runs)
	}
}
