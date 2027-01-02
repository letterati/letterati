package rpcapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/contexts"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
	"github.com/letterati/letterati/internal/wake"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type timelineService struct{ Options }

// maxPassage is how many characters of a text a page of a timeline has. An agent
// may have read a long file in every step.
const maxPassage = 2_000

// maxOfWake is how many entries of a wake are told of at a time.
const maxOfWake = 200

var wakesOnly = map[letterativ1.WakesOnly]string{
	letterativ1.WakesOnly_WAKES_ONLY_UNSPECIFIED: timeline.WakesAll, letterativ1.WakesOnly_WAKES_ONLY_SAID: timeline.WakesSaid,
	letterativ1.WakesOnly_WAKES_ONLY_TROUBLED: timeline.WakesTroubled,
}

var wakeStates = map[string]letterativ1.WakeState{
	timeline.WakeGoing: letterativ1.WakeState_WAKE_STATE_GOING, timeline.WakeWaiting: letterativ1.WakeState_WAKE_STATE_WAITING,
	timeline.WakeStopped: letterativ1.WakeState_WAKE_STATE_STOPPED, timeline.WakeOver: letterativ1.WakeState_WAKE_STATE_OVER,
}

func (s *timelineService) ListWakes(ctx context.Context, req *connect.Request[letterativ1.ListWakesRequest]) (*connect.Response[letterativ1.ListWakesResponse], error) {
	r, err := s.reader(ctx, req.Msg.GetAgentId(), maxGlimpse)
	if err != nil {
		return nil, err
	}
	only, ok := wakesOnly[req.Msg.GetOnly()]
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no such wakes"))
	}
	o := timeline.WakeQuery{Agent: r.agent.ID, Only: only, Most: pageSize, Now: s.Clock.Now()}
	if in := req.Msg.GetConversationId(); in != "" {
		if o.Conversation, err = uuid.Parse(in); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	switch from := req.Msg.GetFrom().(type) {
	case *letterativ1.ListWakesRequest_Before:
		o.Before = max(from.Before, 1)
	case *letterativ1.ListWakesRequest_After:
		o.After = &from.After
	case *letterativ1.ListWakesRequest_At:
		o.At = from.At.AsTime()
	case *letterativ1.ListWakesRequest_Entry:
		o.Entry = max(from.Entry, 1)
	}
	page, err := timeline.Wakes(ctx, s.Pool, o)
	if err != nil {
		return nil, noEntry(err)
	}
	res := &letterativ1.ListWakesResponse{Before: page.Before, After: page.After, Of: page.Of}
	for _, w := range page.Wakes {
		one, err := r.told(ctx, w)
		if err != nil {
			return nil, err
		}
		res.Wakes = append(res.Wakes, one)
	}
	if res.Rooms, err = r.places(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

func (s *timelineService) GetWake(ctx context.Context, req *connect.Request[letterativ1.GetWakeRequest]) (*connect.Response[letterativ1.GetWakeResponse], error) {
	r, err := s.reader(ctx, req.Msg.GetAgentId(), maxPassage)
	if err != nil {
		return nil, err
	}
	w, traces, next, err := timeline.ReadWake(ctx, s.Pool, r.agent.ID, req.Msg.GetEntry(), req.Msg.GetAfter(), maxOfWake, s.Clock.Now())
	if err != nil {
		return nil, noEntry(err)
	}
	entries, wakes, err := r.page(ctx, timeline.Page{Traces: traces, Wakes: []timeline.Wake{w.Wake}})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.GetWakeResponse{Wake: wakes[0], Entries: entries, Next: next}), nil
}

func noEntry(err error) error {
	if errors.Is(err, timeline.ErrNone) {
		return connect.NewError(connect.CodeNotFound, timeline.ErrNone)
	}
	return err
}

// place finds out in which contexts some entries called a model.
func (r *timelineReader) place(ctx context.Context, traces ...timeline.Trace) (err error) {
	var calls []int64
	for _, t := range traces {
		if t.Kind == timeline.KindStep || t.Kind == timeline.KindSummary {
			calls = append(calls, t.Seq)
		}
	}
	r.calls, err = contexts.Places(ctx, dbq.New(r.Pool), r.agent.ID, calls)
	return err
}

func (s *timelineService) GetTimelineEntry(ctx context.Context, req *connect.Request[letterativ1.GetTimelineEntryRequest]) (*connect.Response[letterativ1.GetTimelineEntryResponse], error) {
	r, err := s.reader(ctx, req.Msg.GetAgentId(), 0)
	if err != nil {
		return nil, err
	}
	t, err := timeline.One(ctx, s.Pool, r.agent.ID, req.Msg.GetId())
	if err != nil {
		return nil, noEntry(err)
	}
	if err := r.place(ctx, t); err != nil {
		return nil, err
	}
	one, err := r.entry(ctx, t)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.GetTimelineEntryResponse{Entry: one}), nil
}

