package im_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/imtest"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/tests3"
)

// on is what is on a message now, by the user, the agents or anybody else.
func (w *world) on(message int64) string {
	w.t.Helper()
	all, err := events.Reactions(w.t.Context(), w.pool, message)
	w.must(err)
	var out []string
	for _, one := range all[message] {
		by := map[uuid.UUID]string{w.ada: "Ada", w.bea: "Bea"}[one.Author]
		if one.ByUser {
			by = "Kim"
		} else if by == "" {
			by = "they"
		}
		out = append(out, by+" "+strings.Join(one.Emoji, " "))
	}
	return strings.Join(out, "|")
}

// puts has an agent put an emoji on a message, or take back the one it has there.
func (w *world) puts(agent, member, conversation uuid.UUID, message int64, emoji string) {
	w.t.Helper()
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		route, err := w.RouteReaction(w.t.Context(), tx, agent, conversation, message)
		if err != nil {
			return err
		}
		found, err := events.Reactions(w.t.Context(), tx, message)
		if err != nil {
			return err
		}
		if ok, _ := w.Reacts(route, emoji, found[message]); !ok {
			return fmt.Errorf("%s is not taken", emoji)
		}
		call := rooms.Call{Agent: agent, Member: member, Conversation: conversation, ID: uuid.NewString(), Now: w.clock.Now(), Via: route.Via}
		of, none, err := call.Replied(w.t.Context(), tx, message, true)
		if err != nil || none != nil {
			return fmt.Errorf("message %d is not there: %w", message, err)
		}
		res, err := call.React(w.t.Context(), tx, of, emoji)
		if err != nil || res.Refused || len(res.Events) != 1 {
			return fmt.Errorf("%+v: %w", res, err)
		}
		return w.QueueReaction(w.t.Context(), tx, route, res.Events[0], message, emoji)
	}))
	w.Bell.Ring()
}

func reacts(by im.Person, message string, after time.Duration, all ...string) im.Incoming {
	return im.Incoming{From: by, At: start.Add(after), Reacted: &im.Reacted{Message: message, All: all}}
}

// What the user did last counts, in whatever order it comes. Nobody else can react in their
// place, and no agent wakes for it.
func TestReactionsOfTheUser(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.carrier.Write("c1", im.Incoming{ID: "7", From: kim, Text: "Which colour?", At: start})
	w.until("it is heard", func() bool { return w.heard(w.ada) != "" })
	w.wakes(w.ada)
	w.sends(w.ada, "Blue.")
	w.until("it is sent, and by which id is known", func() bool { return w.count("im_outgoing WHERE platform_id <> ''") == 1 })
	taken := func(what, want string, all ...im.Incoming) {
		t.Helper()
		n := w.count("events WHERE kind = 'message'")
		w.carrier.Write("c1", append(all, from(kim, what))...)
		w.until(what, func() bool { return w.count("events WHERE kind = 'message'") > n })
		if got := w.on(w.message(w.ada, "Blue.")); got != want {
			t.Errorf("%s: %q", what, got)
		}
	}
	taken("one", "Kim 👍", reacts(kim, "0", 10*time.Second, "👍"))
	taken("an older one, somebody else's and one on nothing", "Kim 👍", reacts(kim, "0", 5*time.Second, "🎉"), reacts(mira, "0", 11*time.Second, "🎉"), reacts(kim, "99", 12*time.Second, "🎉"))
	taken("two", "Kim 👍 ❤️", reacts(kim, "0", 20*time.Second, "❤", "👍"))
	change := reacts(kim, "0", 25*time.Second, "👍")
	change.Reacted.Changed, change.Reacted.Removed = true, true
	late := reacts(kim, "0", 24*time.Second, "👍")
	late.Reacted.Changed = true
	taken("one of them is gone", "Kim ❤️", change, late)
	taken("none", "", reacts(kim, "0", 30*time.Second))

	// Of a custom emoji a platform tells the id alone. An agent can put the same one there, and
	// no other.
	wave := events.EmojiTag("7", "👋")
	w.carrier.Emoji = map[string]im.Attachment{"7": imtest.Sticker(string(tests3.PNG(6, 4)), events.Sticker{Format: events.StickerStatic, Emoji: "👋", Platform: "carrier", EmojiID: "7"})}
	if ok, some := w.Reacts(im.Route{Via: &events.Via{Platform: "carrier"}}, wave, nil); ok || len(some) == 0 {
		t.Errorf("one that nobody has there: %v, others are %v", ok, some)
	}
	taken("a custom one", "Kim "+wave, reacts(kim, "0", 40*time.Second, events.EmojiTag("7", "")))
	message := w.message(w.ada, "Blue.")
	if all, err := events.Reactions(t.Context(), w.pool, message); err != nil || len(all[message][0].Pictures) != 1 || all[message][0].Pictures[0].Copy == "" {
		t.Errorf("%+v, %v", all, err)
	}
	w.puts(w.ada, w.member[w.ada], w.home[w.ada], message, wave)
	w.until("it is sent", func() bool { return len(w.carrier.Reactions("c1")) == 1 })
	if got := w.carrier.Reactions("c1")[0]; got.Emoji != wave || w.on(message) != "Kim "+wave+"|Ada "+wave {
		t.Errorf("%+v, and there is %s", got, w.on(message))
	}
	if n := w.count("deliveries d JOIN events e ON e.id = d.event_id WHERE e.kind = 'reaction' AND NOT d.wakes"); n != 5 || w.count("events WHERE kind = 'reaction'") != 6 {
		t.Errorf("Ada is told of %d", n)
	}
}

