package rpcapi_test

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/letterati/letterati/internal/agents"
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

	id := uuid.NewString()
	write := func(l *letterativ1.Letter, language string) connect.Code {
		_, err := api.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: l, About: "Dry wit.", Language: language, TimeZone: "Asia/Shanghai"}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	good := &letterativ1.Letter{To: "Ferney", Text: "Hello.\n\nAnd again.", Sign: "Kim", Place: "a train"}
	for name, code := range map[string]connect.Code{
		"no name":             write(&letterativ1.Letter{To: " \n", Text: "Hello."}, "en"),
		"a name of two lines": write(&letterativ1.Letter{To: "a\nb", Text: "Hello."}, "en"),
		"no word":             write(&letterativ1.Letter{To: "a", Text: " \n"}, "en"),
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
	if a.GetId() != id || a.GetName() != "Ferney" || a.GetAbout() != "Dry wit." || a.GetAwake() || a.Hue != nil || a.GetProblem() != nil {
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
	if _, err := people.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: uuid.NewString(), Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"})); err != nil {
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
		WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: uuid.NewString(), Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"})); err != nil {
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

// Two pages see the same: whom a letter went to, what is read, and whose
// model is whose.
func TestAPageHasSeveralAgents(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx := t.Context()
	people, talks := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix), letterativ1connect.NewConversationServiceClient(h, c.URL+rpcapi.Prefix)
	if _, err := c.pool.Exec(ctx, "INSERT INTO providers (id, credential, connected_at) VALUES ('openai', '', now())"); err != nil {
		t.Fatal(err)
	}
	own := &letterativ1.ChosenModel{Provider: "openai", Model: "m-1", Effort: proto.String("low")}
	first, second := uuid.NewString(), uuid.NewString()
	names := map[string]string{first: "Ferney", second: "Vera"}
	write := func(id string, model *letterativ1.ChosenModel) error {
		_, err := people.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: cmp.Or(names[id], "ferney"), Text: "Hello."}, Language: "en", Model: model}))
		return err
	}
	if err := write("nobody", nil); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("without an id: %v", err)
	}
	if err := write(second, &letterativ1.ChosenModel{Provider: "gemini", Model: "m"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("with a model that is not connected: %v", err)
	}
	for id, model := range map[string]*letterativ1.ChosenModel{first: nil, second: own} {
		if err := write(id, model); err != nil {
			t.Fatal(err)
		}
	}
	if err := write(uuid.NewString(), nil); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("another one who is called so: %v", err)
	}
	watched := c.watch(t, h)
	see := func(what string, true func(a, b *letterativ1.Agent) bool) {
		t.Helper()
		for watched.Receive() {
			all := watched.Msg().GetAgents()
			i := slices.IndexFunc(all, func(a *letterativ1.Agent) bool { return a.GetId() == first })
			if len(all) == 2 && true(all[i], all[1-i]) {
				return
			}
			if len(all) == 1 && i == 0 && true(all[0], nil) {
				return
			}
		}
		t.Fatalf("never: %s, %v", what, watched.Err())
	}
	see("a model of its own", func(a, b *letterativ1.Agent) bool {
		return a.Chat == nil && len(b.GetChat().GetModels()) == 1 && proto.Equal(b.GetChat().GetModels()[0], own)
	})
	models := letterativ1connect.NewModelServiceClient(h, c.URL+rpcapi.Prefix)
	set := func(id string, model *letterativ1.ChosenModel) connect.Code {
		req := &letterativ1.SetModelsRequest{AgentId: &id, Usage: "chat"}
		if model != nil {
			req.List = &letterativ1.ModelList{Models: []*letterativ1.ChosenModel{model}}
		}
		_, err := models.SetModels(ctx, connect.NewRequest(req))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	if a, b := set(first, own), set(second, nil); a != 0 || b != 0 {
		t.Fatal(a, b)
	}
	see("the other way round", func(a, b *letterativ1.Agent) bool { return a.Chat != nil && b.Chat == nil })
	if code := set(uuid.NewString(), own); code != connect.CodeInvalidArgument {
		t.Errorf("a model for nobody: %v", code)
	}
	speak := func(id, language string) connect.Code {
		_, err := people.SetLanguage(ctx, connect.NewRequest(&letterativ1.SetLanguageRequest{AgentId: id, Language: language}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	if code := speak(first, "zh-Hans"); code != 0 {
		t.Fatal(code)
	}
	see("a language of its own", func(a, b *letterativ1.Agent) bool { return a.GetLanguage() == "zh-Hans" && b.GetLanguage() == "en" })
	if a, b, c := speak(first, "xx"), speak("", "en"), speak(uuid.NewString(), "en"); a != connect.CodeInvalidArgument || b != connect.CodeInvalidArgument || c != connect.CodeFailedPrecondition {
		t.Errorf("an unknown language %v, all agents %v, nobody %v", a, b, c)
	}
	if code := set(first, &letterativ1.ChosenModel{Provider: "gemini", Model: "m"}); code != connect.CodeFailedPrecondition {
		t.Errorf("a model that is not connected: %v", code)
	}
	if _, err := models.Disconnect(ctx, connect.NewRequest(&letterativ1.DisconnectRequest{Provider: "openai"})); err != nil {
		t.Fatal(err)
	}
	see("its own as it was, though not connected", func(a, _ *letterativ1.Agent) bool { return a.Chat != nil })
	if code := set(first, nil); code != 0 {
		t.Fatal(code)
	}
	see("the default again", func(a, _ *letterativ1.Agent) bool { return a.Chat == nil })

	var event int64
	var room string
	if err := c.pool.QueryRow(ctx, `INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz)
		SELECT 'say', 'message', m.conversation_id, m.id, '{"text":"Well."}', now(), '' FROM members m WHERE m.person_id = $1
		RETURNING id, conversation_id`, first).Scan(&event, &room); err != nil {
		t.Fatal(err)
	}
	c.ring.Ring()
	see("something unread", func(a, b *letterativ1.Agent) bool { return a.GetUnread() == 1 && b.GetUnread() == 0 })
	if _, err := talks.MarkRead(ctx, connect.NewRequest(&letterativ1.MarkReadRequest{ConversationId: room, EventId: event})); err != nil {
		t.Fatal(err)
	}
	see("all read", func(a, _ *letterativ1.Agent) bool { return a.GetUnread() == 0 })

	// A page changes an agent as it knows it. The words may be the same again,
	// but nothing is written over what it does not know.
	if _, err := c.pool.Exec(ctx, "UPDATE agents SET awake_at = now() WHERE person_id = $1", first); err != nil {
		t.Fatal(err)
	}
	change := func(id, name string, version int32) connect.Code {
		_, err := people.Change(ctx, connect.NewRequest(&letterativ1.ChangeRequest{AgentId: id, Name: name, About: "Dry wit.", UserName: "Wren", Version: version}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	if a, b, c := change(first, "Voltaire", 1), change(first, "Voltaire", 1), change(first, "Candide", 1); a != 0 || b != 0 || c != connect.CodeAborted {
		t.Errorf("a change %v, once more %v, and one from before %v", a, b, c)
	}
	if a, b, c := change("nobody", "Ada", 1), change(first, "", 2), change(second, "Ada", 1); a != connect.CodeInvalidArgument || b != connect.CodeInvalidArgument || c != connect.CodeFailedPrecondition {
		t.Errorf("nobody %v, no name %v, asleep %v", a, b, c)
	}
	see("another name", func(a, _ *letterativ1.Agent) bool {
		return a.GetName() == "Voltaire" && a.GetUserName() == "Wren" && a.GetVersion() == 2
	})
	if all, err := people.ListVersions(ctx, connect.NewRequest(&letterativ1.ListVersionsRequest{AgentId: first})); err != nil || len(all.Msg.GetVersions()) != 2 || all.Msg.GetVersions()[1].GetName() != "Ferney" {
		t.Errorf("versions %v, %v", all, err)
	}
	if said, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room})); err != nil {
		t.Error(err)
	} else if last := said.Msg.GetEvents()[len(said.Msg.GetEvents())-1]; last.GetNamed().GetFrom() != "Ferney" || last.GetNamed().GetTo() != "Voltaire" || last.GetAgentId() != "" {
		t.Errorf("the page hears %v", last)
	}

	if code := change(first, "vera", 2); code != connect.CodeAlreadyExists {
		t.Errorf("another's name: %v", code)
	}
	handle := func(id, handle string) connect.Code {
		_, err := people.Change(ctx, connect.NewRequest(&letterativ1.ChangeRequest{AgentId: id, Name: "Voltaire", About: "Dry wit.", UserName: "Wren", Version: 2, Handle: &handle}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	if a, b, c, d, e := handle("nobody", "a"), handle(second, "a"), handle(first, "a b"), handle(first, "new"), handle(first, "vera"); a != connect.CodeInvalidArgument || b != connect.CodeFailedPrecondition || c != connect.CodeInvalidArgument || d != connect.CodeOutOfRange || e != connect.CodeAlreadyExists {
		t.Errorf("a handle for nobody %v, asleep %v, of two words %v, reserved %v, another's name %v", a, b, c, d, e)
	}
	if code := handle(first, "volt"); code != 0 {
		t.Errorf("a handle: %v", code)
	}
	see("a handle", func(a, b *letterativ1.Agent) bool {
		return a.GetHandle() == "volt" && b.GetHandle() == "" && a.GetVersion() == 2
	})

	pause := func(id string) connect.Code {
		_, err := people.Pause(ctx, connect.NewRequest(&letterativ1.PauseRequest{AgentId: id}))
		return connect.CodeOf(err)
	}
	resume := func(id string) connect.Code {
		_, err := people.Resume(ctx, connect.NewRequest(&letterativ1.ResumeRequest{AgentId: id}))
		return connect.CodeOf(err)
	}
	for _, do := range []func(string) connect.Code{pause, resume} {
		if a, b := do("nobody"), do(second); a != connect.CodeInvalidArgument || b != connect.CodeFailedPrecondition {
			t.Errorf("nobody %v, asleep %v", a, b)
		}
	}
	pause(first)
	see("it is away", func(a, b *letterativ1.Agent) bool { return a.GetDormantSince() != nil && b.GetDormantSince() == nil })
	resume(first)
	see("it is back", func(a, _ *letterativ1.Agent) bool { return a.GetDormantSince() == nil })
	if said, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room})); err != nil {
		t.Error(err)
	} else if last := said.Msg.GetEvents()[len(said.Msg.GetEvents())-2:]; last[0].GetPaused() != first || last[1].GetResumed() != first || last[1].GetAgentId() != "" {
		t.Errorf("the page hears %v", last)
	}

	goodbye := func(id, text string) connect.Code {
		_, err := people.SayGoodbye(ctx, connect.NewRequest(&letterativ1.SayGoodbyeRequest{AgentId: id, Text: text}))
		return connect.CodeOf(err)
	}
	meet := func(id string) connect.Code {
		_, err := people.Meet(ctx, connect.NewRequest(&letterativ1.MeetRequest{AgentId: id}))
		return connect.CodeOf(err)
	}
	if a, b, c := goodbye("nobody", ""), goodbye(second, ""), goodbye(first, strings.Repeat("a", 50_001)); a != connect.CodeInvalidArgument || b != connect.CodeFailedPrecondition || c != connect.CodeInvalidArgument {
		t.Errorf("goodbye to nobody %v, asleep %v, too long %v", a, b, c)
	}
	if a, b := meet("nobody"), meet(second); a != connect.CodeInvalidArgument || b != connect.CodeFailedPrecondition {
		t.Errorf("met nobody %v, asleep %v", a, b)
	}
	goodbye(first, "Farewell.")
	see("it is saying goodbye", func(a, _ *letterativ1.Agent) bool { return a.GetGoodbyeAt() != nil && a.GetDormantSince() == nil })
	if _, err := agents.New(c.pool, c.clock, c.ring).EndGoodbye(ctx, uuid.MustParse(first), agents.Unable); err != nil {
		t.Fatal(err)
	}
	see("they have parted", func(a, _ *letterativ1.Agent) bool { return a.GetGoodbyeAt() != nil && a.GetDormantSince() != nil })
	meet(first)
	see("they have met", func(a, _ *letterativ1.Agent) bool { return a.GetGoodbyeAt() == nil && a.GetDormantSince() == nil })
	if said, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room})); err != nil {
		t.Error(err)
	} else if last := said.Msg.GetEvents()[len(said.Msg.GetEvents())-3:]; last[0].GetMessage().GetText() != "Farewell." || last[1].GetParted() != first || last[2].GetMet() != first {
		t.Errorf("the page hears %v", last)
	}

	withdraw := func() connect.Code {
		_, err := people.WithdrawLetter(ctx, connect.NewRequest(&letterativ1.WithdrawLetterRequest{AgentId: second}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	if code := withdraw(); code != connect.CodeFailedPrecondition {
		t.Errorf("a letter on its way: %v", code)
	}
	if _, err := c.pool.Exec(ctx, "UPDATE members SET problem = '{}' WHERE person_id = $1", second); err != nil {
		t.Fatal(err)
	}
	if a, b := withdraw(), withdraw(); a != 0 || b != 0 {
		t.Errorf("one that came back: %v, and again: %v", a, b)
	}
	see("it is gone", func(_, b *letterativ1.Agent) bool { return b == nil })
}

// Pages hear nothing of a nap, and do not ask for it again either.
func TestNoPageHearsOfANap(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx := t.Context()
	if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
		WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: uuid.NewString(), Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	var nap int64
	if err := c.pool.QueryRow(ctx, `INSERT INTO events (request_id, kind, payload, occurred_at, tz) VALUES ('nap:1', 'nap', '{"text":"Rest."}', now(), '') RETURNING id`).Scan(&nap); err != nil {
		t.Fatal(err)
	}
	var room string
	if err := c.pool.QueryRow(ctx, "SELECT main_conversation_id FROM agents").Scan(&room); err != nil {
		t.Fatal(err)
	}
	listed, err := letterativ1connect.NewConversationServiceClient(h, c.URL+rpcapi.Prefix).ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room}))
	if err != nil || len(listed.Msg.GetEvents()) != 1 {
		t.Errorf("listed %v %v", listed, err)
	}
	start := int64(0)
	watch, err := letterativ1connect.NewSystemServiceClient(h, c.URL+rpcapi.Prefix).Watch(ctx, connect.NewRequest(&letterativ1.WatchRequest{After: &start}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = watch.Close() }()
	if !watch.Receive() || len(watch.Msg().GetEvents()) != 1 || watch.Msg().GetEvents()[0].GetLetter() == nil || watch.Msg().GetLastEvent() != nap {
		t.Errorf("told %v %v", watch.Msg(), watch.Err())
	}
}