// timelineReader writes an agent's timeline for a page.
type timelineReader struct {
	Options
	agent agents.Agent
	// most is how many characters of a text it writes; 0 for all.
	most int
	// voices are the agent's in each of its conversations.
	voices map[uuid.UUID]prompt.Voice
	// calls are where the calls of a model were made that it is to write of.
	calls map[int64]contexts.Place
}

func (o Options) reader(ctx context.Context, agent string, most int) (*timelineReader, error) {
	id, err := uuid.Parse(agent)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	list, err := o.Agents.List(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(a agents.Agent) bool { return a.ID == id })
	if i < 0 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such agent"))
	}
	return &timelineReader{Options: o, agent: list[i], most: most, voices: map[uuid.UUID]prompt.Voice{}}, nil
}

// places are the conversations that the agent was ever awake in, but for its main one.
func (r *timelineReader) places(ctx context.Context) ([]*letterativ1.TimelineRoom, error) {
	in, err := dbq.New(r.Pool).AwakeIn(ctx, r.agent.ID)
	if err != nil {
		return nil, err
	}
	var out []*letterativ1.TimelineRoom
	for _, v := range in {
		if v.ID != r.agent.Conversation {
			out = append(out, &letterativ1.TimelineRoom{Id: v.ID.String(), Topic: v.Topic, Private: v.Outside == events.OutsidePrivate, Group: v.Outside == events.OutsideGroup})
		}
	}
	return out, nil
}

// page writes the entries of one, and its wakes.
func (r *timelineReader) page(ctx context.Context, p timeline.Page) (entries []*letterativ1.TimelineEntry, wakes []*letterativ1.Wake, err error) {
	if err := r.place(ctx, p.Traces...); err != nil {
		return nil, nil, err
	}
	for _, t := range p.Traces {
		one, err := r.entry(ctx, t)
		if err != nil {
			return nil, nil, err
		}
		entries = append(entries, one)
	}
	for _, w := range p.Wakes {
		one, err := r.wake(ctx, w)
		if err != nil {
			return nil, nil, err
		}
		wakes = append(wakes, one)
	}
	return entries, wakes, nil
}

//nolint:gosec // there are a few hundred of each
func (r *timelineReader) wake(ctx context.Context, w timeline.Wake) (*letterativ1.Wake, error) {
	out := &letterativ1.Wake{
		Id: w.Seq, ConversationId: w.Conversation.String(), At: timestamppb.New(w.At), State: wakeStates[w.State], End: timestamppb.New(w.End),
		Steps: int32(w.Steps), Messages: int32(w.Messages), Troubles: int32(w.Troubles),
	}
	if w.Why == nil {
		return out, nil
	}
	var err error
	out.Why = occasion(w.Why)
	out.By, err = r.by(ctx, w.Conversation, w.Why)
	return out, err
}

// told writes a wake for a list of them.
func (r *timelineReader) told(ctx context.Context, w timeline.ToldWake) (*letterativ1.ToldWake, error) {
	one, err := r.wake(ctx, w.Wake)
	if err != nil {
		return nil, err
	}
	out := &letterativ1.ToldWake{Wake: one}
	if w.Why != nil {
		heard, err := r.heard(ctx, timeline.Trace{Entry: timeline.Entry{Event: w.Why}, Conversation: w.Conversation})
		if err != nil {
			return nil, err
		}
		out.Heard = heard.GetText().GetText()
	}
	if w.Said != nil {
		var m events.Message
		if err := w.Said.Decode(&m); err != nil {
			return nil, err
		}
		out.Said = r.passage(m.Text).GetText()
	}
	return out, nil
}

// roomsAt is what the address of a room begins with for the agents.
func roomsAt(r *wake.Runner) string {
	if r == nil {
		return "/rooms/"
	}
	return r.RoomsAt()
}

