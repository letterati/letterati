package rpcapi_test

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/tests3"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// Nobody is at work here: what a page is told of a room is all from the user.
func TestAPageHasRooms(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, url := t.Context(), c.URL+rpcapi.Prefix
	people, talks, places := letterativ1connect.NewAgentServiceClient(h, url), letterativ1connect.NewConversationServiceClient(h, url), letterativ1connect.NewRoomServiceClient(h, url)
	ada, bea := uuid.NewString(), uuid.NewString()
	for name, id := range map[string]string{"Ada": ada, "Bea": bea} {
		if _, err := people.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
	}
	id := uuid.NewString()
	open := func(id, text string, with ...string) connect.Code {
		_, err := places.Open(ctx, connect.NewRequest(&letterativ1.OpenRequest{Id: id, AgentIds: with, Text: text, TimeZone: "Asia/Shanghai"}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	if code := open(id, "Hello.", ada); code != connect.CodeFailedPrecondition {
		t.Errorf("with one that sleeps: %v", code)
	}
	if _, err := c.pool.Exec(ctx, "UPDATE agents SET awake_at = now()"); err != nil {
		t.Fatal(err)
	}
	watched := c.watch(t, h)
	see := func(what string, true func([]*letterativ1.Room, []*letterativ1.Event) bool) {
		t.Helper()
		for watched.Receive() {
			if true(watched.Msg().GetRooms(), watched.Msg().GetEvents()) {
				return
			}
		}
		t.Fatalf("never: %s, %v", what, watched.Err())
	}
	if a, b, d := open("x", "Hello.", ada), open(id, " ", ada), open(id, "Hello."); a != connect.CodeInvalidArgument || b != connect.CodeInvalidArgument || d != connect.CodeFailedPrecondition {
		t.Errorf("not a room: %v %v %v", a, b, d)
	}
	for range 2 {
		if code := open(id, "Hello.", ada); code != 0 {
			t.Fatal(code)
		}
	}
	see("the room", func(rooms []*letterativ1.Room, all []*letterativ1.Event) bool {
		if len(rooms) != 1 || len(all) != 1 {
			return false
		}
		r, e := rooms[0], all[0]
		if r.GetId() != id || r.GetTopic() != "Hello." || len(r.GetMembers()) != 1 || r.GetMembers()[0].GetAgentId() != ada || r.GetUnread() != 0 || r.GetNextAt() == nil ||
			e.GetSentId() != id || e.GetConversationId() != id || e.GetMessage().GetText() != "Hello." || len(e.GetMessage().GetTo()) != 0 {
			t.Errorf("room %v, event %v", r, e)
		}
		return true
	})
	if _, err := places.Invite(ctx, connect.NewRequest(&letterativ1.InviteRequest{RoomId: id, AgentId: bea})); err != nil {
		t.Fatal(err)
	}
	see("who came in", func(rooms []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 1 && all[0].GetJoined() == bea && all[0].GetAgentId() == "" && len(rooms[0].GetMembers()) == 2
	})
	if _, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{ConversationId: id, Id: uuid.NewString(), Text: "Bea?", To: []string{bea}})); err != nil {
		t.Fatal(err)
	}
	see("whom it is for", func(_ []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 1 && slices.Equal(all[0].GetMessage().GetTo(), []string{bea}) && !all[0].GetMessage().GetToUser()
	})
	turn := func(who string) error {
		_, err := places.SetRecipient(ctx, connect.NewRequest(&letterativ1.SetRecipientRequest{RoomId: id, MemberId: who}))
		return err
	}
	if err := turn(bea); err != nil {
		t.Fatal(err)
	}
	see("whom one speaks to", func(rooms []*letterativ1.Room, _ []*letterativ1.Event) bool {
		return len(rooms) == 1 && rooms[0].GetRecipient() == bea && rooms[0].GetUnseen()[ada] == 2 && rooms[0].GetUnseen()[bea] == 1
	})
	for _, who := range []string{uuid.NewString(), "x"} {
		if code := connect.CodeOf(turn(who)); code != connect.CodeFailedPrecondition && code != connect.CodeInvalidArgument {
			t.Errorf("speaking to %s: %v", who, code)
		}
	}
	if _, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{ConversationId: id, Id: uuid.NewString(), Text: "Both.", ToAll: true})); err != nil {
		t.Fatal(err)
	}
	see("that it is for all", func(rooms []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 1 && all[0].GetMessage().GetToAll() && len(all[0].GetMessage().GetTo()) == 0 && rooms[0].GetRecipient() == bea
	})
	nudge := func(who, own string) error {
		_, err := places.Nudge(ctx, connect.NewRequest(&letterativ1.NudgeRequest{RoomId: id, MemberId: who, Id: own, TimeZone: "Asia/Shanghai"}))
		return err
	}
	own := uuid.NewString()
	for range 2 {
		if err := nudge(ada, own); err != nil {
			t.Fatal(err)
		}
	}
	see("a nudge", func(_ []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 1 && all[0].GetNudged() == ada && all[0].GetAgentId() == "" && all[0].GetSentId() == ""
	})
	if code := connect.CodeOf(nudge(uuid.NewString(), uuid.NewString())); code != connect.CodeFailedPrecondition {
		t.Errorf("nudging somebody else: %v", code)
	}
	if code := connect.CodeOf(nudge(ada, "x")); code != connect.CodeInvalidArgument {
		t.Errorf("a nudge without an id: %v", code)
	}
	list := func() []*letterativ1.Event {
		res, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: id}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetEvents()
	}
	before := list()
	first := before[slices.IndexFunc(before, func(e *letterativ1.Event) bool { return e.GetMessage().GetText() == "Hello." })].GetId()
	put := func(room, emoji string, event int64) connect.Code {
		_, err := talks.SetReaction(ctx, connect.NewRequest(&letterativ1.SetReactionRequest{ConversationId: room, EventId: event, Emoji: emoji, On: true, TimeZone: "Asia/Shanghai"}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	if a, b, d := put(id, "👍", first), put(id, "x", first), put(uuid.NewString(), "👍", first); a != 0 || b != connect.CodeInvalidArgument || d != connect.CodeNotFound {
		t.Errorf("reacting: %v %v %v", a, b, d)
	}
	liked := func(all []*letterativ1.Reaction) bool {
		return len(all) == 1 && all[0].GetAgentId() == "" && slices.Equal(all[0].GetEmoji(), []string{"👍"})
	}
	see("a reaction", func(_ []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 1 && all[0].GetReacted().GetEventId() == first && liked(all[0].GetReacted().GetReactions())
	})
	if now := list(); len(now) != len(before) || !slices.ContainsFunc(now, func(e *letterativ1.Event) bool { return e.GetId() == first && liked(e.GetReactions()) }) {
		t.Errorf("listed %v", now)
	}
	// A custom one is of the library of an agent that is there, and says nothing of whose.
	file := uuid.MustParse(c.send(t, h, "wave.png", tests3.PNG(6, 4)).GetId())
	if _, err := (&stickers.Library{Clock: clock.Real{}}).Add(ctx, c.pool, uuid.MustParse(ada), stickers.New{
		Name: "wave", File: file, Is: events.Sticker{Format: events.StickerStatic, Emoji: "👋", Platform: "telegram", EmojiID: "7"},
	}, 0); err != nil {
		t.Fatal(err)
	}
	if a, b := put(id, `<emoji id="7"></emoji>`, first), put(id, `<emoji id="8"></emoji>`, first); a != 0 || b != connect.CodeInvalidArgument {
		t.Errorf("reacting with custom emoji: %v %v", a, b)
	}
	for _, e := range list() {
		if e.GetId() != first {
			continue
		}
		if on := e.GetReactions(); len(on) != 1 || !slices.Equal(on[0].GetEmoji(), []string{"👍", `<emoji id="7">👋</emoji>`}) || len(on[0].GetFiles()) != 1 || on[0].GetFiles()[0].GetSticker().GetEmojiId() != "7" || on[0].GetFiles()[0].GetSticker().GetName() != "" {
			t.Errorf("there is %v", on)
		}
	}
	if _, err := places.Rename(ctx, connect.NewRequest(&letterativ1.RenameRequest{RoomId: id, Topic: "Paint"})); err != nil {
		t.Fatal(err)
	}
	see("its name", func(rooms []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 1 && all[0].GetRenamed() == "Paint" && rooms[0].GetTopic() == "Paint"
	})
	if _, err := places.Rename(ctx, connect.NewRequest(&letterativ1.RenameRequest{RoomId: id, Topic: strings.Repeat("x", 81)})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a long name: %v", err)
	}
	if _, err := places.Remove(ctx, connect.NewRequest(&letterativ1.RemoveRequest{RoomId: id, MemberId: bea})); err != nil {
		t.Fatal(err)
	}
	see("who is out", func(rooms []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 1 && all[0].GetRemoved() == bea && len(rooms[0].GetMembers()) == 1
	})
	// Somebody is at work on what was said.
	if _, err := c.pool.Exec(ctx, "UPDATE deliveries d SET state = 'seen' FROM members m WHERE m.id = d.member_id AND m.conversation_id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := places.Stop(ctx, connect.NewRequest(&letterativ1.StopRequest{RoomId: id})); err != nil {
		t.Fatal(err)
	}
	see("a stop", func(rooms []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 1 && all[0].GetStopped() && rooms[0].GetNextAt() == nil
	})
	// What agents do there: one names the user, one tells itself something.
	if _, err := c.pool.Exec(ctx, `INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz)
		SELECT x.kind, x.kind, a.conversation_id, a.id, x.payload, now(), ''
		FROM members a JOIN members u ON u.conversation_id = a.conversation_id JOIN persons p ON p.id = u.person_id AND p.kind = 'user',
			LATERAL (VALUES (1, 'message', jsonb_build_object('text', 'Kim?', 'to', jsonb_build_array(u.id))), (2, 'pass', '{"text":"Blue.","to_main":true}'::jsonb)) x (n, kind, payload)
		WHERE a.person_id = $1 AND a.conversation_id = $2 ORDER BY x.n`, ada, id); err != nil {
		t.Fatal(err)
	}
	c.ring.Ring()
	see("what agents say", func(rooms []*letterativ1.Room, all []*letterativ1.Event) bool {
		return len(all) == 2 && all[0].GetMessage().GetToUser() && len(all[0].GetMessage().GetTo()) == 0 && all[0].GetAgentId() == ada &&
			all[1].GetPass().GetText() == "Blue." && all[1].GetPass().GetToMain() && rooms[0].GetUnread() == 1
	})
	if _, err := places.Archive(ctx, connect.NewRequest(&letterativ1.ArchiveRequest{RoomId: id})); err != nil {
		t.Fatal(err)
	}
	see("it is put away", func(rooms []*letterativ1.Room, _ []*letterativ1.Event) bool { return len(rooms) == 0 })
	if list, err := places.ListArchived(ctx, connect.NewRequest(&letterativ1.ListArchivedRequest{})); err != nil || len(list.Msg.GetRooms()) != 1 || list.Msg.GetRooms()[0].GetId() != id {
		t.Errorf("archived %v %v", list, err)
	}
	if code := connect.CodeOf(nudge(ada, uuid.NewString())); code != connect.CodeFailedPrecondition {
		t.Errorf("nudging in an archived room: %v", code)
	}
	if _, err := places.Stop(ctx, connect.NewRequest(&letterativ1.StopRequest{RoomId: uuid.NewString()})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("no such room: %v", err)
	}
}
