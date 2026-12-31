package im_test

import (
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/imtest"
	"github.com/letterati/letterati/internal/rooms"
)

func edits(by im.Person, message string, after time.Duration, text string, files ...im.Attachment) im.Incoming {
	return im.Incoming{From: by, At: start.Add(after), Edited: message, Text: text, Files: files}
}

// reads is what a message says now, and what the event of it does.
func (w *world) reads(message int64) (now, event string) {
	w.t.Helper()
	read := func(all []events.Event) string {
		var m events.Message
		w.must(all[0].Decode(&m))
		for _, f := range m.Files {
			m.Text += " " + f.Name
		}
		return m.Text
	}
	row, err := events.After(w.t.Context(), w.pool, message-1, 1)
	w.must(err)
	event = read(row)
	_, err = events.Now(w.t.Context(), w.pool, row)
	w.must(err)
	return read(row), event
}

// toldOfEdits is what there is to be told of edits, by what each was and is.
func (w *world) toldOfEdits() (out string) {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `SELECT (e.payload #>> '{of,text}') || ' -> ' || (e.payload->>'text') || CASE WHEN d.wakes THEN '*' ELSE '' END
		FROM deliveries d JOIN events e ON e.id = d.event_id WHERE e.kind = 'edited' ORDER BY e.id, d.member_id`)
	w.must(err)
	defer rows.Close()
	for rows.Next() {
		var one string
		w.must(rows.Scan(&one))
		out += one + "|"
	}
	w.must(rows.Err())
	return out
}

// What no agent has read says what it says now. What one has read stays as it was, and the
// agent is told of the last edit, without waking for it.
func TestTheUserEditsAMessage(t *testing.T) {
	w := newWorld(t)
	w.stored(slog.New(slog.NewTextHandler(io.Discard, nil)))
	w.connect(w.ada, "carrier", "c1", &kim)
	n := 0
	taken := func(all ...im.Incoming) {
		t.Helper()
		n++
		what := fmt.Sprint("Next ", n)
		w.carrier.Write("c1", append(all, from(kim, what))...)
		w.until(what, func() bool { return w.count("events WHERE kind = 'message' AND payload->>'text' = $1", what) == 1 })
	}
	taken(im.Incoming{ID: "7", From: kim, Text: "At three.", At: start})
	message := w.message(w.ada, "At three.")
	check := func(what, now, event, told string, all int) {
		t.Helper()
		gotNow, gotEvent := w.reads(message)
		if got := w.toldOfEdits(); gotNow != now || gotEvent != event || got != told || w.count("events WHERE kind = 'edited'") != all {
			t.Errorf("%s: %q, event %q, told %q, %d edits", what, gotNow, gotEvent, got, w.count("events WHERE kind = 'edited'"))
		}
	}
	taken(edits(kim, "7", 5*time.Second, "At four."), edits(kim, "99", 5*time.Second, "Of nothing."))
	check("before it is read", "At four.", "At four.", "", 1)
	w.exec("UPDATE deliveries SET state = 'seen'")
	taken(edits(kim, "7", 10*time.Second, "At five."))
	check("after it", "At five.", "At four.", "At four. -> At five.|", 2)
	taken(edits(kim, "7", 15*time.Second, "At six."), edits(kim, "7", 12*time.Second, "An older one."), edits(kim, "7", 16*time.Second, "At six."))
	check("once more", "At six.", "At four.", "At four. -> At six.|", 3)
	w.carrier.Again("c1")
	taken()
	check("all of it again", "At six.", "At four.", "At four. -> At six.|", 3)

	// Whoever writes an agent's timeline may be about to take the message in as it was.
	taken(im.Incoming{ID: "9", From: kim, Text: "Quick.", At: start})
	held, err := w.pool.Begin(t.Context())
	w.must(err)
	w.must(dbq.New(held).LockAgent(t.Context(), w.ada))
	message = w.message(w.ada, "Quick.")
	taken(edits(kim, "9", 5*time.Second, "Slow."))
	w.must(held.Rollback(t.Context()))
	check("while the agent wakes", "Slow.", "Quick.", "At four. -> At six.|Quick. -> Slow.|", 4)
	w.exec("DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'edited' AND e.payload->>'text' = 'Slow.'")

	// A file is another one only when what is in it is.
	taken(im.Incoming{ID: "8", From: kim, Text: "A plan.", At: start, Files: []im.Attachment{imtest.File("a.txt", "one")}})
	message = w.message(w.ada, "A plan.")
	w.exec("UPDATE deliveries SET state = 'seen'")
	taken(edits(kim, "8", 20*time.Second, "The plan.", imtest.File("a.txt", "one")))
	check("its words alone", "The plan. a.txt", "A plan. a.txt", "At four. -> At six.|A plan. -> The plan.|", 5)
	if w.count("events WHERE kind = 'edited' AND payload ? 'same_files' AND payload->'files' = (SELECT payload->'files' FROM events WHERE id = $1)", message) != 1 {
		t.Error("the file is another one")
	}
	taken(edits(kim, "8", 25*time.Second, "The plan.", imtest.File("b.txt", "two")))
	check("its file", "The plan. b.txt", "A plan. a.txt", "At four. -> At six.|A plan. -> The plan.|", 6)
	if w.count("files WHERE name = 'b.txt' AND state = 'kept'") != 1 {
		t.Error("the new file is not kept")
	}
}

// Every account in a group is told of an edit, and it is one all the same. Where each has ids
// of its own, a message is known by its words, also when it was changed before all have it.
func TestSomebodyEditsInAGroup(t *testing.T) {
	for _, apart := range []bool{false, true} {
		t.Run(fmt.Sprint("apart ", apart), func(t *testing.T) {
			w := newWorld(t)
			w.connect(w.ada, "pigeon", "p1", &kim)
			w.connect(w.bea, "pigeon", "p2", &kim)
			garden := im.Group{ID: "g1", Name: "Garden", Apart: apart}
			id := func(account, id string) string {
				if apart {
					return account + id
				}
				return id
			}
			for _, account := range []string{"p1", "p2"} {
				w.pigeon.Write(account, imtest.Stands(garden, kim, true, start))
			}
			w.until("both are there", func() bool { return w.count("group_agents WHERE present") == 2 })
			w.lets(w.ada, rooms.Allowed)
			w.lets(w.bea, rooms.Allowed)
			for i, account := range []string{"p1", "p2"} {
				edit := edits(mira, id(account, "m1"), 5*time.Second, "At four.")
				edit.In = &garden
				w.pigeon.Write(account, im.Incoming{ID: id(account, "m1"), From: mira, Text: "At three.", At: start, In: &garden}, edit,
					im.Incoming{ID: id(account, "m2"), From: mira, Text: "Good.", At: start.Add(6 * time.Second), In: &garden})
				w.until("it came to "+account, func() bool { return w.count("group_messages") == 2*(i+1) })
			}
			g, _ := w.group(w.ada)
			list, _, err := events.Before(t.Context(), w.pool, g.ID, 0, 10)
			w.must(err)
			now, _ := w.reads(list[0].ID)
			told := ""
			if apart {
				told = "At three. -> At four.|At three. -> At four.|"
			}
			if got := w.toldOfEdits(); len(list) != 2 || now != "At four." || got != told || w.count("events WHERE kind = 'edited'") != 1 {
				t.Errorf("%d messages, the first says %q, told %q, %d edits", len(list), now, got, w.count("events WHERE kind = 'edited'"))
			}
		})
	}
}
