// Package notation is how an agent is told of what it may have to copy, compare or give
// back in a call: the ids of things, times, zones and lengths of time. All of it is written
// the same in every language, and what an agent gives back is read here, too. Whatever else
// it is told is in words, in internal/prompt.
package notation

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The kinds of things that have an id. An id is written with its kind before it, as in
// file_7, so that it says by itself what it is of and in which parameter it goes: that is
// called the same.
const (
	Message  = "message"
	File     = "file"
	Reminder = "reminder"
	Listener = "listener"
	Await    = "await" // what agents had before there were listeners
	Process  = "process"
	Room     = "room"
	Turn     = "turn"
	Secret   = "secret" // something that the user is asked to enter
)

// ids is what comes after the kind.
var ids = map[string]*regexp.Regexp{
	Message: number, File: number, Reminder: number, Listener: number, Await: number, Secret: number,
	Process: regexp.MustCompile(`^[a-z0-9]{8}$`),
	Room:    part, Turn: part,
}

var (
	number = regexp.MustCompile(`^[0-9]+$`)
	part   = regexp.MustCompile(`^[0-9a-f]{8}[0-9a-f-]*$`) // as much of a UUID as an agent is told, or more
)

// fields are the parameters of tools that take an id, with the kind it has to be of. In
// place an agent may also write a name or a word.
var fields = map[string]string{
	Message: Message, File: File, Process: Process, Room: Room, Turn: Turn,
	"place": Room,
}

// Takes reports whether a parameter takes an id.
func Takes(field string) bool { return fields[field] != "" }

// ID writes an id with its kind, unless it has that already.
func ID(kind, id string) string {
	if strings.HasPrefix(id, kind+"_") {
		return id
	}
	return kind + "_" + id
}

// split is an id without its kind. It has none when it was written before there were any,
// as in what an agent wrote down for itself, and when it is no id at all.
func split(s string) (kind, id string) {
	s = strings.TrimSpace(s)
	kind, id, found := strings.Cut(strings.ToLower(s), "_")
	if like := ids[kind]; !found || like == nil || !like.MatchString(id) {
		return "", s
	}
	return kind, id
}

// Mistaken is an id of one kind where one of another kind belongs.
type Mistaken struct{ Field, Kind, Given string }

// Mistake looks for one among the arguments of a call. Without the kind, a reminder with
// the number of a file would be taken for the file.
func Mistake(args json.RawMessage) (Mistaken, bool) {
	var given map[string]json.RawMessage
	if json.Unmarshal(args, &given) != nil {
		return Mistaken{}, false
	}
	var first Mistaken
	for field, want := range fields {
		var s string
		if json.Unmarshal(given[field], &s) != nil {
			continue
		}
		if kind, _ := split(s); kind != "" && kind != want && (first.Field == "" || cmp.Less(field, first.Field)) {
			first = Mistaken{Field: field, Kind: want, Given: strings.TrimSpace(s)}
		}
	}
	return first, first.Field != ""
}

// ReadWake reads the id of something that is to wake an agent, a reminder, a listener or a
// secret that it waits for. It needs its kind, for all are counted from 1.
func ReadWake(s string) (kind string, number int32, ok bool) {
	kind, id := split(s)
	if kind != Reminder && kind != Listener && kind != Secret {
		return "", 0, false
	}
	n, err := strconv.ParseInt(id, 10, 32)
	return kind, int32(n), err == nil
}

// ReadMessage reads the id of a message, also as it was written before: 4821 or #4821.
func ReadMessage(s string) (int64, bool) {
	kind, id := split(s)
	if kind != "" && kind != Message {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, "#"), 10, 64)
	return n, err == nil && n >= 0
}

// ReadFile reads the id of a file, also as it was written before: 7.
func ReadFile(s string) (int64, bool) {
	kind, id := split(s)
	if kind != "" && kind != File {
		return 0, false
	}
	n, err := strconv.ParseInt(id, 10, 64)
	return n, err == nil && n >= 0
}

// ReadRoom reads the id of a conversation where something else may stand as well, and which
// so needs its kind.
func ReadRoom(s string) (string, bool) {
	kind, id := split(s)
	return id, kind == Room
}

// IsID reports whether something is an id with its kind.
func IsID(s string) bool {
	kind, _ := split(s)
	return kind != ""
}

// Number is an id that is a number, as an argument of a call: with its kind or without,
// and as a number, too. Mistake says whether the kind is the right one.
type Number int64

// UnmarshalJSON reads one; null leaves it as it is.
func (n *Number) UnmarshalJSON(raw []byte) error {
	text := string(raw)
	if text == "null" {
		return nil
	}
	if raw[0] == '"' {
		if err := json.Unmarshal(raw, &text); err != nil {
			return err
		}
		if strings.TrimSpace(text) == "" {
			return nil // as good as null
		}
		_, text = split(text)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(text, "#"), 10, 32)
	if err != nil {
		return fmt.Errorf("no id: %w", err)
	}
	*n = Number(id)
	return nil
}

// Text is an id that is none, likewise, or what else the parameter takes.
type Text string

// UnmarshalJSON reads one; null leaves it as it is.
func (t *Text) UnmarshalJSON(raw []byte) error {
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if s != nil {
		_, id := split(*s)
		*t = Text(id)
	}
	return nil
}

// Time writes a time by the clock in zone. The weekday is what an agent plans by and is bad
// at working out, and it checks the date.
func Time(at time.Time, zone *time.Location) string {
	return at.In(zone).Format("2006-01-02 Mon 15:04")
}

