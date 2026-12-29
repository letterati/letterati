package reminders

import (
	"testing"
	"time"

	"github.com/letterati/letterati/internal/db/dbq"
)

const minute = "2006-01-02 15:04"

func at(t *testing.T, s string) time.Time {
	t.Helper()
	out, err := time.Parse(minute, s)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Each step follows from when the one before was due, seen at now, which is
// that time unless it says otherwise.
func TestWhatRepeats(t *testing.T) {
	type step struct{ now, zone, want string }
	for _, c := range []struct {
		name, repeat, first, until, zone string
		steps                            []step
	}{
		{"every day", Daily, "2026-12-30 09:00", "", "Asia/Shanghai", []step{{want: "2026-12-31 09:00"}, {want: "2027-01-01 09:00"}}},
		{"to its last day", Daily, "2026-12-30 09:00", "2027-01-01 23:59", "Asia/Shanghai", []step{{want: "2026-12-31 09:00"}, {want: "2027-01-01 09:00"}, {}}},
		{"over the weekend", Weekdays, "2026-12-24 08:00", "", "Europe/Berlin", []step{{want: "2026-12-25 08:00"}, {want: "2026-12-28 08:00"}}},
		{"no weekday is left", Weekdays, "2026-12-25 08:00", "2026-12-27 23:59", "Europe/Berlin", []step{{}}},
		{"every week", Weekly, "2026-12-28 20:30", "", "America/New_York", []step{{want: "2027-01-04 20:30"}, {want: "2027-01-11 20:30"}}},
		// The last day of a month without a 31st, and the 31st again after it.
		{"the 31st", Monthly, "2027-01-31 10:00", "", "UTC", []step{{want: "2027-02-28 10:00"}, {want: "2027-03-31 10:00"}, {want: "2027-04-30 10:00"}}},
		{"the 31st in a leap year", Monthly, "2027-12-31 10:00", "", "UTC", []step{{want: "2028-01-31 10:00"}, {want: "2028-02-29 10:00"}}},
		// Berlin puts its clocks forward on 28 March 2027 at 2:00, and back
		// on 31 October at 3:00.
		{"a time that is left out", Daily, "2027-03-27 02:30", "", "Europe/Berlin", []step{{want: "2027-03-28 03:30"}, {want: "2027-03-29 02:30"}}},
		{"a time that comes twice", Daily, "2027-10-30 02:30", "", "Europe/Berlin", []step{{want: "2027-10-31 02:30"}, {want: "2027-11-01 02:30"}}},
		{"the same clock in summer", Weekly, "2027-03-22 09:00", "", "Europe/Berlin", []step{{want: "2027-03-29 09:00"}}},
		{"every other day in summer", "2d", "2027-03-27 09:00", "", "Europe/Berlin", []step{{want: "2027-03-29 09:00"}}},
		// An interval counts from its first time, however late the agent is told.
		{"every hour", "1h", "2026-12-30 09:00", "", "Asia/Shanghai", []step{{now: "2026-12-30 01:00", want: "2026-12-30 10:00"}, {now: "2026-12-30 02:07", want: "2026-12-30 11:00"}, {want: "2026-12-30 12:00"}}},
		{"every hour, missed", "1h", "2026-12-30 09:00", "", "UTC", []step{{now: "2026-12-31 11:30", want: "2026-12-31 12:00"}}},
		{"every hour over a change of clocks", "1h", "2027-03-28 01:00", "", "Europe/Berlin", []step{{want: "2027-03-28 03:00"}}},
		{"every hour to its last minute", "1h", "2026-12-30 16:00", "2026-12-30 18:00", "Asia/Shanghai", []step{{want: "2026-12-30 17:00"}, {want: "2026-12-30 18:00"}, {}}},
		// The core was away: what was missed is not made up for.
		{"from now on", Daily, "2026-12-01 09:00", "", "UTC", []step{{now: "2026-12-20 09:01", want: "2026-12-21 09:00"}}},
		{"later the same day", Daily, "2026-12-01 09:00", "", "UTC", []step{{now: "2026-12-20 08:00", want: "2026-12-20 09:00"}}},
		{"over meanwhile", Weekly, "2026-12-01 09:00", "2026-12-15 23:59", "UTC", []step{{now: "2026-12-20 09:01"}}},
		{"a month later", Monthly, "2026-08-31 09:00", "", "UTC", []step{{now: "2026-11-30 08:00", want: "2026-11-30 09:00"}}},
		// The user moves: the next comes at the same clock there.
		{"to the west", Daily, "2026-12-24 09:00", "", "Asia/Shanghai", []step{{zone: "America/New_York", want: "2026-12-24 09:00"}, {zone: "America/New_York", want: "2026-12-25 09:00"}}},
		{"to the east", Daily, "2026-12-24 09:00", "", "America/New_York", []step{{zone: "Asia/Shanghai", want: "2026-12-25 09:00"}}},
		{"to the west, once a week", Weekly, "2026-12-24 09:00", "", "Asia/Shanghai", []step{{zone: "America/New_York", want: "2026-12-31 09:00"}}},
		{"to the west, once a month", Monthly, "2026-12-24 09:00", "", "Pacific/Kiritimati", []step{{zone: "Pacific/Pago_Pago", want: "2027-01-24 09:00"}}},
		{"to the west, every other day", "2d", "2026-12-24 09:00", "", "Asia/Shanghai", []step{{zone: "America/New_York", want: "2026-12-26 09:00"}}},
		{"to the east, once a week", Weekly, "2026-12-24 09:00", "", "Pacific/Pago_Pago", []step{{zone: "Pacific/Kiritimati", want: "2026-12-31 09:00"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			first := at(t, c.first)
			r := dbq.Reminder{Repeat: c.repeat, FirstAt: first, DueAt: moment(first, first, Place(c.zone))}
			if c.until != "" {
				until := at(t, c.until)
				r.Until = &until
			}
			for i, s := range c.steps {
				now, zone := r.DueAt, Place(c.zone)
				if s.zone != "" {
					zone = Place(s.zone)
				}
				if s.now != "" {
					now = at(t, s.now)
				}
				next, ok := follow(r, now, zone)
				if s.want == "" {
					if ok {
						t.Errorf("%d: it comes again at %s", i, next)
					}
					return
				}
				if got := next.In(zone).Format(minute); !ok || got != s.want || !next.After(now) {
					t.Fatalf("%d: next at %s, not %s", i, got, s.want)
				}
				r.DueAt = next
			}
		})
	}
}

func TestATimeThatComesTwiceIsTheFirst(t *testing.T) {
	day := at(t, "2027-10-31 02:30")
	if got := moment(day, day, Place("Europe/Berlin")).UTC().Format(minute); got != "2027-10-31 00:30" {
		t.Errorf("it is at %s", got)
	}
}

func TestTheTimeAnAgentWrites(t *testing.T) {
	berlin := Place("Europe/Berlin")
	now := time.Date(2027, 3, 26, 9, 15, 30, 0, berlin)
	for s, want := range map[string]string{
		"2027-03-26 18:00": "2027-03-26 18:00", "2027-03-26T18:00": "2027-03-26 18:00", "2027-03-26 18:00:30": "2027-03-26 18:00", "18:00": "2027-03-26 18:00", "09:15": "2027-03-27 09:15",
		"+20m": "2027-03-26 09:35", "+3h": "2027-03-26 12:15", "+3d": "2027-03-29 09:15",
		"+72h": "2027-03-29 10:15", // an hour of it was left out
	} {
		if got, err := when(s, now); err != nil || got.In(berlin).Format(minute) != want {
			t.Errorf("%s is %s %v, not %s", s, got, err, want)
		}
	}
	for _, s := range []string{"", "tomorrow", "daily 18:00", "2027-03-26", "2027-02-30 09:00", "+", "+1w", "-5m", "20m", "+123456m", "2027-03-26 18:00+08:00"} {
		if got, err := when(s, now); err == nil {
			t.Errorf("%q is %s", s, got)
		}
	}
}
