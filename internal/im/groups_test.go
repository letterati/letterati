package im_test

import (
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/imtest"
	"github.com/letterati/letterati/internal/rooms"
)

// group is the one that an agent was brought into, and its place there.
func (w *world) group(agent uuid.UUID) (rooms.GroupChat, rooms.GroupAgent) {
	w.t.Helper()
	all, _, err := w.rooms().Groups(w.t.Context(), agent)
	w.must(err)
	if len(all) == 0 {
		return rooms.GroupChat{}, rooms.GroupAgent{}
	}
	if len(all) > 1 {
		w.t.Fatalf("it is in %d groups", len(all))
	}
	return all[0], all[0].Agents[slices.IndexFunc(all[0].Agents, func(a rooms.GroupAgent) bool { return a.Agent == agent })]
}

func (w *world) lets(agent uuid.UUID, access string) {
	w.t.Helper()
	g, _ := w.group(agent)
	w.must(w.rooms().SetGroupAccess(w.t.Context(), g.ID, agent, access))
}

// inGroup is all that was said in a group by anybody, once for each time it was written
// down.
func (w *world) inGroup(group uuid.UUID) string {
	w.t.Helper()
	list, _, err := events.Before(w.t.Context(), w.pool, group, 0, 100)
	w.must(err)
	var out []string
	for _, e := range list {
		var m events.Message
		w.must(e.Decode(&m))
		for _, f := range m.Files {
			m.Text += " [" + f.Name + "]"
		}
		for _, f := range m.Named {
			m.Text += " (" + f.Name + ")"
		}
		out = append(out, m.Text)
	}
	return strings.Join(out, "|")
}

// given is what an agent was told of a group: what wakes it has a star.
func (w *world) given(agent uuid.UUID) string {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `SELECT (e.payload->>'text') || CASE WHEN d.wakes THEN '*' ELSE '' END FROM deliveries d JOIN events e ON e.id = d.event_id
		JOIN members m ON m.id = d.member_id JOIN group_chats g ON g.conversation_id = m.conversation_id WHERE m.person_id = $1 AND e.kind = 'message' ORDER BY e.id`, agent)
	w.must(err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	w.must(err)
	return strings.Join(out, "|")
}

// tells is an agent saying something in its group, to other agents or to nobody.
func (w *world) tells(agent uuid.UUID, topic *events.Topic, text string, to ...string) (r im.Route) {
	w.t.Helper()
	g, a := w.group(agent)
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		call := rooms.Call{Agent: agent, Member: a.Self.ID, Conversation: g.ID, ID: uuid.NewString(), Now: w.clock.Now()}
		here, err := call.Group(w.t.Context(), tx)
		if err != nil {
			return err
		}
		members, named, bad, err := call.Named(w.t.Context(), tx, to, nil)
		if err != nil || bad != nil {
			w.t.Fatal(bad, err)
		}
		if r, err = w.RouteGroup(w.t.Context(), tx, agent, here, topic, named); err != nil || r.Via == nil {
			return err
		}
		all := []rooms.Saying{{Text: text}}
		call.Via = r.Via
		res, err := call.SayInGroup(w.t.Context(), tx, all, members, topic, false)
		if err != nil || res.Refused {
			return err
		}
		_, err = w.Queue(w.t.Context(), tx, r, all, res.Events)
		return err
	}))
	w.Bell.Ring()
	return r
}

