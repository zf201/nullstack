package day_test

import (
	"testing"
	"time"

	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/day"
	"example.com/app/internal/platform/testkit"
)

func TestParse(t *testing.T) {
	want := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	if got, err := day.Parse("dueOn", "2028-02-29"); got != want || err != nil {
		t.Errorf("Parse = %v, %v; want %v", got, err, want)
	}
	for _, s := range []string{"", "2027-02-29", "31. 1. 2027", "2027-1-31", "2027-01-31T00:00:00Z"} {
		_, err := day.Parse("dueOn", s)
		testkit.WantError(t, err, apperr.KindInvalid, "invalid", "dueOn")
	}
}

func TestOf(t *testing.T) {
	late := time.Date(2027, 1, 31, 23, 30, 0, 0, day.Zone())
	for at, want := range map[time.Time]string{late: "2027-01-31", late.Add(time.Hour): "2027-02-01"} {
		// In UTC and far east of here it is another day at one of these times.
		for _, zone := range []*time.Location{time.UTC, time.FixedZone("", 14*3600)} {
			if got := day.Of(at.In(zone)); got.Format(time.DateTime) != want+" 00:00:00" || got.Location() != time.UTC {
				t.Errorf("the day of %v = %v, want %s at midnight UTC", at, got, want)
			}
		}
	}
}

func TestDayThatMayBeMissing(t *testing.T) {
	if got, err := day.ParseOptional("dueOn", nil); got != nil || err != nil || day.FormatOptional(got) != nil {
		t.Errorf("a missing day = %v, %v; want it to stay missing", got, err)
	}
	got, err := day.ParseOptional("dueOn", new("2028-02-29"))
	if err != nil || *day.FormatOptional(got) != "2028-02-29" {
		t.Errorf("ParseOptional = %v, %v", got, err)
	}
	_, err = day.ParseOptional("dueOn", new(""))
	testkit.WantError(t, err, apperr.KindInvalid, "invalid", "dueOn")
}