func (r *timelineReader) voice(ctx context.Context, conversation uuid.UUID) (prompt.Voice, error) {
	if v, ok := r.voices[conversation]; ok {
		return v, nil
	}
	a := r.agent
	v := prompt.Voice{Language: a.Language, Name: a.Name, About: a.About, User: a.UserCalled(), Address: a.Address(), RoomsAt: roomsAt(r.Runner), InRoom: conversation != a.Conversation}
	switch _, err := dbq.New(r.Pool).GroupChat(ctx, conversation); {
	case err == nil:
		v.Group = &rooms.GroupHere{}
	case !errors.Is(err, pgx.ErrNoRows):
		return v, err
	}
	var err error
	v.Names, err = rooms.Names(ctx, r.Pool, conversation, a.ID, v.Say("user"), v.Say("you"), v.Address)
	r.voices[conversation] = v
	return v, err
}

// by is what whoever did something is called; empty for the user, the agent itself
// and nobody.
func (r *timelineReader) by(ctx context.Context, conversation uuid.UUID, e *events.Event) (string, error) {
	if e.ByUser || e.Author == uuid.Nil || e.Author == r.agent.ID {
		return "", nil
	}
	v, err := r.voice(ctx, conversation)
	return v.Names[e.Author].Name, err
}

// reply is what a message is a reply to, with the name of whoever said that.
func (r *timelineReader) reply(ctx context.Context, conversation uuid.UUID, to *events.Reply) (*letterativ1.Reply, error) {
	if to == nil {
		return nil, nil
	}
	who := map[uuid.UUID]dbq.WhoMembersAreRow{}
	rows, err := dbq.New(r.Pool).WhoMembersAre(ctx, []uuid.UUID{to.By})
	if err != nil {
		return nil, err
	}
	for _, one := range rows {
		who[one.ID] = one
	}
	out := replyOf(to, who)
	if out.GetAgentId() == r.agent.ID.String() {
		out.Name = r.agent.Name
	} else if out.GetBy() == letterativ1.Reply_BY_MEMBER {
		v, err := r.voice(ctx, conversation)
		if err != nil {
			return nil, err
		}
		out.Name = v.Names[to.By].Name
	}
	return out, nil
}

func (r *timelineReader) passage(text string) *letterativ1.Passage {
	if n := utf8.RuneCountInString(text); r.most > 0 && n > r.most {
		end := 0
		for range r.most {
			_, size := utf8.DecodeRuneInString(text[end:])
			end += size
		}
		if tag := events.WithinEmoji(text, end); tag >= 0 {
			end = tag
		}
		return &letterativ1.Passage{Text: text[:end], Length: int32(min(n, 1<<30))} //nolint:gosec // it fits
	}
	return &letterativ1.Passage{Text: text}
}

