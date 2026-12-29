package reminders

import (
	"regexp"
	"strconv"
	"time"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/notation"
)

// The ways to repeat. Weekdays are Monday to Friday, wherever that is.
const (
	Daily    = "daily"
	Weekdays = "weekdays"
	Weekly   = "weekly"
	Monthly  = "monthly"
)

// elsewhere is the longest the same date and clock can be apart in two zones.
const elsewhere = 26 * time.Hour

// follow is when one that repeats comes after it was due at a time, by the clock
// in zone. However many times went by until now, it goes on from now. It
// reports false when that is past its last day.
func follow(r dbq.Reminder, now time.Time, zone *time.Location) (time.Time, bool) {
	after := now
	// The user may have moved to where the day it just came for is still ahead.
	// What comes every day comes there at its hour, but nothing that comes once
	// a week or a month comes twice for the same day.
	if past := r.DueAt.Add(elsewhere); (r.Repeat == Weekly || r.Repeat == Monthly) && past.After(after) {
		after = past
	}
	return next(r, after, zone)
}

// next is the first time after another at which one that repeats comes.
func next(r dbq.Reminder, after time.Time, zone *time.Location) (time.Time, bool) {
	first := day(r.FirstAt)
	today := day(after.In(zone))
	n := int(today.Sub(first).Hours() / 24)
	switch r.Repeat {
	case Weekly:
		n /= 7
	case Monthly:
		n = (today.Year()-first.Year())*12 + int(today.Month()-first.Month())
	}
	// One before the last can still be ahead, where a day was left out.
	for n = max(n-1, 0); ; n++ {
		date := nth(r.Repeat, first, n)
		if r.Until != nil && date.After(*r.Until) {
			return time.Time{}, false
		}
		if d := date.Weekday(); r.Repeat == Weekdays && (d == time.Saturday || d == time.Sunday) {
			continue
		}
		if at := moment(date, r.FirstAt, zone); at.After(after) {
			return at, true
		}
	}
}

// nth is a date of a repeat, the first being the 0th. A month without that day
// has its last day instead.
func nth(repeat string, first time.Time, n int) time.Time {
	switch repeat {
	case Weekly:
		return first.AddDate(0, 0, 7*n)
	case Monthly:
		month := time.Date(first.Year(), first.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
		last := month.AddDate(0, 1, -1).Day()
		return month.AddDate(0, 0, min(first.Day(), last)-1)
	}
	return first.AddDate(0, 0, n)
}

// day is the date a time has in its zone, as midnight in UTC, and wall its date
// and minute there: two of these can be compared and counted between.
func day(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func wall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
}

// moment is when the clock in zone shows that of clock on a date. Go promises
// nothing for the days on which clocks are changed: a time that comes twice is
// the first of the two, and one that is left out is as much later as the clock
// was put forward.
func moment(date, clock time.Time, zone *time.Location) time.Time {
	want := time.Date(date.Year(), date.Month(), date.Day(), clock.Hour(), clock.Minute(), 0, 0, time.UTC)
	by := func(near time.Time) time.Time {
		_, offset := near.In(zone).Zone()
		return want.Add(-time.Duration(offset) * time.Second)
	}
	before, after := by(want.AddDate(0, 0, -1)), by(want.AddDate(0, 0, 1))
	if !wall(before.In(zone)).Equal(want) && wall(after.In(zone)).Equal(want) {
		return after
	}
	return before
}

var fromNow = regexp.MustCompile(`^\+(\d{1,5})([mhd])$`)

// when reads the time an agent gave: a date and a clock in the zone of now, a clock alone, or
// how long from now. So many days from now is at the same clock.
func when(s string, now time.Time) (time.Time, error) {
	if m := fromNow.FindStringSubmatch(s); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return time.Time{}, notation.ErrTime
		}
		switch m[2] {
		case "m":
			return now.Add(time.Duration(n) * time.Minute), nil
		case "h":
			return now.Add(time.Duration(n) * time.Hour), nil
		}
		return moment(day(now).AddDate(0, 0, n), now, now.Location()), nil
	}
	// A clock alone is the next time that it shows this: what repeats is often given so.
	if t, err := time.Parse("15:04", s); err == nil {
		at := moment(day(now), t, now.Location())
		if !at.After(now) {
			at = moment(day(now).AddDate(0, 0, 1), t, now.Location())
		}
		return at, nil
	}
	t, clock, err := notation.ReadTime(s)
	if err != nil {
		return time.Time{}, err
	}
	if !clock {
		return time.Time{}, notation.ErrTime
	}
	return moment(t, t, now.Location()), nil
}
