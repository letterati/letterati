package memory_test

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/timeline"
)

const shanghai = "Asia/Shanghai"

// day is a moment in Shanghai in December 2026.
func day(d, hour, minute int) time.Time {
	return time.Date(2026, 12, d, hour, minute, 0, 0, time.FixedZone("", 8*3600))
}

// heard brings an agent something the user said. seen says that its context
// shows it.
func (w *world) heard(a *agent, at time.Time, text string, seen bool) {
	w.t.Helper()
	w.gets(a, at, events.Message{Text: text}, seen)
}

func (w *world) gets(a *agent, at time.Time, m events.Message, seen bool) {
	w.t.Helper()
	w.n++
	w.write(a, func(tx pgx.Tx, t *timeline.Writer) error {
		id, _, err := events.Record(w.t.Context(), tx, events.New{
			RequestID: fmt.Sprint(w.n), Kind: events.KindMessage, Conversation: a.Conversation, Author: a.user, Payload: m, At: at, TZ: shanghai,
		})
		if err != nil {
			return err
		}
		if seen {
			_, err = t.Record(w.t.Context(), a.now, timeline.KindHeard, id, nil)
		} else {
			_, err = t.Append(w.t.Context(), a.now, timeline.KindHeard, id, nil)
		}
		return err
	})
}

func (w *world) hears(at time.Time, text string) { w.t.Helper(); w.heard(w.me, at, text, false) }

// says is what the agent says, the way it says it: with the result of its
// call right behind.
func (w *world) says(at time.Time, text string, seen bool) {
	w.t.Helper()
	w.n++
	ctx := w.t.Context()
	w.write(w.me, func(tx pgx.Tx, t *timeline.Writer) error {
		id, _, err := events.Record(ctx, tx, events.New{
			RequestID: fmt.Sprint(w.n), Kind: events.KindMessage, Conversation: w.me.Conversation, Author: w.me.Member, Payload: events.Message{Text: text}, At: at,
		})
		if err != nil {
			return err
		}
		if _, err := t.Append(ctx, w.me.now, timeline.KindSaid, id, nil); err != nil {
			return err
		}
		if seen {
			_, err = t.Record(ctx, w.me.now, timeline.KindResult, 0, timeline.Result{Text: "peanuts"})
		} else {
			_, err = t.Append(ctx, w.me.now, timeline.KindResult, 0, timeline.Result{Text: "peanuts"})
		}
		return err
	})
}

func (w *world) search(words, from, to string) memory.Result {
	w.t.Helper()
	return w.searchIn(shanghai, words, from, to)
}

func (w *world) searchIn(zone, words, from, to string) memory.Result {
	w.t.Helper()
	res, err := memory.Search{Agent: w.me.ID, Context: w.me.now, Words: words, From: from, To: to, Zone: zone}.Past(w.t.Context(), w.pool)
	if err != nil {
		w.t.Fatal(err)
	}
	if n := utf8.RuneCountInString(told(res)); n > 6500 {
		w.t.Errorf("a result of %d characters", n)
	}
	return res
}

func told(r memory.Result) string {
	return prompt.Voice{Language: "en", Name: "Ferney", User: "Kim"}.Memory(r)
}

// letter is the first there is to find, of every agent.
const letter = "2026-12-01 Tue 09:00, Kim: Hello."

// shows compares what stands below the first line.
func shows(t *testing.T, r memory.Result, lines ...string) {
	t.Helper()
	_, body, _ := strings.Cut(told(r), "\n")
	if want := strings.Join(lines, "\n"); body != want {
		t.Errorf("shows:\n%s\nwant:\n%s", body, want)
	}
}

