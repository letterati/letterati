package notation_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/notation"
)

// What an agent wrote down before ids had a kind still has to lead to the same thing, and
// an id of another kind never to something else that happens to have the same number.
func TestIDsAreReadBack(t *testing.T) {
	for raw, want := range map[string]notation.Number{`"file_7"`: 7, `"7"`: 7, `7`: 7, `"#7"`: 7, `" File_7 "`: 7, `null`: 0, `""`: 0} {
		var got notation.Number
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got != want {
			t.Errorf("%s: %d, %v", raw, got, err)
		}
	}
	for _, raw := range []string{`"seven"`, `"file_seven"`, `7.5`, `99999999999`} {
		var got notation.Number
		if json.Unmarshal([]byte(raw), &got) == nil {
			t.Errorf("%s was read as %d", raw, got)
		}
	}
	for raw, want := range map[string]notation.Text{`"room_0123abcd"`: "0123abcd", `"0123abcd"`: "0123abcd", `"main"`: "main", `"room_mates"`: "room_mates", `null`: ""} {
		var got notation.Text
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got != want {
			t.Errorf("%s: %q, %v", raw, got, err)
		}
	}
	for given, want := range map[string]int64{"message_4821": 4821, "4821": 4821, "#4821": 4821, "file_7": -1, "four": -1, "-4": -1, "": -1} {
		if got, ok := notation.ReadMessage(given); ok != (want >= 0) || ok && got != want {
			t.Errorf("%q: %d, %v", given, got, ok)
		}
	}
	if m, is := notation.Mistake(json.RawMessage(`{"message":"file_7"}`)); !is || m.Kind != notation.Message {
		t.Errorf("a file for a message: %+v", m)
	}
	if m, is := notation.Mistake(json.RawMessage(`{"file":"reminder_2","text":"room_0123abcd"}`)); !is || m != (notation.Mistaken{Field: "file", Kind: "file", Given: "reminder_2"}) {
		t.Errorf("a reminder for a file: %+v", m)
	}
	for _, args := range []string{`{"file":"file_7"}`, `{"file":7}`, `{"place":"room_0123abcd"}`, `{"about":"turn_based"}`, `{"room":null}`, `[]`, ``} {
		if m, is := notation.Mistake(json.RawMessage(args)); is {
			t.Errorf("%s: %+v", args, m)
		}
	}
}

func TestTimesAreReadBack(t *testing.T) {
	at := time.Date(2027, 1, 18, 9, 0, 0, 0, time.UTC)
	for _, s := range []string{notation.Time(at, time.UTC), "2027-01-18 09:00", "2027-01-18T09:00", "2027-01-18 09:00:00", "2027-01-18T09:00:00.000", "2027-01-18 周一 09:00", "2027-01-18 monday 09:00"} {
		if got, clock, err := notation.ReadTime(s); err != nil || !clock || !got.Equal(at) {
			t.Errorf("%s: %v, %v, %v", s, got, clock, err)
		}
	}
	if _, clock, err := notation.ReadTime("2027-01-18 Mon"); clock || err != nil {
		t.Errorf("a date alone: %v, %v", clock, err)
	}
	_, _, err := notation.ReadTime("2027-01-18 Tue 09:00")
	if wrong, ok := errors.AsType[*notation.WeekdayError](err); !ok || wrong.Is != time.Monday || wrong.Wrote != time.Tuesday {
		t.Errorf("another weekday: %v", err)
	}
	for _, s := range []string{"", "tomorrow", "2027-02-30 09:00", "2027-01-18 Mun 09:00", "2027-01-18 25:00"} {
		if got, _, err := notation.ReadTime(s); !errors.Is(err, notation.ErrTime) {
			t.Errorf("%s: %v, %v", s, got, err)
		}
	}
}

func TestZones(t *testing.T) {
	for s, want := range map[string]int{"Asia/Tokyo": 9 * 3600, "+09:00": 9 * 3600, "-0330": -(3*3600 + 1800), "UTC": 0, "Z": 0} {
		zone, _, err := notation.Zone(s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if _, got := time.Unix(0, 0).In(zone).Zone(); got != want {
			t.Errorf("%s: %d", s, got)
		}
	}
	for _, s := range []string{"Local", "Mars/Base", "+25:00", "+9"} {
		if _, _, err := notation.Zone(s); err == nil {
			t.Errorf("%s is a zone", s)
		}
	}
}

func TestLengths(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0s", 3400 * time.Millisecond: "3.4s", 59990 * time.Millisecond: "1m", 61 * time.Second: "1m1s", time.Hour - time.Millisecond: "1h",
		125 * time.Minute: "2h5m", 72 * time.Hour: "3d", 76*time.Hour + 20*time.Minute: "3d4h", 24*time.Hour - time.Second: "1d",
	} {
		if got := notation.Length(d); got != want {
			t.Errorf("%v: %s, not %s", d, got, want)
		}
	}
}

func TestLengthsAreReadBack(t *testing.T) {
	for s, want := range map[string]time.Duration{"30s": 30 * time.Second, " 15M ": 15 * time.Minute, "2h5m": 125 * time.Minute, "3d": 72 * time.Hour, "0s": 0} {
		if got, ok := notation.ReadLength(s); !ok || got != want {
			t.Errorf("%s: %v, %v", s, got, ok)
		}
	}
	for _, s := range []string{"", "15", "-2h", "1.5h", "5m2h", "two hours", "999999d"} {
		if got, ok := notation.ReadLength(s); ok {
			t.Errorf("%s was read as %v", s, got)
		}
	}
}

func TestAZoneAfterATime(t *testing.T) {
	for s, want := range map[string][2]string{
		"2027-01-18 Mon 09:00 Asia/Tokyo": {"2027-01-18 Mon 09:00", "Asia/Tokyo"}, "2027-01-18 09:00 (Asia/Tokyo)": {"2027-01-18 09:00", "Asia/Tokyo"},
		"2027-01-18T09:00:00+09:00": {"2027-01-18T09:00:00", "+09:00"}, "2027-01-18T09:00:00.000Z": {"2027-01-18T09:00:00.000", "Z"}, "2027-01-18 Mon 09:00 -03:30": {"2027-01-18 Mon 09:00", "-03:30"},
		" 2027-01-18 Mon 09:00 ": {"2027-01-18 Mon 09:00", ""}, "+20m": {"+20m", ""}, "at nine": {"at nine", ""},
	} {
		if at, zone := notation.CutZone(s); at != want[0] || zone != want[1] {
			t.Errorf("%q: %q and %q", s, at, zone)
		}
	}
}

// A reminder and a listener may have the same number, and without the kind neither is meant.
func TestWhatWakesIsReadByItsKind(t *testing.T) {
	for s, want := range map[string]int32{"reminder_2": 2, "listener_3": 3, "secret_7": 7, "await_3": 0, "2": 0, "#2": 0, "file_2": 0, "": 0, "reminder_99999999999": 0} {
		kind, got, ok := notation.ReadWake(s)
		if ok != (want > 0) || ok && (got != want || !strings.HasPrefix(s, kind)) {
			t.Errorf("%q: %s %d, %v", s, kind, got, ok)
		}
	}
}