func (r *timelineReader) entry(ctx context.Context, t timeline.Trace) (*letterativ1.TimelineEntry, error) {
	out := &letterativ1.TimelineEntry{Id: t.Seq, Wake: t.Wake, At: timestamppb.New(t.KnownAt)}
	switch t.Kind {
	case timeline.KindHeard:
		heard, err := r.heard(ctx, t)
		out.Body = &letterativ1.TimelineEntry_Heard{Heard: heard}
		return out, err
	case timeline.KindSaid:
		var m events.Message
		if err := t.Event.Decode(&m); err != nil {
			return nil, err
		}
		reply, err := r.reply(ctx, t.Conversation, m.ReplyTo)
		if err != nil {
			return nil, err
		}
		out.Body = &letterativ1.TimelineEntry_Said{Said: &letterativ1.TimelineSaid{Text: r.passage(m.Text), Files: filesOf(m.Files), Emoji: filesOf(m.Emoji), Via: viaOf(m), Whisper: m.Whisper, ReplyTo: reply}}
	case timeline.KindStep:
		var s timeline.Step
		if err := t.Decode(&s); err != nil {
			return nil, err
		}
		step := &letterativ1.TimelineStep{Model: placed(modelCall(s.Provider, s.Model, s.Effort, s.For, s.TookMS, s.Usage), r.calls[t.Seq]), Cut: s.Cut}
		if text := strings.TrimSpace(s.Text); text != "" {
			step.Text = r.passage(text)
		}
		var thought []string
		for _, one := range s.Reasoning {
			text, sealed := one.Read()
			if text = strings.TrimSpace(text); text != "" {
				thought = append(thought, text)
			}
			step.Sealed = step.Sealed || sealed
		}
		if len(thought) > 0 {
			step.Reasoning = r.passage(strings.Join(thought, "\n\n"))
		}
		for _, c := range t.Open {
			step.Open = append(step.Open, r.call(c))
		}
		out.Body = &letterativ1.TimelineEntry_Step{Step: step}
	case timeline.KindResult:
		var res timeline.Result
		if err := t.Decode(&res); err != nil {
			return nil, err
		}
		call := r.call(t.Call)
		call.Result, call.Held, call.Pictures = r.passage(res.Text), res.Held(), filesOf(res.Pictures)
		call.Failed = res.Error && !call.Held
		out.Body = &letterativ1.TimelineEntry_Call{Call: call}
	case timeline.KindCalled:
		var one timeline.Called
		if err := t.Decode(&one); err != nil {
			return nil, err
		}
		call := r.call(t.Call)
		call.Within, call.Result, call.Failed, call.Pictures = t.Within, r.passage(one.Text), one.Error, filesOf(one.Pictures)
		out.Body = &letterativ1.TimelineEntry_Call{Call: call}
	case timeline.KindNote:
		var n timeline.Note
		if err := t.Decode(&n); err != nil {
			return nil, err
		}
		out.Body = &letterativ1.TimelineEntry_Note{Note: r.passage(n.Text)}
	case timeline.KindSummary:
		var s timeline.Summary
		if err := t.Decode(&s); err != nil {
			return nil, err
		}
		sum := &letterativ1.TimelineSummary{Text: r.passage(s.Text), Nap: s.Nap}
		if !s.Nap {
			sum.Model = placed(modelCall(s.Provider, s.Model, s.Effort, s.For, s.TookMS, s.Usage), r.calls[t.Seq])
		}
		out.Body = &letterativ1.TimelineEntry_Summary{Summary: sum}
	}
	return out, nil
}

// heard shows the words where somebody wrote some, and otherwise what the agent
// was told.
func (r *timelineReader) heard(ctx context.Context, t timeline.Trace) (*letterativ1.TimelineHeard, error) {
	e := t.Event
	by, err := r.by(ctx, t.Conversation, e)
	if err != nil {
		return nil, err
	}
	out := &letterativ1.TimelineHeard{What: occasion(e), By: by}
	var text string
	switch out.GetWhat() {
	case letterativ1.Occasion_OCCASION_MESSAGE:
		var m events.Message
		if err := e.Decode(&m); err != nil {
			return nil, err
		}
		out.ReplyTo, err = r.reply(ctx, t.Conversation, m.ReplyTo)
		text, out.Files, out.Emoji, out.Via, out.Quote = m.Text, filesOf(m.Files), filesOf(m.Emoji), viaOf(m), quote(m.Quote)
		out.Whisper, out.Named, out.Unshown, out.ForwardedFrom = m.Whisper, namedFiles(m.Named), m.Unshown, originOf(m.ForwardedFrom)
	case letterativ1.Occasion_OCCASION_LETTER, letterativ1.Occasion_OCCASION_PASS, letterativ1.Occasion_OCCASION_REMINDER, letterativ1.Occasion_OCCASION_PROGRAM, letterativ1.Occasion_OCCASION_NAP:
		var own struct {
			Text string `json:"text"`
		}
		err = e.Decode(&own)
		text = own.Text
	default:
		var v prompt.Voice
		if e.Kind == events.KindReaction {
			var put events.Reaction
			if err := e.Decode(&put); err != nil {
				return nil, err
			}
			out.Emoji = filesOf(put.Pictures)
		}
		if e.Kind == events.KindEdited {
			var m events.Edited
			if err := e.Decode(&m); err != nil {
				return nil, err
			}
			if out.Emoji = filesOf(m.Emoji); !m.SameFiles {
				out.Files = filesOf(m.Files)
			}
		}
		if v, err = r.voice(ctx, t.Conversation); err == nil {
			text, err = v.Heard(e)
		}
	}
	out.Text = r.passage(text)
	return out, err
}