func TestAWordIsFoundWithWhatIsAround(t *testing.T) {
	w := newWorld(t)
	for i := range 4 {
		w.hears(day(3, 14, i), fmt.Sprintf("before %d", i))
	}
	w.hears(day(3, 14, 5), "I can’t have PEANUTS\r\nreally")
	w.says(day(3, 14, 7), "Noted.", false)
	w.clock.Set(day(3, 14, 8))
	w.write(w.me, func(_ pgx.Tx, t *timeline.Writer) error {
		_, err := t.Append(w.t.Context(), w.me.now, timeline.KindSummary, 0, timeline.Summary{Text: "Talked about food."})
		return err
	})
	w.hears(day(3, 14, 9), "after")
	r := w.search("peanuts", "", "")
	shows(t, r,
		"2026-12-03 Thu 14:02, Kim: before 2",
		"2026-12-03 Thu 14:03, Kim: before 3",
		"» 2026-12-03 Thu 14:05, Kim: I can’t have PEANUTS",
		"  really",
		"2026-12-03 Thu 14:07, you: Noted.",
		"2026-12-03 Thu 14:08, a summary you wrote: Talked about food.")
	says(t, r, "search_found", `{"found":1,"shown":1,`, `"zone":"Asia/Shanghai"`)
	says(t, w.search("noted", "", ""), "search_found", "» 2026-12-03 Thu 14:07, you: Noted.")
	says(t, w.search("FOOD", "", ""), "search_found", "» 2026-12-03 Thu 14:08, a summary you wrote: Talked")
	says(t, w.search("thinks", "", ""), "search_none", `{"found":0}`) // a thought is not something said
}

func TestWhatWasSpokenIsFound(t *testing.T) {
	w := newWorld(t)
	voice := func(became string) []events.File {
		id := uuid.New()
		if _, err := w.pool.Exec(t.Context(), "INSERT INTO files (id, name, state, created_at) VALUES ($1, 'audio.ogg', 'ready', now())", id); err != nil {
			t.Fatal(err)
		}
		return []events.File{{ID: id, Number: 7, Name: "audio.ogg", Type: "application/ogg", Size: 9, Voice: became}}
	}
	w.gets(w.me, day(3, 14, 0), events.Message{Text: "The key is under the pot.", Files: voice(events.VoiceHeard)}, false)
	w.gets(w.me, day(3, 14, 1), events.Message{Files: voice(events.VoiceSilent)}, false)
	shows(t, w.search("pot", "", ""),
		letter,
		"» 2026-12-03 Thu 14:00, Kim [file_7: audio.ogg, application/ogg, 9 B. Voice message, transcribed; some words may be misheard]: The key is under the pot.",
		"2026-12-03 Thu 14:01, Kim [file_7: audio.ogg, application/ogg, 9 B. Voice message in which nothing could be heard]: ")
}

func TestTheLetterIsFound(t *testing.T) {
	w := newWorld(t)
	w.write(w.me, func(tx pgx.Tx, t *timeline.Writer) error {
		if _, err := tx.Exec(w.t.Context(), `UPDATE events SET payload = '{"to":"Ferney","text":"It rains here."}' WHERE kind = 'letter'`); err != nil {
			return err
		}
		if _, err := tx.Exec(w.t.Context(), "UPDATE deliveries SET state = 'seen'"); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(w.t.Context(), "SELECT id FROM events WHERE kind = 'letter'").Scan(&id); err != nil {
			return err
		}
		_, err := t.Append(w.t.Context(), w.me.now, timeline.KindHeard, id, nil)
		return err
	})
	shows(t, w.search("rains", "", ""), "» 2026-12-01 Tue 09:00, Kim: It rains here.")
}

func TestThoseWithMostWordsComeFirst(t *testing.T) {
	w := newWorld(t)
	w.hears(day(1, 9, 0), "Kyoto hotel breakfast")
	w.hears(day(1, 9, 1), "Kyoto hotel")
	for i := range 30 {
		w.hears(day(2, 9, i), fmt.Sprintf("Kyoto %02d", i))
	}
	r := w.search("Kyoto\u3000hotel breakfast kyoto", "", "") // a word twice counts once
	says(t, r, "search_found", `{"found":32,"shown":10,`,
		"» 2026-12-01 Tue 09:00", "» 2026-12-01 Tue 09:01", "» 2026-12-02 Wed 09:22", "» 2026-12-02 Wed 09:29", "\n…\n")
	if text := told(r); strings.Contains(text, "» 2026-12-02 Wed 09:21") || strings.Count(text, "\n» ") != 10 || strings.Index(text, "Tue 09:00") > strings.Index(text, "Tue 09:01") {
		t.Errorf("shows %s", text)
	}
}