// An agent has one on a message. One that does not arrive does not count, and what was
// there before does again.
func TestAnAgentReacts(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.carrier.Write("c1", im.Incoming{ID: "7", From: kim, Text: "Which colour?", At: start})
	w.until("it is heard", func() bool { return w.heard(w.ada) != "" })
	message := w.message(w.ada, "Which colour?")
	step := func(what, want string, told int, emoji ...string) {
		t.Helper()
		for _, e := range emoji {
			w.puts(w.ada, w.member[w.ada], w.home[w.ada], message, e)
			w.until(what+" was tried", func() bool {
				return w.count("im_outgoing WHERE reaction IS NOT NULL AND state IN ('waiting', 'sending') AND tries = 0") == 0 || w.count("im_outgoing WHERE reaction IS NOT NULL AND state = 'waiting' AND tries > 0") > 0
			})
		}
		w.passes(time.Second, what, func() bool { return w.count("im_outgoing WHERE state IN ('waiting', 'sending')") == 0 })
		if got, n := w.on(message), strings.Count(w.whats(w.ada), events.IMNotReacted); got != want || n != told {
			t.Errorf("%s: %q, told %d times", what, got, n)
		}
	}
	last := func() im.Reaction { all := w.carrier.Reactions("c1"); return all[len(all)-1] }

	step("the first", "Ada 👍", 0, "👍")
	if got, want := last(), (im.Reaction{To: "kim", Message: "7", Emoji: "👍"}); got != want {
		t.Errorf("%+v", got)
	}
	w.carrier.Answer(im.Answer{Outcome: im.Refused, Reason: im.ReasonEmoji})
	step("one that is refused", "Ada 👍", 1, "🎉")
	if told := w.told(w.ada); told[len(told)-1].Emoji != "🎉" || told[len(told)-1].Of.Event != message || told[len(told)-1].Reason != im.ReasonEmoji {
		t.Errorf("told %+v", told[len(told)-1])
	}
	w.carrier.Answer(im.Answer{Outcome: im.Unknown})
	step("one of which nobody knows", "Ada ❤️", 1, "❤️")
	if got := last(); !got.Again || got.Had != "reaction-0" || got.Emoji != "❤️" {
		t.Errorf("%+v", got)
	}
	n := len(w.carrier.Reactions("c1"))
	w.carrier.Answer(im.Answer{Outcome: im.NotNow})
	step("one in the place of another that never went", "Ada 👍", 1, "🎉", "👍")
	if got := last(); len(w.carrier.Reactions("c1")) != n+1 || got.Emoji != "👍" || got.Again {
		t.Errorf("%+v of %d", got, len(w.carrier.Reactions("c1")))
	}
	step("taken back", "", 1, "")
	if got := last(); got.Emoji != "" || got.Had == "" {
		t.Errorf("%+v", got)
	}
}

