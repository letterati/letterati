package rpcapi_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/timeline"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// lived writes a timeline as if an agent had lived it: each entry a minute after
// the one before, all in the main conversation.
func (c *core) lived(t *testing.T, agent string, entries ...any) {
	t.Helper()
	ctx := t.Context()
	if _, err := c.pool.Exec(ctx, "INSERT INTO contexts (id, member_id, system, tools, created_at) SELECT m.id, m.id, '', '[]', now() FROM members m WHERE m.person_id = $1", agent); err != nil {
		t.Fatal(err)
	}
	if _, err := c.pool.Exec(ctx, "UPDATE deliveries SET state = 'handled'; DELETE FROM wakes"); err != nil {
		t.Fatal(err)
	}
	for i, e := range entries {
		var event *int64
		kind, body := "", []byte("{}")
		switch e := e.(type) {
		case string: // what the user says, or, behind a dash, the agent
			kind = timeline.KindHeard
			text, own := strings.CutPrefix(e, "- ")
			if own {
				kind = timeline.KindSaid
			}
			if err := c.pool.QueryRow(ctx, `INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz)
				SELECT $1, 'message', a.main_conversation_id, m.id, jsonb_build_object('text', $2::text, 'files', $5::jsonb), now(), 'UTC'
				FROM agents a JOIN members m ON m.conversation_id = a.main_conversation_id WHERE a.person_id = $3 AND (m.person_id = a.person_id) = $4 RETURNING id`,
				uuid.NewString(), text, agent, own, `[{"id":"5f6c1c0e-9f43-4d6f-8f0a-000000000001","number":1,"name":"plan.txt","type":"text/plain","size":7}]`).Scan(&event); err != nil {
				t.Fatal(err)
			}
		default:
			kind = map[string]string{"timeline.Step": timeline.KindStep, "timeline.Result": timeline.KindResult, "timeline.Note": timeline.KindNote, "timeline.Summary": timeline.KindSummary}[fmt.Sprintf("%T", e)]
			var err error
			if body, err = json.Marshal(e); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := c.pool.Exec(ctx, "INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id, body) SELECT $1, $2, $3, $4, id, $5, $6 FROM contexts WHERE member_id IN (SELECT id FROM members WHERE person_id = $1)",
			agent, i+1, kind, start.Add(time.Duration(i+1)*time.Minute), event, body); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheOwnerSeesWhatAnAgentWentThrough(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewTimelineServiceClient(h, c.URL+rpcapi.Prefix)
	ferney, voltaire := uuid.NewString(), uuid.NewString()
	for name, id := range map[string]string{"Ferney": ferney, "Voltaire": voltaire} {
		if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
			WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
	}
	reasoning := func(parts string) []llm.Reasoning {
		return []llm.Reasoning{{Provider: "anthropic", Model: "m", Data: json.RawMessage(parts)}}
	}
	args := func(v string) json.RawMessage { return json.RawMessage(v) }
	long := strings.Repeat("字", 2500)
	c.lived(t, ferney,
		"What is in the plan?", // 1
		timeline.Step{Provider: "anthropic", Model: "m", Effort: "high", TookMS: 1500, Text: " Let me see. ",
			Reasoning: reasoning(`[{"text":"The plan it is."},{"text":"","providerMetadata":{"anthropic":{"redactedData":"x"}}}]`),
			Usage:     llm.Usage{Input: 1200, Output: 30, Cached: 0},
			Calls:     []llm.ToolCall{{ID: "a", Name: "read_file", Args: args(`{"path":"plan.txt","lines":null,"start_line":3}`)}, {ID: "b", Name: "say", Args: args(`{"text":"One."}`)}}}, // 2
		timeline.Result{CallID: "a", Name: "read_file", Text: long}, // 3
		"- One.", // 4
		timeline.Result{CallID: "b", Name: "say", Text: "Said."}, // 5, and not told
		timeline.Step{Provider: "compatible:1", Model: "small", For: &timeline.Absent{Provider: "openai", Model: "o", Kind: llm.KindLimit}, TookMS: 9}, // 6: nothing was counted
		"And then?", // 7
		timeline.Step{Provider: "openai", Model: "o", Cut: true, Usage: llm.Usage{Input: 9, Output: 8, CachedUnreported: true}}, // 8
		timeline.Note{Text: "Too long."}, // 9
		timeline.Step{Provider: "openai", Model: "o", Calls: []llm.ToolCall{{ID: "c", Name: "say", Raw: "{oops"}, {ID: "d", Name: "web_search", Args: args(`{"question":"Why?"}`)}}}, // 10
		timeline.Result{CallID: "c", Name: "say", Text: "No.", Error: true}, // 11
	)
	c.lived(t, voltaire, "Only for Voltaire.")
	list := func(req *letterativ1.ListTimelineRequest) *letterativ1.ListTimelineResponse {
		t.Helper()
		if req.GetAgentId() == "" {
			req.AgentId = ferney
		}
		res, err := api.ListTimeline(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	ids := func(res *letterativ1.ListTimelineResponse) string {
		var out []string
		for _, e := range res.GetEntries() {
			out = append(out, fmt.Sprint(e.GetId()))
		}
		return strings.Join(out, " ")
	}

	all := list(&letterativ1.ListTimelineRequest{})
	if got := ids(all); got != "11 10 9 8 7 6 4 3 2 1" || all.GetOlder() || all.GetNewer() || len(all.GetRooms()) != 0 {
		t.Fatalf("all are %s: %v", got, all)
	}
	by := map[int64]*letterativ1.TimelineEntry{}
	for _, e := range all.GetEntries() {
		by[e.GetId()] = e
	}
	if w := all.GetWakes(); len(w) != 2 || w[0].GetId() != 7 || w[0].GetSteps() != 2 || w[0].GetState() != letterativ1.WakeState_WAKE_STATE_OVER || w[0].GetWhy() != letterativ1.Occasion_OCCASION_MESSAGE ||
		w[1].GetId() != 1 || w[1].GetSteps() != 2 || !w[1].GetAt().AsTime().Equal(start.Add(time.Minute)) || by[4].GetWake() != 1 || by[11].GetWake() != 7 {
		t.Errorf("the wakes are %v", w)
	}
	if e := by[1].GetHeard(); e.GetText().GetText() != "What is in the plan?" || e.GetBy() != "" || e.GetFiles()[0].GetName() != "plan.txt" {
		t.Errorf("heard %v", e)
	}
	if e := by[4].GetSaid(); e.GetText().GetText() != "One." || len(e.GetFiles()) != 1 {
		t.Errorf("said %v", e)
	}
	s := by[2].GetStep()
	if s.GetText().GetText() != "Let me see." || s.GetReasoning().GetText() != "The plan it is." || !s.GetSealed() || len(s.GetOpen()) != 0 || s.GetCut() {
		t.Errorf("the first step is %v", s)
	}
	// What the provider did not count is not 0, and a 0 it counted is.
	if m := s.GetModel(); m.InputTokens == nil || m.GetInputTokens() != 1200 || m.GetOutputTokens() != 30 || m.CachedTokens == nil || m.GetTookMs() != 1500 || m.GetEffort() != "high" {
		t.Errorf("it cost %v", m)
	}
	if m := by[8].GetStep().GetModel(); m.InputTokens == nil || m.CachedTokens != nil || !by[8].GetStep().GetCut() {
		t.Errorf("the one that was cut cost %v", m)
	}
	if m := by[6].GetStep().GetModel(); m.InputTokens != nil || m.OutputTokens != nil || m.CachedTokens != nil || by[6].GetStep().GetText() != nil ||
		m.GetFor().GetModel() != "o" || m.GetFor().GetWhy() != letterativ1.ModelProblem_KIND_LIMIT || by[8].GetStep().GetModel().GetFor() != nil {
		t.Errorf("the last one cost %v", m)
	}
	read := by[3].GetCall()
	if a := read.GetArguments(); read.GetName() != "read_file" || len(a) != 2 || a[0].GetName() != "path" || a[0].GetValue().GetText() != "plan.txt" || a[1].GetName() != "start_line" || a[1].GetValue().GetText() != "3" {
		t.Errorf("called %v", read)
	}
	if r := read.GetResult(); r.GetLength() != 2500 || r.GetText() != long[:2000*len("字")] {
		t.Errorf("a long result has %d and says it has %d", len(r.GetText()), r.GetLength())
	}
	if o := by[10].GetStep().GetOpen(); len(o) != 1 || o[0].GetName() != "web_search" || o[0].GetResult() != nil {
		t.Errorf("still open: %v", o)
	}
	if e := by[11].GetCall(); !e.GetFailed() || e.GetArguments()[0].GetName() != "" || e.GetArguments()[0].GetValue().GetText() != "{oops" {
		t.Errorf("the one that failed is %v", e)
	}

	whole, err := api.GetTimelineEntry(ctx, connect.NewRequest(&letterativ1.GetTimelineEntryRequest{AgentId: ferney, Id: 3}))
	if err != nil || whole.Msg.GetEntry().GetCall().GetResult().GetText() != long || whole.Msg.GetEntry().GetCall().GetResult().GetLength() != 0 || whole.Msg.GetEntry().GetCall().GetArguments()[0].GetValue().GetText() != "plan.txt" {
		t.Errorf("the whole of it: %v %v", whole, err)
	}

	home := all.GetWakes()[0].GetConversationId()
	for want, req := range map[string]*letterativ1.ListTimelineRequest{
		"7 1":                   {Kind: letterativ1.TimelineKind_TIMELINE_KIND_HEARD},
		"2":                     {Kind: letterativ1.TimelineKind_TIMELINE_KIND_THOUGHT},
		"11 3":                  {Kind: letterativ1.TimelineKind_TIMELINE_KIND_CALL},
		"4":                     {Kind: letterativ1.TimelineKind_TIMELINE_KIND_SAID, ConversationId: home},
		"9":                     {Kind: letterativ1.TimelineKind_TIMELINE_KIND_CORE},
		"3 2 1":                 {From: &letterativ1.ListTimelineRequest_Before{Before: 4}},
		"11 10":                 {From: &letterativ1.ListTimelineRequest_After{After: 9}},
		"6 4 3 2 1":             {From: &letterativ1.ListTimelineRequest_At{At: timestamppb.New(start.Add(6*time.Minute + time.Second))}},
		"":                      {From: &letterativ1.ListTimelineRequest_At{At: timestamppb.New(start)}},
		"11 10 9 8 7 6 4 3 2 1": {ConversationId: home},
	} {
		if got := ids(list(req)); got != want {
			t.Errorf("%v gives %s", req, got)
		}
	}
	// Whatever else is asked for, a page learns how a wake stands that it knows.
	if res := list(&letterativ1.ListTimelineRequest{From: &letterativ1.ListTimelineRequest_After{After: 11}, Wakes: []int64{1}}); len(res.GetEntries()) != 0 || !res.GetOlder() || len(res.GetWakes()) != 1 || res.GetWakes()[0].GetId() != 1 || res.GetWakes()[0].GetSteps() != 2 {
		t.Errorf("one wake is %v", res)
	}

	// The other has its own, and nothing of the first.
	if res := list(&letterativ1.ListTimelineRequest{AgentId: voltaire}); ids(res) != "1" || res.GetEntries()[0].GetHeard().GetText().GetText() != "Only for Voltaire." {
		t.Errorf("the other sees %v", res)
	}
	if res := list(&letterativ1.ListTimelineRequest{AgentId: voltaire, ConversationId: home, Wakes: []int64{7}}); len(res.GetEntries())+len(res.GetWakes()) != 0 {
		t.Errorf("the other sees %v", res)
	}
	if _, err := api.GetTimelineEntry(ctx, connect.NewRequest(&letterativ1.GetTimelineEntryRequest{AgentId: voltaire, Id: 3})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("an entry of another's: %v", err)
	}
	for who, want := range map[string]connect.Code{"x": connect.CodeInvalidArgument, uuid.NewString(): connect.CodeNotFound} {
		if _, err := api.ListTimeline(ctx, connect.NewRequest(&letterativ1.ListTimelineRequest{AgentId: who})); connect.CodeOf(err) != want {
			t.Errorf("%s: %v", who, err)
		}
	}
}