func occasion(e *events.Event) letterativ1.Occasion {
	switch e.Kind {
	case events.KindLetter:
		return letterativ1.Occasion_OCCASION_LETTER
	case events.KindMessage:
		return letterativ1.Occasion_OCCASION_MESSAGE
	case events.KindNap:
		return letterativ1.Occasion_OCCASION_NAP
	case events.KindReminder:
		var r events.Reminder
		if e.Decode(&r) == nil && r.Preset {
			return letterativ1.Occasion_OCCASION_DAILY
		}
		return letterativ1.Occasion_OCCASION_REMINDER
	case events.KindProgram:
		return letterativ1.Occasion_OCCASION_PROGRAM
	case events.KindPass:
		return letterativ1.Occasion_OCCASION_PASS
	case events.KindCommand:
		return letterativ1.Occasion_OCCASION_COMMAND
	case events.KindTurn:
		return letterativ1.Occasion_OCCASION_TURN
	case events.KindJoined:
		return letterativ1.Occasion_OCCASION_JOINED
	case events.KindStopped:
		return letterativ1.Occasion_OCCASION_STOPPED
	case events.KindResumed:
		return letterativ1.Occasion_OCCASION_RESUMED
	case events.KindGoodbye:
		return letterativ1.Occasion_OCCASION_GOODBYE
	case events.KindMet:
		return letterativ1.Occasion_OCCASION_MET
	case events.KindNudge:
		return letterativ1.Occasion_OCCASION_NUDGE
	case events.KindAwait:
		return letterativ1.Occasion_OCCASION_AWAIT
	case events.KindListener:
		return letterativ1.Occasion_OCCASION_LISTENER
	case events.KindAway:
		return letterativ1.Occasion_OCCASION_AWAY
	case events.KindReaction:
		return letterativ1.Occasion_OCCASION_REACTION
	case events.KindEdited:
		return letterativ1.Occasion_OCCASION_EDIT
	case events.KindSecretSettled:
		return letterativ1.Occasion_OCCASION_SECRET
	case events.KindIM, events.KindRebuilt, events.KindChanged, events.KindProfile, events.KindAvatar, events.KindAccess, events.KindInvited, events.KindGroup, events.KindForward, events.KindTerminal:
		return letterativ1.Occasion_OCCASION_SELF
	}
	return letterativ1.Occasion_OCCASION_ROOM
}

// call is what the model called, without what it left out: every argument has to be
// given, and is null then.
func (r *timelineReader) call(c llm.ToolCall) *letterativ1.TimelineCall {
	out := &letterativ1.TimelineCall{Id: c.ID, Name: c.Name}
	var args map[string]json.RawMessage
	if c.Raw != "" || len(c.Args) > 0 && json.Unmarshal(c.Args, &args) != nil {
		out.Arguments = []*letterativ1.Argument{{Value: r.passage(c.Raw + string(c.Args))}}
		return out
	}
	for _, name := range slices.Sorted(maps.Keys(args)) {
		value := string(args[name])
		var text string
		var plain bytes.Buffer
		switch {
		case value == "null":
			continue
		case json.Unmarshal(args[name], &text) == nil:
			value = text
		case json.Compact(&plain, args[name]) == nil:
			value = plain.String()
		}
		out.Arguments = append(out.Arguments, &letterativ1.Argument{Name: name, Value: r.passage(value)})
	}
	return out
}

func modelCall(provider, model, effort string, absent *timeline.Absent, took int64, u llm.Usage) *letterativ1.ModelCall {
	out := &letterativ1.ModelCall{Provider: provider, Model: model, Effort: effort, TookMs: took}
	if absent != nil {
		out.For = &letterativ1.AbsentModel{Provider: absent.Provider, Model: absent.Model, Why: kinds[absent.Kind].kind}
	}
	if u.Input > 0 { // no request has none: then nothing was counted
		out.InputTokens, out.OutputTokens = &u.Input, &u.Output
		if !u.CachedUnreported {
			out.CachedTokens = &u.Cached
		}
		if u.WrittenReported {
			out.WrittenTokens = &u.Written
		}
	}
	return out
}

func filesOf(of []events.File) []*letterativ1.File {
	var out []*letterativ1.File
	for _, f := range of {
		out = append(out, file(f))
	}
	return out
}

func quote(q *events.Quote) *letterativ1.Quote {
	if q == nil {
		return nil
	}
	return &letterativ1.Quote{Path: q.Path, Line: count(q.Line), Text: q.Text, Removed: q.Removed}
}

func viaOf(m events.Message) string {
	if m.Via == nil {
		return ""
	}
	return m.Via.Name
}