// In a group a reaction is one, however many accounts are told of it, and only from people
// the agents there may hear.
func TestReactionsInAGroup(t *testing.T) {
	t.Parallel()
	for _, one := range []struct {
		name string
		// apart says that each account has ids of its own, and silent that a reaction does not
		// tell in which group it is.
		apart, silent bool
	}{{"the same ids", false, true}, {"ids of each account's own", true, false}} {
		t.Run(one.name, func(t *testing.T) {
			w := newWorld(t)
			w.connect(w.ada, "pigeon", "p1", &kim)
			w.connect(w.bea, "pigeon", "p2", &kim)
			garden := im.Group{ID: "g1", Name: "Garden", Apart: one.apart}
			hand := func(m im.Incoming, id string) {
				for _, account := range []string{"p1", "p2"} {
					m, id := m, id
					if one.apart {
						id = account + id
					}
					if m.In = &garden; m.Reacted != nil {
						of := *m.Reacted
						if of.Message = id; one.silent {
							m.In = nil
						}
						m.Reacted = &of
					} else {
						m.ID = id
					}
					w.pigeon.Write(account, m)
				}
			}
			for _, account := range []string{"p1", "p2"} {
				w.pigeon.Write(account, imtest.Stands(garden, kim, true, start))
			}
			w.until("both are there", func() bool { return w.count("group_agents WHERE present") == 2 })
			said := func(text string, n int) int64 {
				t.Helper()
				m := im.Incoming{From: mira, Text: text, At: start.Add(time.Duration(n) * time.Second)}
				before := w.count("group_messages")
				hand(m, fmt.Sprint("m", n))
				w.until(text, func() bool { return w.count("group_messages") == before+2 })
				g, _ := w.group(w.ada)
				list, _, err := events.Before(t.Context(), w.pool, g.ID, 0, 1)
				w.must(err)
				return list[0].ID
			}
			first := said("Look.", 1)
			hand(reacts(mira, "", 2*time.Second, "🎉"), "m1")
			said("Nobody hears that.", 3)
			if got := w.on(first); got != "" {
				t.Errorf("before the group is allowed there is %q", got)
			}
			w.lets(w.ada, rooms.Allowed)
			w.lets(w.bea, rooms.Allowed)
			second := said("Again.", 4)
			hand(reacts(mira, "", 5*time.Second, "👍"), "m4")
			hand(reacts(kim, "", 6*time.Second, "❤"), "m4")
			hand(reacts(mira, "", 7*time.Second, "👍", "🎉"), "m4")
			said("Good.", 8)
			if got := w.on(second); got != "they 👍 🎉|Kim ❤️" || w.count("events WHERE kind = 'reaction'") != 3 {
				t.Errorf("there is %q, of %d", got, w.count("events WHERE kind = 'reaction'"))
			}
			if n := w.count("deliveries d JOIN events e ON e.id = d.event_id WHERE e.kind = 'reaction'"); n != 6 || w.wakesDue() != 0 {
				t.Errorf("told %d times, and %d wake", n, w.wakesDue())
			}
			// An agent's goes there by its own account, by the id that this has for the message.
			g, ada := w.group(w.ada)
			w.puts(w.ada, ada.Self.ID, g.ID, second, "🎉")
			w.until("it is sent", func() bool { return len(w.pigeon.Reactions("p1")) == 1 })
			want := im.Reaction{To: "g1", Group: true, Message: "m4", Emoji: "🎉"}
			if one.apart {
				want.Message = "p1m4"
			}
			if got := w.pigeon.Reactions("p1"); !slices.Equal(got, []im.Reaction{want}) || len(w.pigeon.Reactions("p2")) != 0 {
				t.Errorf("sent %+v", got)
			}
		})
	}
}