// Two agents are in a group. It is one conversation, with everything in it once, whichever
// account it comes to first, whether both call it the same or not, and however often it is
// handed on. Nothing is fetched and nobody is told of anything before the user has said so.
func TestGroup(t *testing.T) {
	t.Parallel()
	for _, one := range []struct {
		name  string
		apart bool
	}{{"the same ids", false}, {"ids of each account's own", true}} {
		t.Run(one.name, func(t *testing.T) {
			w := newWorld(t)
			w.connect(w.ada, "pigeon", "p1", &kim)
			w.connect(w.bea, "pigeon", "p2", &kim)
			garden, said := im.Group{ID: "g1", Name: "Garden", Apart: one.apart}, 0
			var fetched atomic.Int32
			// writes hands what somebody writes to the accounts in an order, and says which of
			// them it is meant for.
			writes := func(by im.Person, text, file, meant string, order ...string) {
				t.Helper()
				said++
				for _, account := range order {
					m := im.Incoming{ID: "m" + strconv.Itoa(said), From: by, Text: text, At: start.Add(time.Duration(said) * time.Second), In: &garden, Meant: account == meant}
					if one.apart {
						m.ID = account + m.ID
					}
					if file != "" {
						m.Files = []im.Attachment{opened(imtest.File(file, "x"), &fetched)}
					}
					before := w.count("group_messages")
					w.pigeon.Write(account, m)
					w.until(text+" is taken in by "+account, func() bool { return w.count("group_messages") > before })
				}
			}

			// The user brings the one in, and is told where to decide on it, and somebody else
			// the other, of which nobody hears anything.
			w.pigeon.Write("p1", imtest.Stands(garden, kim, true, start))
			w.pigeon.Write("p2", imtest.Stands(garden, mira, true, start))
			w.until("both are there", func() bool { return w.count("group_agents WHERE present") == 2 })
			w.until("the user is told", func() bool { return len(w.pigeon.Sent("p1")) == 1 })
			if n := w.count("events WHERE kind = 'invited'"); n != 1 || w.pigeon.Sent("p1")[0].To != "kim" || w.count("group_chats") != 1 {
				t.Errorf("%d are told, %+v", n, w.pigeon.Sent("p1"))
			}
			g, ada := w.group(w.ada)
			if _, bea := w.group(w.bea); !ada.ByUser || bea.ByUser || bea.Inviter != "Mira" {
				t.Errorf("%+v", g)
			}

			writes(mira, "Look.", "plan.txt", "p1", "p1", "p2")
			writes(kim, "I see.", "", "p2", "p2", "p1")
			if got := w.inGroup(g.ID); got != "Look. (plan.txt)|I see." || fetched.Load() != 0 || w.given(w.ada)+w.given(w.bea) != "" || w.wakesDue() != 0 || len(w.pigeon.Sent("p1"))+len(w.pigeon.Sent("p2")) != 1 {
				t.Errorf("kept %q, fetched %d, Ada was given %q, Bea %q", got, fetched.Load(), w.given(w.ada), w.given(w.bea))
			}

			w.lets(w.ada, rooms.Allowed)
			writes(mira, "Again.", "plan.txt", "", "p2", "p1")
			writes(mira, "Bea?", "", "p2", "p1", "p2")
			if w.given(w.ada) != "Again.|Bea?" || w.given(w.bea) != "" || w.wakesDue() != 0 || fetched.Load() != 1 {
				t.Errorf("fetched %d, Ada was given %q, Bea %q", fetched.Load(), w.given(w.ada), w.given(w.bea))
			}
			w.lets(w.bea, rooms.Allowed)
			writes(mira, "Bea!", "", "p2", "p1", "p2")
			writes(mira, "Ada!", "", "p1", "p1", "p2")
			writes(mira, "Ada!", "", "p1", "p2", "p1")
			writes(im.Person{ID: "group", Name: "Kim", Handle: "kim_k"}, "Anonymous.", "", "", "p1", "p2")
			wantAda, wantBea := "Again.|Bea?|Bea!|Ada!*|Ada!*|Anonymous.", "Bea!*|Ada!|Ada!|Anonymous."
			if w.given(w.ada) != wantAda || w.given(w.bea) != wantBea {
				t.Errorf("Ada was given %q, Bea %q", w.given(w.ada), w.given(w.bea))
			}
			if n := w.count("events e JOIN members m ON m.id = e.author_id JOIN persons p ON p.id = m.person_id WHERE p.kind = 'user' AND e.conversation_id = $1", g.ID); n != 1 {
				t.Errorf("%d things are taken for the user's", n)
			}

			// What an agent says is there already, and no account of theirs says it again. It
			// goes to the group, with the name of whom it is for.
			w.tells(w.ada, &events.Topic{ID: "t1"}, "Do you know?", "Bea")
			w.until("it is sent", func() bool { return len(w.pigeon.Sent("p1")) == 2 })
			if m := w.pigeon.Sent("p1")[1]; m.To != "g1" || !m.Group || m.Topic != "t1" || m.Text != "@p2_bot Do you know?" {
				t.Errorf("sent %+v", m)
			}
			w.until("and that is known", func() bool { return w.count("im_outgoing WHERE state <> 'sent'") == 0 })
			w.pigeon.Write("p2", im.Incoming{ID: "1", From: im.Person{ID: "p1", Bot: true, Name: "Ada"}, Text: "@p2_bot Do you know?", At: start.Add(time.Minute), In: &garden, Meant: true})

			// Handed on once more, also to one that begins anew, it is all known.
			all := w.inGroup(g.ID)
			w.stop()
			w.pigeon.Again("p1")
			w.pigeon.Again("p2")
			w.run()
			writes(mira, "Good night.", "", "", "p2", "p1")
			if got := w.inGroup(g.ID); got != all+"|Good night." || !strings.HasSuffix(got, "Anonymous.|Do you know?|Good night.") {
				t.Errorf("then there is %q", got)
			}
			if w.given(w.ada) != wantAda+"|Good night." || w.given(w.bea) != wantBea+"|Do you know?*|Good night." || fetched.Load() != 1 || w.count("events WHERE kind = 'invited'") != 1 {
				t.Errorf("then Ada was given %q, Bea %q, and fetched %d", w.given(w.ada), w.given(w.bea), fetched.Load())
			}
		})
	}
}

