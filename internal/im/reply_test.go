package im_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/rooms"
)

// message is the event of something that was said.
func (w *world) message(agent uuid.UUID, text string) int64 {
	w.t.Helper()
	var id int64
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT id FROM events WHERE conversation_id = $1 AND payload->>'text' = $2", w.home[agent], text).Scan(&id))
	return id
}

// replies is an agent saying some things at once, of which the first is a reply to a message
// and so is each that begins with a mark. It reports whether that message is where they go;
// otherwise nothing is said.
func (w *world) replies(agent uuid.UUID, to int64, texts ...string) (there bool) {
	w.t.Helper()
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		r, err := w.Route(w.t.Context(), tx, agent, w.member[agent])
		if err != nil {
			return err
		}
		call := rooms.Call{Agent: agent, Member: w.member[agent], Conversation: w.home[agent], ID: uuid.NewString(), Now: w.clock.Now(), Via: r.Via}
		all := make([]rooms.Saying, len(texts))
		quoted, _, err := call.Replied(w.t.Context(), tx, to, false)
		if err != nil {
			return err
		}
		for i, text := range texts {
			var again bool
			if all[i].Text, again = strings.CutPrefix(text, "^"); i == 0 || again {
				all[i].ReplyTo = quoted
			}
		}
		if there, err = w.CanReply(w.t.Context(), tx, r, to); err != nil || !there {
			return err
		}
		res, err := call.Say(w.t.Context(), tx, all, nil)
		if err != nil {
			return err
		}
		_, err = w.Queue(w.t.Context(), tx, r, all, res.Events)
		return err
	}))
	w.Bell.Ring()
	return there
}

func TestWhatTheUserRepliesTo(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	reply := func(text string, to im.Replied) im.Incoming {
		m := from(kim, text)
		m.ReplyTo = &to
		return m
	}
	w.carrier.Write("c1", im.Incoming{ID: "7", From: kim, Text: "Which colour?", At: start})
	w.until("it is heard", func() bool { return w.heard(w.ada) != "" })
	w.wakes(w.ada)
	w.sends(w.ada, "Blue.\nOr green.")
	w.until("it is sent, and by which id is known", func() bool { return w.count("im_outgoing WHERE platform_id <> ''") == 1 })
	w.carrier.Write("c1",
		reply("Why?", im.Replied{ID: "0", Text: "not what it says"}),
		reply("Green.", im.Replied{ID: "0", Part: "Or green."}),
		reply("I meant the door.", im.Replied{ID: "7", Own: true}),
		reply("That one.", im.Replied{ID: "99", Text: "Long ago."}),
		reply("And mine.", im.Replied{ID: "98", Text: "Mine.", Own: true}),
		reply("What is this?", im.Replied{ID: "97", Text: "Letterati\nPaired."}),
		reply("Gone.", im.Replied{ID: "96"}),
	)
	w.until("all is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Gone.") })
	list, _, err := events.Before(t.Context(), w.pool, w.home[w.ada], 0, 100)
	w.must(err)
	var user uuid.UUID
	w.must(w.pool.QueryRow(t.Context(), "SELECT id FROM members WHERE conversation_id = $1 AND id <> $2", w.home[w.ada], w.member[w.ada]).Scan(&user))
	var got []string
	for _, e := range list {
		var m events.Message
		w.must(e.Decode(&m))
		if r := m.ReplyTo; r != nil {
			by := map[uuid.UUID]string{uuid.Nil: "nobody", w.member[w.ada]: "Ada", user: "Kim"}[r.By]
			got = append(got, fmt.Sprintf("%s %t by %s: %s %t %t", m.Text, r.Event != 0, by, r.Text, r.Part, r.System))
		}
	}
	if want := []string{
		"Why? true by Ada: Blue. Or green. false false", "Green. true by Ada: Or green. true false", "I meant the door. true by Kim: Which colour? false false",
		"That one. false by Ada: Long ago. false false", "And mine. false by Kim: Mine. false false", "What is this? false by nobody: Paired. false true", "Gone. false by nobody:  false false",
	}; !slices.Equal(got, want) {
		t.Errorf("replied to\n%s", strings.Join(got, "\n"))
	}
}

func TestAnAgentReplies(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.types(w.ada, "On the web.")
	w.carrier.Write("c1", im.Incoming{ID: "7", From: kim, Text: "Which colour?", At: start}, im.Incoming{ID: "8", From: kim, Text: "And when?", At: start})
	w.until("both are heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "And when?") })
	w.wakes(w.ada)
	if w.replies(w.ada, w.message(w.ada, "On the web."), "Yes.") {
		t.Error("what was said on the web is there too")
	}
	replied := func() string {
		var out []string
		for _, m := range w.carrier.Sent("c1") {
			out = append(out, m.ReplyTo+">"+m.Text)
		}
		return strings.Join(out, "|")
	}
	// Only the first is a reply, and then each that is meant as one.
	if !w.replies(w.ada, w.message(w.ada, "Which colour?"), "Blue.", "I am sure.", "^Or green.") {
		t.Error("it cannot reply")
	}
	w.until("both are sent", func() bool { return replied() == "7>Blue.|>I am sure.|7>Or green." })
	// To its own, which had to be sent first.
	w.replies(w.ada, w.message(w.ada, "I am sure."), "Not any more.")
	w.until("it is sent", func() bool { return strings.HasSuffix(replied(), "|1>Not any more.") })

	// The other has deleted it meanwhile: what was said about it is not sent, but what is a
	// reply by itself is.
	w.carrier.Answer(im.Answer{Outcome: im.Refused, Reason: im.ReasonOriginal})
	w.replies(w.ada, w.message(w.ada, "And when?"), "On Monday.", "If it is dry.", "^In the morning.")
	w.until("nothing waits", func() bool { return w.count("im_outgoing WHERE state NOT IN ('sent', 'failed')") == 0 })
	w.sends(w.ada, "Another thing.")
	w.until("the next is sent", func() bool { return strings.HasSuffix(replied(), "1>Not any more.|8>In the morning.|>Another thing.") })
	w.until("nothing waits again", func() bool { return w.count("im_outgoing WHERE state NOT IN ('sent', 'failed')") == 0 })
	bad, err := w.Undelivered(t.Context(), w.home[w.ada])
	if err != nil || len(bad) != 2 || bad[0].Reason != im.ReasonNeeds || bad[1].Reason != im.ReasonOriginal {
		t.Errorf("%+v, %v", bad, err)
	}
	told := w.told(w.ada)
	if got := told[len(told)-1]; got.What != events.IMNotArrived || got.Text != "On Monday." || got.Reason != im.ReasonOriginal || !got.Rest {
		t.Errorf("told %+v", got)
	}
	if n := len(told); n != 2 { // that it is paired, and this
		t.Errorf("told %d things", n)
	}
}