func TestWordsAreTakenAsTheyStand(t *testing.T) {
	w := newWorld(t)
	for i, text := range []string{`up by 100% today`, `1000 more`, `my_file`, `myXfile`, `C:\dir`} {
		w.hears(day(3, 9, i), text)
	}
	for word, want := range map[string]string{"100%": "up by", "y_f": "my_file", `:\d`: `C:\dir`, `\`: `C:\dir`, "%": "up by", "_": "my_file"} {
		r := w.search(word, "", "")
		if _, hit, _ := strings.Cut(told(r), "\n» "); r.Found.Total != 1 || !strings.Contains(strings.SplitN(hit, "\n", 2)[0], want) {
			t.Errorf("%q: %s", word, told(r))
		}
	}
}

func TestARangeOfTimeIsListed(t *testing.T) {
	w := newWorld(t)
	w.hears(day(2, 23, 59), "the day before")
	w.hears(day(3, 0, 0), "midnight")
	w.hears(day(3, 14, 0).Add(30*time.Second), "two")
	w.hears(day(3, 14, 1), "past two")
	w.hears(day(3, 23, 59).Add(59*time.Second), "the last second")
	w.hears(day(4, 0, 0), "the day after")
	midnight, two, past, last := "2026-12-03 Thu 00:00, Kim: midnight", "2026-12-03 Thu 14:00, Kim: two", "2026-12-03 Thu 14:01, Kim: past two", "2026-12-03 Thu 23:59, Kim: the last second"
	before, after := "2026-12-02 Wed 23:59, Kim: the day before", "2026-12-04 Fri 00:00, Kim: the day after"

	shows(t, w.search("", "2026-12-03", "2026-12-03"), midnight, two, past, last)
	shows(t, w.search("", "2026-12-03 14:01", ""), past, last, after)
	shows(t, w.search("", "", "2026-12-03 14:00"), letter, before, midnight, two)
	shows(t, w.search("", "2026-12-03 14:00", " 2026-12-03 14:00 "), two)
	// With words the range is for what matches, not for what is around it.
	shows(t, w.search("two", "2026-12-03 14:01", "2026-12-03"), midnight, two, "» "+past, last, after)
	says(t, w.search("two", "2026-12-04", ""), "search_none")

	// The days are those where the user is.
	r := w.searchIn("America/New_York", "", "2026-12-03", "2026-12-03")
	shows(t, r, "2026-12-03 Thu 01:00, Kim: two", "2026-12-03 Thu 01:01, Kim: past two", "2026-12-03 Thu 10:59, Kim: the last second", "2026-12-03 Thu 11:00, Kim: the day after")
	says(t, r, "search_found", "America/New_York")
	says(t, w.searchIn("", "", "2026-12-03", ""), "search_found", `"zone":"UTC"`)

	for _, bad := range []string{"yesterday", "2026-13-01", "12-03", "2026-12-03 25:00"} {
		says(t, w.search("x", bad, ""), "search_time")
		says(t, w.search("x", "", bad), "search_time")
	}
	says(t, w.search("x", "2026-12-03 Fri 14:00", ""), "search_weekday", `"date":"2026-12-03","weekday":"Thu","given":"Fri"`)
	says(t, w.search(" \u3000", "", ""), "search_nothing")
	says(t, w.search("x", "2026-12-04", "2026-12-03"), "search_backwards")
}

func TestThereIsRoomForSoMuch(t *testing.T) {
	w := newWorld(t)
	for i := range 50 {
		word := "straw"
		if i%5 == 2 {
			word = "Needle"
		}
		w.hears(day(3, 9, i), strings.Repeat("前", 3000)+fmt.Sprintf("%s%02d", word, i)+strings.Repeat("后", 3000))
	}
	// Not all ten fit: the newest stay, with what was looked for in view.
	r := w.search("needle", "", "")
	if r.Found.Shown < 3 || r.Found.Shown > 9 || strings.Contains(told(r), "Needle02") {
		t.Errorf("%d shown", r.Found.Shown)
	}
	says(t, r, "search_found", `{"found":10,"shown":3,`, "Needle47", "Needle42", "Needle37")
	r = w.search("", "2026-12-03 09:05", "2026-12-03 09:05") // one alone has room for much of it
	says(t, r, "search_found", `{"found":1,`, strings.Repeat("前", 3000)+"straw05"+strings.Repeat("后", 900))
	r = w.search("", "2026-12-03", "") // of a range the first stay
	if n := r.Found.Shown; n < 10 || n > 39 || !strings.Contains(told(r), fmt.Sprintf(`"shown":%d,`, n)) || !strings.Contains(told(r), "Thu 09:00") {
		t.Errorf("%d shown: %.300s", n, told(r))
	}
}

// What the context shows, the question just asked among it, needs no finding.
func TestWhatIsInSightIsNotFoundAgain(t *testing.T) {
	w := newWorld(t)
	w.hears(day(1, 9, 0), "About that peanut butter")
	w.hears(day(1, 9, 1), "Something else")
	w.says(day(1, 9, 2), "No peanut butter then.", false)
	w.heard(w.me, day(3, 14, 0), "Do you remember the peanut butter?", true)
	w.says(day(3, 14, 1), "Peanut butter, let me see.", true)

	r := w.search("peanut", "", "")
	says(t, r, "search_found", `{"found":4,"shown":2,`, "» 2026-12-01 Tue 09:00, Kim: About that", "» 2026-12-01 Tue 09:02, you: No peanut", `"in_sight":2`)
	if strings.Contains(told(r), "» 2026-12-03") {
		t.Errorf("found again: %s", told(r))
	}
	r = w.search("remember", "", "")
	says(t, r, "search_in_sight", `"in_sight":1`)
	if r.Refused {
		t.Error("it was found")
	}
	says(t, w.search("", "2026-12-03", ""), "search_found", `{"found":2,`, "Do you remember")
}

func TestNobodyFindsWhatWasSaidToAnother(t *testing.T) {
	w := newWorld(t)
	w.hears(day(3, 9, 0), "Peanuts, to Ferney")
	w.edit("", "", "- Can’t have peanuts")
	ferney := w.me
	w.me = w.agent("Voltaire")
	says(t, w.search("peanuts", "", ""), "search_none")
	shows(t, w.search("", "2026-11-01", ""), letter)
	w.hears(day(3, 9, 1), "Peanuts, to Voltaire")
	shows(t, w.search("peanuts", "", ""), letter, "» 2026-12-03 Thu 09:01, Kim: Peanuts, to Voltaire")
	says(t, w.read("", 1), "memory_private_empty")
	w.edit("a note", "", "Voltaire’s")
	w.me = ferney
	shows(t, w.search("peanuts", "", ""), letter, "» 2026-12-03 Thu 09:00, Kim: Peanuts, to Ferney")
	says(t, w.read("a note", 1), "memory_no_note", `"notes":[]`)
	w.is("", "- Can’t have peanuts", 1)
}

// Names that the user wrote after an @ are kept as tags, and lines of files too. They are found
// as they were typed.
func TestMarksAreFoundWithoutTheirTags(t *testing.T) {
	w := newWorld(t)
	w.gets(w.me, day(20, 9, 0), events.Message{Text: "Ask @Ada about pears in a.go:3", To: []uuid.UUID{w.me.Member}, Marks: []events.Mark{{Start: 4, End: 8, Member: w.me.Member}, {Start: 24, End: 30, File: &events.Place{Path: "a.go", Line: 3}}}}, false)
	if got := told(w.search("in a.go", "", "")); !strings.Contains(got, "Ask @Ada about pears in a.go:3") {
		t.Errorf("it is found as %q", got)
	}
	if got := told(w.search("mention", "", "")); strings.Contains(got, "pears") {
		t.Errorf("its tag is found: %q", got)
	}
}