// A group that is slowed down holds up nothing else, and what still waits when the agent
// may not speak any more is never sent.
func TestGroupIsSlowedDown(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.carrier.Write("c1", im.Incoming{From: mira, Text: "Hello.", At: start, In: &im.Group{ID: "g1"}}) // nobody has said that it is there
	w.until("the group is known", func() bool { g, _ := w.group(w.ada); return g.Name == "#g1" })
	w.lets(w.ada, rooms.Allowed)
	w.carrier.Answer(im.Answer{Outcome: im.NotNow, After: time.Hour})
	w.tells(w.ada, nil, "One.")
	w.until("it was tried", func() bool { return w.carrier.Tried() == 1 })
	w.tells(w.ada, nil, "Two.")
	w.say(w.ada, "At home.")
	w.until("the other thing is sent", func() bool { return texts(w.carrier.Sent("c1")) == "At home." })
	w.passes(time.Hour, "and then the rest, in order", func() bool { return texts(w.carrier.Sent("c1")) == "At home.|One.|Two." })

	tried := w.carrier.Tried()
	w.carrier.Answer(slices.Repeat([]im.Answer{{Outcome: im.NotNow, After: time.Hour}}, 2)...)
	w.tells(w.ada, nil, "Three.")
	w.until("it was tried", func() bool { return w.carrier.Tried() > tried })
	w.lets(w.ada, rooms.Muted)
	w.passes(time.Hour, "it is given up", func() bool { return w.count("im_outgoing WHERE state = 'failed' AND reason = 'shut'") == 1 })
	w.lets(w.ada, rooms.Allowed)
	w.tells(w.ada, nil, "Four.")
	w.passes(time.Hour, "only that is sent", func() bool { return len(w.carrier.Sent("c1")) > 3 })
	if got := texts(w.carrier.Sent("c1")); got != "At home.|One.|Two.|Four." {
		t.Errorf("sent %q", got)
	}
}

// An agent that is blocked leaves, whatever comes between, and again when it is brought
// back.
func TestGroupIsLeft(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	garden := im.Group{ID: "g1", Name: "Garden"}
	w.carrier.Write("c1", imtest.Stands(garden, kim, true, start))
	w.until("it is there", func() bool { return w.count("group_agents WHERE present") == 1 })
	w.stop()
	w.lets(w.ada, rooms.Blocked)
	// The group has another id by the time that it is asked again.
	w.carrier.Stay(im.Answer{Outcome: im.NotNow, After: time.Hour}, im.Answer{Outcome: im.Refused}, im.Answer{Outcome: im.NotNow, Moved: "g2"})
	w.run()
	w.passes(10*time.Minute, "it has left", func() bool { return slices.Equal(w.carrier.Left("c1"), []string{"g2"}) })
	w.until("which is known", func() bool { _, a := w.group(w.ada); return !a.Present })
	// What was said before it left does not bring it back.
	w.carrier.Write("c1", im.Incoming{From: mira, Text: "Bye.", At: start, In: &im.Group{ID: "g2"}})
	w.carrier.Write("c1", imtest.Stands(im.Group{ID: "g2"}, mira, true, w.clock.Now().Add(time.Second)))
	w.until("it leaves again", func() bool { return slices.Equal(w.carrier.Left("c1"), []string{"g2", "g2"}) })
	w.until("which is known", func() bool { _, a := w.group(w.ada); return !a.Present && a.Access == rooms.Blocked })
	w.lets(w.ada, rooms.Undecided)
	if _, a := w.group(w.ada); a.Present {
		t.Error("it is back")
	}
	// Whoever took it out may not be known.
	w.carrier.Write("c1", imtest.Stands(im.Group{ID: "g2"}, kim, true, w.clock.Now().Add(time.Minute)))
	w.until("it is back", func() bool { _, a := w.group(w.ada); return a.Present })
	w.carrier.Write("c1", imtest.Stands(im.Group{ID: "g2"}, im.Person{}, false, w.clock.Now().Add(2*time.Minute)))
	w.until("it is out", func() bool { _, a := w.group(w.ada); return !a.Present })
}

