package rpcapi_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// Two pages are open, and one of them is told to make the sound. Of one for a coding
// agent both are told, and one that asks gets it.
func TestOnePageIsAskedForASound(t *testing.T) {
	c := serve(t)
	running, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { defer close(over); c.pages.Run(running) }()
	t.Cleanup(func() { stop(); <-over })
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewSystemServiceClient(h, c.URL+rpcapi.Prefix)
	ferney := uuid.NewString()
	if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
		WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: ferney, Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"})); err != nil {
		t.Fatal(err)
	}

	report := func(r *letterativ1.ReportPageRequest) error {
		_, err := api.ReportPage(ctx, connect.NewRequest(r))
		return err
	}
	if err := report(&letterativ1.ReportPageRequest{PageId: "mine"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a page without an id: %v", err)
	}
	type told struct {
		stream *connect.ServerStreamForClient[letterativ1.WatchResponse]
		idle   int64
	}
	pages := map[string]*told{uuid.NewString(): {idle: 9_000}, uuid.NewString(): {idle: 3_000}}
	for id, p := range pages {
		if err := report(&letterativ1.ReportPageRequest{PageId: id, Number: 1, Visible: true, Uses: 1, IdleMs: p.idle, MessageSounds: true}); err != nil {
			t.Fatal(err)
		}
		var err error
		if p.stream, err = api.Watch(ctx, connect.NewRequest(&letterativ1.WatchRequest{PageId: id})); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.stream.Close() })
		if !p.stream.Receive() || p.stream.Msg().GetMessageSound() {
			t.Fatalf("it begins with %v, %v", p.stream.Msg(), p.stream.Err())
		}
	}
	if !c.pages.Present() {
		t.Fatal("nobody is there")
	}
	// The guard, the two streams and whoever listens for sounds.
	for c.clock.Waiters() < 4 {
		time.Sleep(time.Millisecond)
	}
	says := func(text string) {
		t.Helper()
		if _, err := c.pool.Exec(ctx, `INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz)
			SELECT $1, 'message', a.main_conversation_id, m.id, jsonb_build_object('text', $1::text), now(), ''
			FROM agents a JOIN members m ON m.person_id = a.person_id AND m.conversation_id = a.main_conversation_id`, text); err != nil {
			t.Fatal(err)
		}
		c.ring.Ring()
	}
	says("first")
	for deadline := time.Now().Add(10 * time.Second); c.pages.Sound().Number == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no sound")
		}
	}
	says("second") // right after the first, so without a sound
	for id, p := range pages {
		sounds := 0
		for second := false; !second; {
			if !p.stream.Receive() {
				t.Fatal(p.stream.Err())
			}
			if p.stream.Msg().GetMessageSound() {
				sounds++
			}
			for _, e := range p.stream.Msg().GetEvents() {
				second = second || e.GetMessage().GetText() == "second"
			}
		}
		want := 0
		if p.idle == 3_000 {
			want = 1
		}
		if sounds != want {
			t.Errorf("page %s, used %d ms ago, was asked %d times", id, p.idle, sounds)
		}
	}

	room, coding := uuid.New(), uuid.New()
	if _, err := c.pool.Exec(ctx, `WITH r AS (INSERT INTO conversations (id, topic, created_at) VALUES ($1, 'Paint', now())),
			a AS (INSERT INTO coding_agents (id, vendor, space_name, directory, model, effort, permission, language, created_at) VALUES ($2, 'codex', 'Laptop', '/work', '', '', 'config', 'en', now())),
			m AS (INSERT INTO members (id, conversation_id, coding_agent_id, joined_at) VALUES (gen_random_uuid(), $1, $2, now()))
		INSERT INTO coding_requests (id, coding_agent_id, body, asked_at) VALUES (gen_random_uuid(), $2, '{}', now())`, room, coding); err != nil {
		t.Fatal(err)
	}
	c.ring.Ring()
	var sound *letterativ1.CodingSound
	for _, p := range pages {
		for len(p.stream.Msg().GetCodingSounds()) == 0 {
			if !p.stream.Receive() {
				t.Fatal(p.stream.Err())
			}
		}
		if sound = p.stream.Msg().GetCodingSounds()[0]; !sound.GetNeedsUser() {
			t.Error("a request for approval sounds as if something was done")
		}
	}
	// It is chosen from those that asked half a second after it was told of. Whichever of
	// that and the question comes first, one page is all there is.
	c.clock.Advance(500 * time.Millisecond)
	for _, want := range []bool{true, false} {
		res, err := api.ClaimCodingSound(ctx, connect.NewRequest(&letterativ1.ClaimCodingSoundRequest{Id: sound.GetId(), IdleMs: 3_000}))
		if err != nil || res.Msg.GetGranted() != want {
			t.Errorf("the page is to make the sound: %v, %v", res.Msg.GetGranted(), err)
		}
	}
}

// Live updates ride on Watch as lightweight live_only delta frames, coalesce rapid
// appends, and clear cleanly when finished.
func TestWatchStreamsLiveDeltas(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	stream := c.watch(t, h)
	t.Cleanup(func() { _ = stream.Close() })
	if !stream.Receive() || stream.Msg().GetLiveOnly() {
		t.Fatalf("first frame: %v, %v", stream.Msg(), stream.Err())
	}

	room, author, turn := uuid.New(), uuid.New(), uuid.New()
	c.live.Apply(live.Update{Conversation: room, Author: author, Turn: turn, Key: "r1", Kind: live.Thought, Text: "Hello"})
	if !stream.Receive() {
		t.Fatal(stream.Err())
	}
	msg := stream.Msg()
	if !msg.GetLiveOnly() || len(msg.GetLive()) != 1 || msg.GetLive()[0].GetDelta() || msg.GetLive()[0].GetText() != "Hello" {
		t.Fatalf("first live frame: %+v", msg)
	}

	// Rapid appends within liveInterval coalesce into one delta frame once the interval elapses.
	c.live.Apply(live.Update{Conversation: room, Author: author, Turn: turn, Key: "r1", Kind: live.Thought, Text: " world"})
	c.live.Apply(live.Update{Conversation: room, Author: author, Turn: turn, Key: "r1", Kind: live.Thought, Text: "!"})
	for c.clock.Waiters() < 3 { // guard + watch heartbeat + live throttle
		time.Sleep(time.Millisecond)
	}
	c.clock.Advance(150 * time.Millisecond)
	if !stream.Receive() {
		t.Fatal(stream.Err())
	}
	msg = stream.Msg()
	if !msg.GetLiveOnly() || len(msg.GetLive()) != 1 || !msg.GetLive()[0].GetDelta() || msg.GetLive()[0].GetText() != " world!" {
		t.Fatalf("delta frame: %+v", msg)
	}

	// Ending the item clears it immediately.
	c.live.ClearTurn(turn)
	if !stream.Receive() {
		t.Fatal(stream.Err())
	}
	msg = stream.Msg()
	if !msg.GetLiveOnly() || len(msg.GetLive()) != 1 || !msg.GetLive()[0].GetEnded() || msg.GetLive()[0].GetKey() != "r1" {
		t.Fatalf("clear frame: %+v", msg)
	}
}
