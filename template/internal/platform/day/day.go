// Package day handles calendar days, such as the one on which an invoice is due. A
// day is a time.Time at midnight UTC, as a date from Postgres is. Print it with
// Format(time.DateOnly), which gives 2027-01-31.
package day

import (
	"sync"
	"time"
	_ "time/tzdata" // for servers without a list of time zones

	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/settings"
)

// Parse reads the day in a field of the input. Its tag in the API is format:"date".
func Parse(field, s string) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return d, apperr.Invalid(field, "must be a day, such as 2027-01-31")
	}
	return d, nil
}

// ParseOptional is Parse for a day that may be missing, which is null in the API and
// in the table.
func ParseOptional(field string, s *string) (*time.Time, error) {
	if s == nil {
		return nil, nil
	}
	d, err := Parse(field, *s)
	return &d, err
}

// FormatOptional prints a day that may be missing for the API.
func FormatOptional(d *time.Time) *string {
	if d == nil {
		return nil
	}
	return new(d.Format(time.DateOnly))
}

// Today returns the day it is now in settings.TimeZone. The server may be in
// another zone, where it is still yesterday.
func Today() time.Time {
	return Of(time.Now())
}

// Of returns the day of a moment, such as when a customer was created, in
// settings.TimeZone.
func Of(t time.Time) time.Time {
	year, month, d := t.In(Zone()).Date()
	return time.Date(year, month, d, 0, 0, 0, 0, time.UTC)
}

// Zone returns the settings.TimeZone. It panics if there is no such zone.
var Zone = sync.OnceValue(func() *time.Location {
	zone, err := time.LoadLocation(settings.TimeZone)
	if err != nil {
		panic("settings.TimeZone: " + err.Error())
	}
	return zone
})