// A group that has another id is the same one, with what was decided there, also when
// something came from there by the new id before, and however often it is told.
func TestGroupMoves(t *testing.T) {
	t.Parallel()
	for _, early := range []bool{false, true} {
		t.Run(map[bool]string{false: "at once", true: "after something was said"}[early], func(t *testing.T) {
			w := newWorld(t)
			w.connect(w.ada, "carrier", "c1", &kim)
			w.connect(w.bea, "carrier", "c2", &kim)
			old, is := im.Group{ID: "g1", Name: "Garden", Apart: true}, im.Group{ID: "g2", Name: "Garden"}
			w.carrier.Write("c1", imtest.Stands(old, kim, true, start), im.Incoming{ID: "1", From: mira, Text: "Before.", At: start, In: &old})
			w.until("it is there", func() bool { g, _ := w.group(w.ada); return w.inGroup(g.ID) == "Before." })
			w.until("the user is told", func() bool { return len(w.carrier.Sent("c1")) == 1 })
			w.lets(w.ada, rooms.Allowed)
			g, _ := w.group(w.ada)
			w.must(w.rooms().SetGroupMemory(t.Context(), g.ID, w.ada, "They grow beans.", 0))
			w.carrier.Answer(im.Answer{Outcome: im.NotNow, After: 100 * time.Hour})
			w.tells(w.ada, nil, "On my way.")
			w.until("it waits", func() bool { return w.carrier.Tried() == 2 && w.count("im_outgoing WHERE state = 'waiting'") == 1 })
			want := "Before.|On my way."
			var kept []string // in the Drive of one of them
			if early {
				w.carrier.Write("c2", imtest.Stands(is, mira, true, start), im.Incoming{ID: "1", From: mira, Text: "Early.", At: start.Add(time.Second), In: &is})
				w.until("there are two", func() bool {
					return w.count("group_chats") == 2 && w.count("events WHERE payload->>'text' = 'Early.'") == 1
				})
				want += "|Early."
				var other uuid.UUID
				w.must(w.pool.QueryRow(t.Context(), "SELECT conversation_id FROM group_chats WHERE conversation_id <> $1", g.ID).Scan(&other))
				from, to := rooms.Directory(other), rooms.Directory(g.ID)
				for _, path := range []string{to + "/plan.md", from + "/plan.md", from + "/old/list.md"} {
					w.exec(`WITH f AS (INSERT INTO files (id, name, state, created_at) VALUES (gen_random_uuid(), 'f', 'kept', now()) RETURNING id)
						INSERT INTO drive_files (agent_id, path, file_id, modified_at) SELECT $1, $2, id, now() FROM f`, w.ada, path)
				}
				kept = []string{to + "/old/list.md", to + "/plan.md", to + "/" + from + "/plan.md"}
			}
			moved := is
			moved.Was = "g1"
			w.carrier.Write("c1", im.Incoming{At: start.Add(time.Second), In: &moved})
			w.carrier.Write("c2", im.Incoming{At: start.Add(time.Second), In: &moved})
			w.carrier.Write("c2", im.Incoming{ID: "2", From: mira, Text: "After.", At: start.Add(2 * time.Second), In: &is})
			w.carrier.Write("c1", im.Incoming{ID: "2", From: mira, Text: "After.", At: start.Add(2 * time.Second), In: &is, Meant: true})
			want += "|After."
			w.until("it is all in one", func() bool {
				return w.inGroup(g.ID) == want && w.count("group_chats") == 1 && strings.HasSuffix(w.given(w.ada), "After.*")
			})
			now, a := w.group(w.ada)
			if now.ID != g.ID || a.Access != rooms.Allowed || w.count("conversations") != 3 || w.count("members WHERE conversation_id = $1", g.ID) != 3 {
				t.Errorf("%+v", now)
			}
			if memory, err := w.rooms().GroupMemory(t.Context(), g.ID, w.ada); err != nil || len(memory) != 1 {
				t.Errorf("it remembers %+v, %v", memory, err)
			}
			files, err := drive.All(t.Context(), w.pool, w.ada)
			w.must(err)
			var paths []string
			for _, f := range files {
				paths = append(paths, f.Path)
			}
			slices.Sort(paths)
			slices.Sort(kept)
			if !slices.Equal(paths, kept) {
				t.Errorf("its Drive has %q and not %q", paths, kept)
			}
			w.until("what waited goes there", func() bool {
				sent := w.carrier.Sent("c1")
				return len(sent) == 2 && sent[1].To == "g2" && sent[1].Text == "On my way."
			})
		})
	}
}
