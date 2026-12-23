package rpcapi_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// No runner is at work here, so the letter lies there and nobody reads it.
func TestPagesHearOfALetterAtOnce(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix)
	watched := c.watch(t, h)
	if !watched.Receive() || len(watched.Msg().GetAgents()) != 0 {
		t.Fatalf("at first %v %v", watched.Msg(), watched.Err())
	}

	write := func(l *letterativ1.Letter, language string) connect.Code {
		_, err := api.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{Letter: l, About: "Dry wit.", Language: language, TimeZone: "Asia/Shanghai"}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	good := &letterativ1.Letter{To: "Ferney", Text: "Hello.\n\nAnd again.", Sign: "Kim", Place: "a train"}
	for name, code := range map[string]connect.Code{
		"no name":             write(&letterativ1.Letter{To: " \n"}, "en"),
		"a name of two lines": write(&letterativ1.Letter{To: "a\nb"}, "en"),
		"a book":              write(&letterativ1.Letter{To: "a", Text: strings.Repeat("x", 50_001)}, "en"),
		"an unknown language": write(good, "xx"),
	} {
		if code != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, code)
		}
	}
	if code := write(good, "en"); code != 0 {
		t.Fatal(code)
	}
	if code := write(good, "en"); code != connect.CodeFailedPrecondition {
		t.Errorf("twice: %v", code)
	}
	if !watched.Receive() || len(watched.Msg().GetAgents()) != 1 {
		t.Fatalf("then %v %v", watched.Msg(), watched.Err())
	}
	a := watched.Msg().GetAgents()[0]
	if a.GetName() != "Ferney" || a.GetAbout() != "Dry wit." || a.GetAwake() || a.Hue != nil || a.GetProblem() != nil {
		t.Errorf("agent %v", a)
	}

	if len(watched.Msg().GetEvents()) != 1 {
		t.Fatalf("events %v", watched.Msg().GetEvents())
	}
	e := watched.Msg().GetEvents()[0]
	if e.GetConversationId() != a.GetMainConversationId() {
		t.Errorf("in %s", e.GetConversationId())
	}
	if l := e.GetLetter(); e.GetAgentId() != "" || e.GetTimeZone() != "Asia/Shanghai" || l.GetText() != good.GetText() || l.GetSign() != "Kim" || l.GetPlace() != "a train" {
		t.Errorf("event %v", e)
	}
}

func TestAPageReadsAndSpeaks(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx := t.Context()
	people, talks := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix), letterativ1connect.NewConversationServiceClient(h, c.URL+rpcapi.Prefix)
	if _, err := people.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{Letter: &letterativ1.Letter{To: "Ferney"}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	var room string
	if err := c.pool.QueryRow(ctx, "SELECT main_conversation_id FROM agents").Scan(&room); err != nil {
		t.Fatal(err)
	}
	say := func(id, text string) error {
		_, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{ConversationId: room, Id: id, Text: text, TimeZone: "Asia/Shanghai"}))
		return err
	}
	if err := say(uuid.NewString(), "Too early."); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("to one that sleeps: %v", err)
	}
	if _, err := c.pool.Exec(ctx, "UPDATE agents SET awake_at = now()"); err != nil {
		t.Fatal(err)
	}
	for id, text := range map[string]string{"": "Hello.", uuid.NewString(): " "} {
		if err := say(id, text); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%q %q: %v", id, text, err)
		}
	}
	// With the letter, 100 events: the latest 60 come at once.
	var ids []string
	for i := range 99 {
		ids = append(ids, uuid.NewString())
		if err := say(ids[i], fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	end, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room}))
	if err != nil {
		t.Fatal(err)
	}
	latest := end.Msg.GetEvents()
	if len(latest) != 60 || !end.Msg.GetMore() || latest[59].GetSentId() != ids[98] || latest[59].GetMessage().GetText() != "98" {
		t.Fatalf("%d events, more: %v", len(latest), end.Msg.GetMore())
	}
	before, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room, Before: latest[0].GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	if got := before.Msg.GetEvents(); len(got) != 40 || before.Msg.GetMore() || got[0].GetLetter().GetTo() != "Ferney" || got[0].GetSentId() != "" || got[39].GetSentId() != ids[38] {
		t.Errorf("before them %d, more: %v", len(got), before.Msg.GetMore())
	}
	// A page that was away hears all it missed.
	back, err := letterativ1connect.NewSystemServiceClient(h, c.URL+rpcapi.Prefix).Watch(ctx, connect.NewRequest(&letterativ1.WatchRequest{After: &before.Msg.GetEvents()[0].Id}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = back.Close() }()
	var missed []string
	for len(missed) < 99 && back.Receive() {
		for _, e := range back.Msg().GetEvents() {
			missed = append(missed, e.GetSentId())
		}
	}
	if !slices.Equal(missed, ids) || back.Msg().GetLastEvent() != latest[59].GetId() {
		t.Errorf("missed %d, %v", len(missed), back.Err())
	}
}

// Two that speak at once are both heard, in the order of the ids.
func TestNothingSaidAtTheSameTimeIsMissed(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second) // one that is missed never comes
	defer cancel()
	if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
		WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{Letter: &letterativ1.Letter{To: "Ferney"}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	var room string
	if err := c.pool.QueryRow(ctx, "UPDATE agents SET awake_at = now() RETURNING main_conversation_id").Scan(&room); err != nil {
		t.Fatal(err)
	}
	talks := letterativ1connect.NewConversationServiceClient(h, c.URL+rpcapi.Prefix)
	start := int64(0)
	watch, err := letterativ1connect.NewSystemServiceClient(h, c.URL+rpcapi.Prefix).Watch(ctx, connect.NewRequest(&letterativ1.WatchRequest{After: &start}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = watch.Close() }()
	const speakers, each = 8, 10
	var all sync.WaitGroup
	for range speakers {
		all.Go(func() {
			for range each {
				if _, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{ConversationId: room, Id: uuid.NewString(), Text: "Me!"})); err != nil {
					t.Error(err)
				}
			}
		})
	}
	last, seen := int64(0), 0
	for seen < 1+speakers*each && watch.Receive() {
		for _, e := range watch.Msg().GetEvents() {
			if e.GetId() <= last {
				t.Errorf("%d after %d", e.GetId(), last)
			}
			last = e.GetId()
			seen++
		}
	}
	all.Wait()
	if watch.Err() != nil {
		t.Errorf("saw %d: %v", seen, watch.Err())
	}
}