// ErrTime means that something is no time that can be read.
var ErrTime = errors.New("not a time")

// WeekdayError means that a date is not on the weekday that was written with it: one of
// the two is not what was meant.
type WeekdayError struct {
	Date      string
	Is, Wrote time.Weekday
}

func (e *WeekdayError) Error() string { return e.Date + " is a " + e.Is.String() }

// Days are the weekday that it is on and the one that was written, as they are in a time.
func (e *WeekdayError) Days() (is, wrote string) { return e.Is.String()[:3], e.Wrote.String()[:3] }

var written = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})(?:\s+(\p{L}+))?(?:[\sT]+(\d{2}:\d{2})(?::\d{2}(?:\.\d+)?)?)?$`)

// weekdays are the names a weekday was ever written by, in what an agent was told or wrote.
var weekdays = func() map[string]time.Weekday {
	out := map[string]time.Weekday{"周天": time.Sunday, "星期天": time.Sunday}
	for i, zh := range []string{"日", "一", "二", "三", "四", "五", "六"} {
		d := time.Weekday(i)
		name := strings.ToLower(d.String())
		out[name], out[name[:3]], out["周"+zh], out["星期"+zh] = d, d, d, d
	}
	return out
}()

// ReadTime reads a date and what a clock shows on it, as Time writes them, and also without
// the weekday. Both are given in UTC, since what they mean in a zone is for the caller to
// say; clock is false when there is only a date.
func ReadTime(s string) (at time.Time, clock bool, err error) {
	m := written.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return time.Time{}, false, ErrTime
	}
	if clock = m[3] != ""; !clock {
		m[3] = "00:00"
	}
	if at, err = time.Parse("2006-01-02 15:04", m[1]+" "+m[3]); err != nil {
		return time.Time{}, false, ErrTime
	}
	if m[2] != "" {
		day, known := weekdays[strings.ToLower(m[2])]
		if !known {
			return time.Time{}, false, ErrTime
		}
		if at.Weekday() != day {
			return time.Time{}, false, &WeekdayError{Date: m[1], Is: at.Weekday(), Wrote: day}
		}
	}
	return at, clock, nil
}

var zoned = regexp.MustCompile(`^(\+\d+[a-z]|\d{4}-\d{2}-\d{2}(?:\s+\p{L}+)?[\sT]+\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?)\s*((?:[^\s\d:.]|\.\D).*)$`)

// CutZone splits a time from the zone that may be written after it, as in 2027-01-18 Mon
// 09:00 Asia/Tokyo. What an agent is told has some in brackets, so that is read, too, and so
// is what a program makes of a time, as in 2027-01-18T01:00:00.000Z.
func CutZone(s string) (at, zone string) {
	s = strings.TrimSpace(s)
	m := zoned.FindStringSubmatch(s)
	if m == nil {
		return s, ""
	}
	return m[1], strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(m[2], "("), ")"))
}

var offset = regexp.MustCompile(`^(?:UTC|GMT)?([+-])(\d{2}):?(\d{2})$`)

// Zone finds a time zone by its IANA name, or by how far it is from UTC, as in +09:00 or Z. The
// name says what the clock shows there on any day, and the latter only what it shows on one.
func Zone(s string) (zone *time.Location, fixed bool, err error) {
	if s = strings.TrimSpace(s); s == "Z" {
		s = "+00:00"
	}
	m := offset.FindStringSubmatch(s)
	if m == nil {
		zone, err = time.LoadLocation(s)
		if err != nil || zone == time.Local {
			return nil, false, fmt.Errorf("no time zone %q", s)
		}
		return zone, false, nil
	}
	hours, _ := strconv.Atoi(m[2])
	minutes, _ := strconv.Atoi(m[3])
	if hours > 14 || minutes > 59 {
		return nil, false, fmt.Errorf("no time zone %q", s)
	}
	seconds := (hours*60 + minutes) * 60
	if m[1] == "-" {
		seconds = -seconds
	}
	return time.FixedZone(m[1]+m[2]+":"+m[3], seconds), true, nil
}

var length = regexp.MustCompile(`^(?:(\d{1,5})d)?(?:(\d{1,5})h)?(?:(\d{1,5})m)?(?:(\d{1,5})s)?$`)

// ReadLength reads how long something is, as Length writes it: 30s, 15m, 2h5m or 3d.
func ReadLength(s string) (time.Duration, bool) {
	m := length.FindStringSubmatch(strings.ToLower(strings.TrimSpace(s)))
	if m == nil || m[0] == "" {
		return 0, false
	}
	var out time.Duration
	for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second} {
		n, _ := strconv.Atoi(m[i+1]) // digits, or nothing
		out += time.Duration(n) * unit
	}
	return out, true
}

// Length writes how long something is or lasts, by the two largest units it has: 3.4s,
// 1m1s, 2h5m or 3d.
func Length(d time.Duration) string {
	if d < time.Minute {
		if d = d.Round(100 * time.Millisecond); d < time.Minute {
			return d.String()
		}
	}
	type unit struct {
		of   time.Duration
		name string
	}
	units := []unit{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}}
	for i, u := range units[:3] {
		small := units[i+1]
		whole := d.Round(small.of)
		if whole < u.of {
			continue
		}
		out := strconv.FormatInt(int64(whole/u.of), 10) + u.name
		if rest := whole % u.of / small.of; rest > 0 {
			out += strconv.FormatInt(int64(rest), 10) + small.name
		}
		return out
	}
	return "1m"
}
