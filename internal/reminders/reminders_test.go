package reminders_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/testpg"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// caller is what agents do about their reminders, each in its main
// conversation, with the user in Shanghai.
type caller struct {
	t    *testing.T
	pool *pgxpool.Pool
	who  map[string]reminders.Call
}

func newCaller(t *testing.T, names ...string) *caller {
	t.Helper()
	t.Parallel()
	c := &caller{t: t, pool: testpg.Pool(t), who: map[string]reminders.Call{}}
	if _, err := dbq.New(c.pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	store := agents.New(c.pool, clock.NewFake(start), &bell.Bell{})
	for _, name := range names {
		if err := store.Write(t.Context(), agents.First{Agent: uuid.New(), Letter: events.Letter{To: name, Text: "Hello.", Sign: "Kim"}, Language: "en"}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		c.who[a.Name] = reminders.Call{Agent: a.ID, Member: a.Member, Now: start, Zone: "Asia/Shanghai"}
	}
	return c
}

func (c *caller) does(what func(tx pgx.Tx) (reminders.Result, error)) reminders.Result {
	c.t.Helper()
	var res reminders.Result
	if err := pgx.BeginFunc(c.t.Context(), c.pool, func(tx pgx.Tx) (err error) {
		res, err = what(tx)
		return err
	}); err != nil {
		c.t.Fatal(err)
	}
	return res
}

func (c *caller) set(name string, n reminders.New) reminders.Result {
	c.t.Helper()
	return c.does(func(tx pgx.Tx) (reminders.Result, error) { return c.who[name].Set(c.t.Context(), tx, n) })
}

func (c *caller) list(name string) reminders.Result {
	c.t.Helper()
	return c.does(func(tx pgx.Tx) (reminders.Result, error) { return c.who[name].List(c.t.Context(), tx) })
}

func (c *caller) cancel(name string, number int32) reminders.Result {
	c.t.Helper()
	return c.does(func(tx pgx.Tx) (reminders.Result, error) { return c.who[name].Cancel(c.t.Context(), tx, number) })
}

func TestSetting(t *testing.T) {
	c := newCaller(t, "Ada")
	for _, s := range []struct {
		n         reminders.New
		say, want string // when it is due, in UTC
		zone      string // that it stays with
	}{
		{reminders.New{Time: "2026-12-24 09:00", Text: "Tea."}, "reminder_set", "2026-12-24 01:00", ""},
		{reminders.New{Time: "2026-12-24 09:00 Europe/Berlin", Text: "Tea."}, "reminder_set", "2026-12-24 08:00", "Europe/Berlin"},
		{reminders.New{Time: " +20m ", Text: "Tea.", Repeat: reminders.Daily, Until: "2026-12-31"}, "reminder_set", "2026-12-23 09:20", ""},
		// The first time already comes on a day the repeat has.
		{reminders.New{Time: "2026-12-26 09:00", Text: "Work.", Repeat: reminders.Weekdays}, "reminder_set", "2026-12-28 01:00", ""},
		{reminders.New{Time: "2036-12-23 16:59", Text: "Tea."}, "reminder_set", "2036-12-23 08:59", ""},

		{reminders.New{Time: "2026-12-23 17:00", Text: "Tea."}, "reminder_past", "", ""}, // now
		{reminders.New{Time: "2026-12-23 09:00", Text: "Tea.", Repeat: reminders.Daily}, "reminder_past", "", ""},
		{reminders.New{Time: "2026-12-23 17:30 Asia/Tokyo", Text: "Tea."}, "reminder_past", "", ""},
		{reminders.New{Time: "+0m", Text: "Tea."}, "reminder_past", "", ""},
		{reminders.New{Time: "2036-12-23 17:01", Text: "Tea."}, "reminder_far", "", ""},
		{reminders.New{Time: "+99999d", Text: "Tea."}, "reminder_far", "", ""},
		{reminders.New{Text: "Tea."}, "reminder_no_time", "", ""},
		{reminders.New{Time: "22:30", Text: "Bed.", Repeat: reminders.Daily}, "reminder_set", "2026-12-23 14:30", ""},
		{reminders.New{Time: "09:00", Text: "Tea."}, "reminder_set", "2026-12-24 01:00", ""},
		{reminders.New{Time: "daily 22:30", Text: "Bed.", Repeat: reminders.Daily}, "reminder_no_time", "", ""},
		{reminders.New{Time: "at nine", Text: "Tea."}, "reminder_no_time", "", ""},
		{reminders.New{Time: "+20m"}, "reminder_no_text", "", ""},
		{reminders.New{Time: "+20m", Text: strings.Repeat("茶", reminders.MaxText+1)}, "reminder_text_long", "", ""},
		{reminders.New{Time: "18:00", Text: "Look.", Repeat: "1h", Until: "2026-12-23 Wed 20:00"}, "reminder_set", "2026-12-23 10:00", ""},
		{reminders.New{Time: "18:00", Text: "Look.", Repeat: "15m"}, "reminder_set", "2026-12-23 10:00", ""},
		{reminders.New{Time: "18:00", Text: "Look.", Repeat: "59s"}, "reminder_often", "", ""},
		{reminders.New{Time: "18:00", Text: "Look.", Repeat: "0h"}, "reminder_often", "", ""},
		{reminders.New{Time: "18:00", Text: "Look.", Repeat: "1h", Until: "2026-12-23 17:30"}, "reminder_never", "", ""},
		{reminders.New{Time: "+20m", Text: "Tea.", Repeat: "yearly"}, "reminder_no_repeat", "", ""},
		{reminders.New{Time: "+20m", Text: "Tea.", Until: "2026-12-31"}, "reminder_until_alone", "", ""},
		{reminders.New{Time: "+20m", Text: "Tea.", Repeat: reminders.Daily, Until: "reminders.New Year"}, "reminder_no_until", "", ""},
		{reminders.New{Time: "+20m", Text: "Tea.", Repeat: reminders.Daily, Until: "2026-12-22"}, "reminder_never", "", ""},
		{reminders.New{Time: "2026-12-26 09:00", Text: "Work.", Repeat: reminders.Weekdays, Until: "2026-12-27"}, "reminder_never", "", ""},
		{reminders.New{Time: "+20m Shanghai", Text: "Tea."}, "reminder_no_zone", "", ""},
		{reminders.New{Time: "+20m Local", Text: "Tea."}, "reminder_no_zone", "", ""},
		{reminders.New{Time: "+20m ../../etc/passwd", Text: "Tea."}, "reminder_no_zone", "", ""},
		// How far a place is from UTC may change, and what repeats would then come at another hour.
		{reminders.New{Time: "+20m +09:00", Text: "Tea.", Repeat: reminders.Daily}, "reminder_zone_fixed", "", ""},
		{reminders.New{Time: "2026-12-24 Fri 09:00", Text: "Tea."}, "reminder_weekday", "", ""},
		{reminders.New{Time: "+20m", Text: "Tea.", Repeat: reminders.Daily, Until: "2026-12-31 Fri"}, "reminder_weekday", "", ""},
	} {
		before := len(c.list("Ada").Listed)
		res := c.set("Ada", s.n)
		if res.Say != s.say || res.Refused != (s.want == "") {
			t.Errorf("%+v: %s, refused %v", s.n, res.Say, res.Refused)
			continue
		}
		after := c.list("Ada").Listed
		if s.want == "" {
			if len(after) != before {
				t.Errorf("%+v is refused and there", s.n)
			}
			continue
		}
		i := slices.IndexFunc(after, func(r reminders.Reminder) bool { return r.Number == res.One.Number })
		if i < 0 || !after[i].Due.Equal(res.One.Due) || after[i].Due.UTC().Format("2006-01-02 15:04") != s.want || after[i].Zone != s.zone || res.Others != before {
			t.Errorf("%+v: %+v", s.n, res)
		}
	}
	res := c.set("Ada", reminders.New{Time: "2026-12-24 Thu 09:00 +09:00", Text: "Tea."})
	if want := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC); res.Say != "reminder_set" || !res.One.Due.Equal(want) || res.One.Zone != "+09:00" {
		t.Errorf("by how far it is from UTC: %+v", res)
	}
}

// What comes every few minutes ends by itself, whatever was asked for: each time costs money.
func TestShortIntervalsEnd(t *testing.T) {
	c := newCaller(t, "Ada")
	for _, s := range []struct{ repeat, until, want string }{
		{"5m", "", "2026-12-24 Thu 03:55"},
		{"5m", "2027-12-23", "2026-12-24 Thu 03:55"},
		{"5m", "2026-12-23 20:00", "2026-12-23 Wed 20:00"},
		{"14m", "", "2026-12-24 Thu 21:46"},
		{"15m", "", ""},
	} {
		if res := c.set("Ada", reminders.New{Time: "18:00", Text: "Look.", Repeat: s.repeat, Until: s.until}); res.Say != "reminder_set" || res.One.Until != s.want {
			t.Errorf("every %s until %q: %s, until %q", s.repeat, s.until, res.Say, res.One.Until)
		}
	}
}

func TestEachHasItsOwn(t *testing.T) {
	c := newCaller(t, "Ada", "Bea")
	if res := c.list("Ada"); res.Say != "reminder_none" {
		t.Errorf("at first %+v", res)
	}
	for i := range 3 {
		if res := c.set("Ada", reminders.New{Time: fmt.Sprintf("+%dh", 3-i), Text: "Ada's."}); res.One.Number != int32(i+1) { //nolint:gosec // three
			t.Errorf("number %d is %d", i+1, res.One.Number)
		}
	}
	if res := c.set("Bea", reminders.New{Time: "+1h", Text: "Bea's."}); res.One.Number != 1 || res.Others != 0 {
		t.Errorf("Bea's first is %+v", res)
	}
	if res := c.cancel("Bea", 2); res.Say != "reminder_unknown" || !res.Refused {
		t.Errorf("Bea cancels Ada's: %+v", res)
	}
	if res := c.cancel("Ada", 3); res.Say != "reminder_cancelled" || res.Refused || res.One.Text != "Ada's." {
		t.Errorf("cancelled %+v", res)
	}
	if res := c.cancel("Ada", 3); res.Say != "reminder_over" || !res.Refused {
		t.Errorf("cancelled twice %+v", res)
	}
	if res := c.set("Ada", reminders.New{Time: "+1h", Text: "Ada's."}); res.One.Number != 4 {
		t.Errorf("a number is given twice: %d", res.One.Number)
	}
	var got []int32
	for _, r := range c.list("Ada").Listed { // the next one first
		got = append(got, r.Number)
	}
	if !slices.Equal(got, []int32{4, 2, 1}) {
		t.Errorf("Ada's are %v", got)
	}
	if list := c.list("Bea").Listed; len(list) != 1 || list[0].Text != "Bea's." {
		t.Errorf("Bea's are %+v", list)
	}
}

func TestHowManyThereMayBe(t *testing.T) {
	c := newCaller(t, "Ada", "Bea")
	long := strings.Repeat("so on ", 60)
	for range reminders.MaxPending {
		if res := c.set("Ada", reminders.New{Time: "+1h", Text: long}); res.Refused {
			t.Fatal(res.Say)
		}
	}
	if res := c.set("Ada", reminders.New{Time: "+1h", Text: "One more."}); res.Say != "reminder_full" || !res.Refused {
		t.Errorf("one more is %+v", res)
	}
	if res := c.set("Bea", reminders.New{Time: "+1h", Text: "Hers."}); res.Refused {
		t.Errorf("Bea is told %s", res.Say)
	}
	res := c.list("Ada")
	if shown := len([]rune(res.Listed[0].Text)); !res.Cut || len(res.Listed) != reminders.MaxPending || shown > 100 {
		t.Errorf("%d are listed with %d characters each", len(res.Listed), shown)
	}
	c.cancel("Ada", 7)
	if res := c.set("Ada", reminders.New{Time: "+1h", Text: "One more."}); res.Refused {
		t.Errorf("after one is gone: %s", res.Say)
	}
}
