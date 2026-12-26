package rpcapi_test

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// No machine is there: what a page is told is what the database has.
func TestAPageHasCodingAgents(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, url := t.Context(), c.URL+rpcapi.Prefix
	coding, talks, places := letterativ1connect.NewCodingAgentServiceClient(h, url), letterativ1connect.NewConversationServiceClient(h, url), letterativ1connect.NewRoomServiceClient(h, url)
	machine, agent, room, user, member, turn, asked := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := c.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec("INSERT INTO spaces (id, name, kind, config, private_key, created_at) VALUES ($1, 'Laptop', 'ssh', '{}', '', $2)", machine, start)
	exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'user', 'Kim', $2)", user, start)
	exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, 'The door', $2)", room, start)
	exec("INSERT INTO coding_agents (id, vendor, space_id, space_name, directory, model, effort, permission, language, created_at) VALUES ($1, 'claude', $2, 'Old name', '/work', 'm', '', 'open', 'en', $3)", agent, machine, start)
	exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES (gen_random_uuid(), $1, $2, $3)", room, user, start)
	exec("INSERT INTO members (id, conversation_id, coding_agent_id, joined_at) VALUES ($1, $2, $3, $4)", member, room, agent, start)
	exec("INSERT INTO coding_turns (id, coding_agent_id, model, effort, permission, state, started_at) VALUES ($1, $2, 'm', 'high', 'open', 'running', $3)", turn, agent, start)
	exec(`INSERT INTO coding_requests (id, coding_agent_id, turn_id, body, asked_at) VALUES ($1, $2, $3, '{"id": "7", "kind": "edit", "why": "To see.", "cut": true, "input": {"grantRoot": "/srv"}, "files": [{"path": "a", "kind": "create", "diff": "+x", "added": 1}]}', $4)`, asked, agent, turn, start)
	exec(`INSERT INTO coding_steps (turn_id, key, parent, kind, state, body, brief, started_at, ended_at) VALUES
		($1, 'e', '', 'edit', 'done', '{"kind": "edit", "state": "done", "files": [{"path": "a", "kind": "change", "diff": "+x\n-y", "added": 1, "removed": 1}]}', '{"kind": "edit", "state": "done", "files": [{"path": "a", "kind": "change", "added": 1, "removed": 1}]}', $2, $2)`, turn, start)
	exec(`INSERT INTO coding_steps (turn_id, key, parent, kind, state, body, brief, started_at) VALUES
		($1, 'g', '', 'agent', 'running', '{"kind": "agent", "name": "Look"}', '{"kind": "agent", "name": "Look"}', $2),
		($1, 'c', 'g', 'command', 'running', '{"kind": "command", "command": "ls", "output": "a"}', '{"kind": "command", "command": "ls"}', $2),
		($1, 'asked:' || $3::text, '', 'asked', 'running', jsonb_build_object('kind', 'asked', 'request', $3::text), jsonb_build_object('kind', 'asked', 'request', $3::text), $2)`, turn, start, asked)
	exec(`INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES ('turn:' || $1::text, 'message', $2, $3, '{"text": "Done."}', $4, '')`, turn, room, member, start)

	watched := c.watch(t, h)
	if !watched.Receive() || len(watched.Msg().GetRooms()) != 1 {
		t.Fatalf("watched %v %v", watched.Msg(), watched.Err())
	}
	r := watched.Msg().GetRooms()[0]
	a := r.GetCodingAgent()
	if len(r.GetMembers()) != 0 || a.GetId() != agent || a.GetVendor() != letterativ1.CodingVendor_CODING_VENDOR_CLAUDE || a.GetSpaceId() != machine || a.GetSpaceName() != "Laptop" || !a.GetAway() || a.GetStopping() || a.GetProblem() != nil ||
		a.GetSettings().GetModel() != "m" || !a.GetSettings().GetFree() || a.GetDirectory() != "/work" {
		t.Errorf("room %v", r)
	}
	if now := a.GetTurn(); now.GetId() != turn || now.GetState() != letterativ1.CodingState_CODING_STATE_RUNNING || now.GetSteps() != 2 || now.GetFiles() != 1 || now.GetAdded() != 1 || now.GetRemoved() != 1 ||
		now.GetAt().GetName() != "Look" || now.GetSettings().GetEffort() != "high" {
		t.Errorf("turn %v", now)
	}
	if q := a.GetRequests(); len(q) != 1 || q[0].GetId() != asked || q[0].GetKind() != letterativ1.CodingStep_KIND_EDIT || q[0].GetWhy() != "To see." || q[0].GetFiles()[0].GetDiff() != "+x" || q[0].GetInput() != `{"grantRoot": "/srv"}` || !q[0].GetCut() || q[0].GetState() != letterativ1.CodingRequest_STATE_WAITING {
		t.Errorf("requests %v", q)
	}
	if r.GetRecipient() != agent {
		t.Errorf("the user's words are for %q", r.GetRecipient())
	}
	said, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room}))
	if err != nil || said.Msg.GetEvents()[0].GetAgentId() != agent || said.Msg.GetEvents()[0].GetMessage().GetTurnId() != turn {
		t.Errorf("it said %v %v", said, err)
	}

	turns, err := coding.ListTurns(ctx, connect.NewRequest(&letterativ1.ListTurnsRequest{RoomId: room}))
	if err != nil || len(turns.Msg.GetTurns()) != 1 || turns.Msg.GetMore() {
		t.Errorf("turns %v %v", turns, err)
	}
	steps, err := coding.ListSteps(ctx, connect.NewRequest(&letterativ1.ListStepsRequest{TurnId: turn}))
	if err != nil || len(steps.Msg.GetSteps()) != 4 {
		t.Fatalf("steps %v %v", steps, err)
	}
	all := steps.Msg.GetSteps()
	if all[0].GetEndedAt() == nil || !all[0].GetBrief() || all[2].GetParent() != all[1].GetId() || all[3].GetKind() != letterativ1.CodingStep_KIND_ASKED || all[3].GetRequest().GetId() != asked || all[3].GetRequest().GetFiles()[0].GetDiff() != "" {
		t.Errorf("steps %v", all)
	}
	if then, err := coding.ListSteps(ctx, connect.NewRequest(&letterativ1.ListStepsRequest{TurnId: turn, AfterRevision: steps.Msg.GetRevision()})); err != nil || len(then.Msg.GetSteps()) != 0 || then.Msg.GetRevision() != steps.Msg.GetRevision() {
		t.Errorf("nothing new, but %v %v", then, err)
	}
	if one, err := coding.GetStep(ctx, connect.NewRequest(&letterativ1.GetStepRequest{Id: all[2].GetId()})); err != nil || one.Msg.GetStep().GetOutput() != "a" || one.Msg.GetStep().GetBrief() {
		t.Errorf("a step %v %v", one, err)
	}

	// Where it works cannot be seen now; what it did there is known.
	sight := letterativ1connect.NewWorkplaceServiceClient(h, url)
	if w, err := sight.GetWorkplace(ctx, connect.NewRequest(&letterativ1.GetWorkplaceRequest{RoomId: room})); err != nil || w.Msg.GetSight() != letterativ1.GetWorkplaceResponse_SIGHT_AWAY || len(w.Msg.GetTrees()) != 0 {
		t.Errorf("its workplace is %v %v", w, err)
	}
	if edits, err := sight.ListEdits(ctx, connect.NewRequest(&letterativ1.ListEditsRequest{RoomId: room, Path: "a"})); err != nil || len(edits.Msg.GetEdits()) != 1 ||
		edits.Msg.GetEdits()[0].GetFile().GetDiff() != "+x\n-y" || edits.Msg.GetEdits()[0].GetStep().GetStepId() != all[0].GetId() || edits.Msg.GetEdits()[0].GetStep().GetTurnId() != turn {
		t.Errorf("edits %v %v", edits, err)
	}
	for what, one := range map[string]struct {
		want connect.Code
		err  error
	}{
		"changes":      {connect.CodeFailedPrecondition, second(sight.ListChanges(ctx, connect.NewRequest(&letterativ1.ListChangesRequest{RoomId: room})))},
		"change":       {connect.CodeFailedPrecondition, second(sight.GetChange(ctx, connect.NewRequest(&letterativ1.GetChangeRequest{RoomId: room, Path: []byte("a")})))},
		"files":        {connect.CodeFailedPrecondition, second(sight.ListFiles(ctx, connect.NewRequest(&letterativ1.ListFilesRequest{RoomId: room})))},
		"file":         {connect.CodeFailedPrecondition, second(sight.ReadFile(ctx, connect.NewRequest(&letterativ1.ReadFileRequest{RoomId: room, Path: []byte("a")})))},
		"never edited": {connect.CodeNotFound, second(sight.ReadFile(ctx, connect.NewRequest(&letterativ1.ReadFileRequest{RoomId: room, Path: []byte("/etc/passwd"), Edited: true})))},
		"nowhere":      {connect.CodeNotFound, second(sight.GetWorkplace(ctx, connect.NewRequest(&letterativ1.GetWorkplaceRequest{RoomId: uuid.NewString()})))},
		"no id":        {connect.CodeInvalidArgument, second(sight.GetWorkplace(ctx, connect.NewRequest(&letterativ1.GetWorkplaceRequest{RoomId: "x"})))},
	} {
		if connect.CodeOf(one.err) != one.want {
			t.Errorf("%s: %v", what, one.err)
		}
	}

	// An agent comes in, and each is named by an id of its own.
	ada, bob := uuid.NewString(), uuid.NewString()
	for name, id := range map[string]string{"Ada": ada, "Bob": bob} {
		if _, err := letterativ1connect.NewAgentServiceClient(h, url).WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE agents SET awake_at = $1", start)
	c.clock.Advance(time.Minute)
	if _, err := places.Invite(ctx, connect.NewRequest(&letterativ1.InviteRequest{RoomId: room, AgentId: ada})); err != nil {
		t.Fatal(err)
	}
	if _, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{Id: uuid.NewString(), ConversationId: room, Text: "Both of you.", To: []string{ada, agent}, Quote: &letterativ1.Quote{Path: "a", Line: 3, Text: "y\n", Removed: true}})); err != nil {
		t.Fatal(err)
	}
	said, err = talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room}))
	if err != nil {
		t.Fatal(err)
	}
	if q := said.Msg.GetEvents()[2].GetMessage().GetQuote(); q.GetPath() != "a" || q.GetLine() != 3 || q.GetText() != "y" || !q.GetRemoved() || said.Msg.GetEvents()[0].GetMessage().GetQuote() != nil {
		t.Errorf("it is about %v", q)
	}
	of := said.Msg.GetEvents()[2]
	if _, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{Id: uuid.NewString(), ConversationId: room, Text: "I mean this.", ReplyTo: of.GetId()})); err != nil {
		t.Fatal(err)
	}
	if replied, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room})); err != nil {
		t.Fatal(err)
	} else if r := replied.Msg.GetEvents()[3].GetMessage().GetReplyTo(); r.GetEventId() != of.GetId() || r.GetBy() != letterativ1.Reply_BY_USER || r.GetText() != "Both of you." || of.GetMessage().GetReplyTo() != nil {
		t.Errorf("it is a reply to %v", r)
	}
	if _, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{Id: uuid.NewString(), ConversationId: room, Text: "x", Quote: &letterativ1.Quote{Path: "a"}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("about no line: %v", err)
	}
	if both := said.Msg.GetEvents()[2]; !slices.Equal(both.GetMessage().GetTo(), []string{ada, agent}) || both.GetMessage().GetToUser() || said.Msg.GetEvents()[1].GetJoined() != ada {
		t.Errorf("events %v", said.Msg.GetEvents())
	}
	for watched.Receive() {
		if r := watched.Msg().GetRooms()[0]; len(r.GetMembers()) > 0 {
			if r.GetMembers()[0].GetAgentId() != ada || r.GetCodingAgent().GetId() != agent || r.GetRecipient() != agent {
				t.Errorf("room %v", r)
			}
			break
		}
		c.clock.Advance(1 << 40)
	}

	if _, err := coding.ChangeCodingAgent(ctx, connect.NewRequest(&letterativ1.ChangeCodingAgentRequest{RoomId: room, Settings: &letterativ1.CodingSettings{Effort: "low"}})); err != nil {
		t.Error(err)
	}
	answer := func(id string, how letterativ1.AnswerRequest_Verdict) error {
		_, err := coding.Answer(ctx, connect.NewRequest(&letterativ1.AnswerRequest{RequestId: id, Verdict: how}))
		return err
	}
	const yes, room4all = letterativ1.AnswerRequest_VERDICT_APPROVE, letterativ1.AnswerRequest_VERDICT_APPROVE_ROOM
	failures := map[string]struct {
		want connect.Code
		err  error
	}{
		"no verdict":        {connect.CodeInvalidArgument, answer(asked, 0)},
		"not for the room":  {connect.CodeInvalidArgument, answer(asked, room4all)},
		"no such request":   {connect.CodeNotFound, answer(uuid.NewString(), yes)},
		"an answer":         {0, answer(asked, yes)},
		"the same again":    {connect.CodeFailedPrecondition, answer(asked, yes)},
		"not an id":         {connect.CodeInvalidArgument, answer("x", yes)},
		"a vendor":          {connect.CodeInvalidArgument, second(coding.OpenCodingRoom(ctx, connect.NewRequest(&letterativ1.OpenCodingRoomRequest{Id: uuid.NewString(), SpaceId: machine, Text: "x"})))},
		"away":              {connect.CodeFailedPrecondition, second(coding.LookAround(ctx, connect.NewRequest(&letterativ1.LookAroundRequest{SpaceId: machine})))},
		"no such Space":     {connect.CodeNotFound, second(coding.LookAround(ctx, connect.NewRequest(&letterativ1.LookAroundRequest{SpaceId: uuid.NewString()})))},
		"directories there": {connect.CodeFailedPrecondition, second(coding.ListDirectories(ctx, connect.NewRequest(&letterativ1.ListDirectoriesRequest{SpaceId: machine})))},
		"no such room":      {connect.CodeNotFound, second(coding.ListTurns(ctx, connect.NewRequest(&letterativ1.ListTurnsRequest{RoomId: uuid.NewString()})))},
		"no such step":      {connect.CodeNotFound, second(coding.GetStep(ctx, connect.NewRequest(&letterativ1.GetStepRequest{Id: 1 << 40})))},
		"an agent invited":  {connect.CodeFailedPrecondition, second(places.Invite(ctx, connect.NewRequest(&letterativ1.InviteRequest{RoomId: room, AgentId: uuid.NewString()})))},
		"a second agent":    {connect.CodeFailedPrecondition, second(places.Invite(ctx, connect.NewRequest(&letterativ1.InviteRequest{RoomId: room, AgentId: bob})))},
		"it is taken out":   {connect.CodeInvalidArgument, second(places.Remove(ctx, connect.NewRequest(&letterativ1.RemoveRequest{RoomId: room, AgentId: agent})))},
		"said to nobody":    {connect.CodeFailedPrecondition, second(talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{Id: uuid.NewString(), ConversationId: room, Text: "Bob?", To: []string{bob}})))},
	}
	for name, f := range failures {
		if f.err == nil && f.want == 0 {
			continue
		}
		if got := connect.CodeOf(f.err); f.err == nil || got != f.want {
			t.Errorf("%s: %v, want %v", name, f.err, f.want)
		}
	}

	// Another is brought into a room that is there, but not where one is.
	brings := func(o *letterativ1.InviteCodingAgentRequest) error {
		o.Vendor = letterativ1.CodingVendor_CODING_VENDOR_CODEX
		_, err := coding.InviteCodingAgent(ctx, connect.NewRequest(o))
		return err
	}
	for name, f := range map[string]struct {
		want connect.Code
		o    *letterativ1.InviteCodingAgentRequest
	}{
		"not an id":       {connect.CodeInvalidArgument, &letterativ1.InviteCodingAgentRequest{Id: "x", RoomId: room, SpaceId: machine}},
		"no such Space":   {connect.CodeNotFound, &letterativ1.InviteCodingAgentRequest{Id: uuid.NewString(), RoomId: room, SpaceId: uuid.NewString()}},
		"the Space away":  {connect.CodeFailedPrecondition, &letterativ1.InviteCodingAgentRequest{Id: uuid.NewString(), RoomId: room, SpaceId: machine}},
		"the same again":  {0, &letterativ1.InviteCodingAgentRequest{Id: agent, RoomId: room, SpaceId: machine}},
		"one with a flag": {connect.CodeInvalidArgument, &letterativ1.InviteCodingAgentRequest{Id: uuid.NewString(), RoomId: room, SpaceId: machine, Settings: &letterativ1.CodingSettings{Model: "-x"}}},
	} {
		if err := brings(f.o); err == nil != (f.want == 0) || err != nil && connect.CodeOf(err) != f.want {
			t.Errorf("brought with %s: %v, want %v", name, err, f.want)
		}
	}

	// Of one in an agent's own Space the page is told what was found when it came,
	// though the machine is away, and it cannot be told to ask or not to.
	found := func() (*letterativ1.LookAroundResponse, error) {
		res, err := coding.LookAround(ctx, connect.NewRequest(&letterativ1.LookAroundRequest{RoomId: room}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	if _, err := found(); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("of one in the user's Space: %v", err)
	}
	exec(`UPDATE coding_agents SET own = true, permission = 'open', standing = '{"Vendor": "claude", "Installed": true, "SignedIn": true, "Models": [{"ID": "m", "Name": "M", "Efforts": ["low"]}]}'`)
	exec("INSERT INTO space_grants (space_id, agent_id, mode, note, main, created_at) VALUES ($1, $2, 'exclusive', '', false, $3)", machine, ada, start)
	if res, err := found(); err != nil || len(res.GetStandings()) != 1 || res.GetStandings()[0].GetModels()[0].GetName() != "M" || res.GetStandings()[0].GetSignInCommand() != "claude auth login" || len(res.GetRecent()) != 0 {
		t.Errorf("found %v %v", res, err)
	}
	for free, want := range map[bool]connect.Code{true: 0, false: connect.CodeInvalidArgument} {
		_, err := coding.ChangeCodingAgent(ctx, connect.NewRequest(&letterativ1.ChangeCodingAgentRequest{RoomId: room, Settings: &letterativ1.CodingSettings{Effort: "low", Free: free}}))
		if err == nil != (want == 0) || err != nil && connect.CodeOf(err) != want {
			t.Errorf("free %t: %v", free, err)
		}
	}
	// until rings, and waits for the page to be told what is looked for.
	until := func(what string, is func(*letterativ1.CodingAgent) bool) *letterativ1.CodingAgent {
		t.Helper()
		c.ring.Ring()
		over := make(chan struct{})
		defer close(over)
		go func() { // the page is told no more often than time goes by
			for {
				select {
				case <-over:
					return
				case <-time.After(10 * time.Millisecond):
					c.clock.Advance(time.Second)
				}
			}
		}()
		for watched.Receive() {
			if a := watched.Msg().GetRooms()[0].GetCodingAgent(); is(a) {
				return a
			}
		}
		t.Fatalf("never %s: %v", what, watched.Err())
		return nil
	}
	stands := func(want letterativ1.CodingProblem_Kind) {
		t.Helper()
		until(want.String(), func(a *letterativ1.CodingAgent) bool { return a.GetOwn() && a.GetProblem().GetKind() == want })
	}
	stands(letterativ1.CodingProblem_KIND_UNSPECIFIED)
	exec("UPDATE agents SET dormant_since = $1", start)
	stands(letterativ1.CodingProblem_KIND_LEFT)
	exec("DELETE FROM space_grants")
	stands(letterativ1.CodingProblem_KIND_TAKEN)

	exec("DELETE FROM spaces")
	if _, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{Id: uuid.NewString(), ConversationId: room, Text: "Hello?", To: []string{agent}})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("said with the Space gone: %v", err)
	}
	if a := until("without its Space", func(a *letterativ1.CodingAgent) bool { return a.GetSpaceId() == "" }); a.GetSpaceName() != "Old name" || a.GetAway() {
		t.Errorf("without its Space it is %v", a)
	}
}

func second[T any](_ T, err error) error { return err }
