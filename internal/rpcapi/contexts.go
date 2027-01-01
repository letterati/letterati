package rpcapi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/contexts"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/timeline"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type contextService struct{ Options }

const (
	contextPage = 50
	// maxGlimpse is how many characters of an entry come with a request, which may have
	// hundreds of them. The page has a line for each and asks for the rest once somebody
	// wants to read it.
	maxGlimpse = 200
)

var contextEnds = map[string]letterativ1.ContextEnd{
	contexts.EndedLong: letterativ1.ContextEnd_CONTEXT_END_LONG, contexts.EndedNap: letterativ1.ContextEnd_CONTEXT_END_NAP,
	contexts.EndedInstructions: letterativ1.ContextEnd_CONTEXT_END_INSTRUCTIONS, contexts.EndedMoved: letterativ1.ContextEnd_CONTEXT_END_MOVED,
}

var requestParts = map[string]letterativ1.RequestPart{
	prompt.PartSystem: letterativ1.RequestPart_REQUEST_PART_SYSTEM, prompt.PartTools: letterativ1.RequestPart_REQUEST_PART_TOOLS,
	prompt.PartRoom: letterativ1.RequestPart_REQUEST_PART_ROOM, prompt.PartMemory: letterativ1.RequestPart_REQUEST_PART_MEMORY,
	prompt.PartSkills: letterativ1.RequestPart_REQUEST_PART_SKILLS, prompt.PartHeard: letterativ1.RequestPart_REQUEST_PART_HEARD,
	prompt.PartStep: letterativ1.RequestPart_REQUEST_PART_STEP, prompt.PartResult: letterativ1.RequestPart_REQUEST_PART_RESULT,
	prompt.PartSummary: letterativ1.RequestPart_REQUEST_PART_SUMMARY, prompt.PartNote: letterativ1.RequestPart_REQUEST_PART_NOTE,
	prompt.PartNow: letterativ1.RequestPart_REQUEST_PART_NOW,
}

var tellings = map[string]letterativ1.Telling{
	contexts.TellsSame: letterativ1.Telling_TELLING_SAME, contexts.TellsOther: letterativ1.Telling_TELLING_OTHER, contexts.TellsUnknown: letterativ1.Telling_TELLING_UNKNOWN,
}

var cacheStates = map[string]letterativ1.CacheUse_State{
	contexts.CacheFirst: letterativ1.CacheUse_STATE_FIRST, contexts.CacheHit: letterativ1.CacheUse_STATE_HIT, contexts.CachePartial: letterativ1.CacheUse_STATE_PARTIAL,
	contexts.CacheMiss: letterativ1.CacheUse_STATE_MISS, contexts.CacheUnknown: letterativ1.CacheUse_STATE_UNKNOWN,
}

var cacheWhys = map[string]letterativ1.CacheUse_Why{
	contexts.WhyUnreported: letterativ1.CacheUse_WHY_UNREPORTED, contexts.WhyNotCounted: letterativ1.CacheUse_WHY_NOT_COUNTED, contexts.WhyNotCached: letterativ1.CacheUse_WHY_NOT_CACHED,
	contexts.WhyModel: letterativ1.CacheUse_WHY_MODEL, contexts.WhyExpired: letterativ1.CacheUse_WHY_EXPIRED, contexts.WhyChanged: letterativ1.CacheUse_WHY_CHANGED,
	contexts.WhyNoTools: letterativ1.CacheUse_WHY_NO_TOOLS, contexts.WhyProvider: letterativ1.CacheUse_WHY_PROVIDER,
}

// placed adds to a call of a model where it was made and how it used the cache.
func placed(m *letterativ1.ModelCall, p contexts.Place) *letterativ1.ModelCall {
	if p.Number == 0 {
		return m
	}
	m.Context = &letterativ1.ContextPlace{Id: p.Context.String(), Number: count(p.Number)}
	if p.Call.Kind == timeline.KindStep {
		m.Context.Position = count(p.Call.Shown + 1)
	}
	m.Cache = &letterativ1.CacheUse{
		State: cacheStates[p.Use.State], Why: cacheWhys[p.Use.Why], ExpectedTokens: p.Use.Expected,
		BeforeProvider: p.Use.Before.Provider, BeforeModel: p.Use.Before.Model, KeptSeconds: count(int(p.Use.Kept / time.Second)),
	}
	return m
}

func (s *contextService) ListContexts(ctx context.Context, req *connect.Request[letterativ1.ListContextsRequest]) (*connect.Response[letterativ1.ListContextsResponse], error) {
	r, err := s.reader(ctx, req.Msg.GetAgentId(), 0)
	if err != nil {
		return nil, err
	}
	o := contexts.Query{Agent: r.agent.ID, Before: int(req.Msg.GetBefore()), Most: contextPage}
	if in := req.Msg.GetConversationId(); in != "" {
		if o.Conversation, err = uuid.Parse(in); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	list, older, err := contexts.List(ctx, s.Pool, o)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListContextsResponse{Older: older}
	if res.Rooms, err = r.places(ctx); err != nil {
		return nil, err
	}
	for _, c := range list {
		res.Contexts = append(res.Contexts, summaryOf(c, res.GetRooms()))
	}
	return connect.NewResponse(res), nil
}

func (s *contextService) GetContext(ctx context.Context, req *connect.Request[letterativ1.GetContextRequest]) (*connect.Response[letterativ1.GetContextResponse], error) {
	r, err := s.reader(ctx, req.Msg.GetAgentId(), 0)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	c, err := contexts.One(ctx, s.Pool, r.agent.ID, id)
	if err != nil {
		return nil, noContext(err)
	}
	in, err := r.places(ctx)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.GetContextResponse{Context: summaryOf(c, in)}
	for i, call := range c.Calls {
		var before *contexts.Call
		step := &letterativ1.ContextStep{
			Id: call.Seq, At: timestamppb.New(call.At), Shown: count(call.Shown), Summary: call.Kind == timeline.KindSummary,
		}
		if i > 0 {
			before = &c.Calls[i-1]
			step.SinceMs = call.At.Sub(before.At).Milliseconds()
		}
		step.Model = placed(modelCall(call.Target.Provider, call.Target.Model, call.Target.Effort, call.For, call.TookMS, call.Usage),
			contexts.Place{Context: c.ID, Number: c.Number, Call: call, Use: contexts.Judge(before, call)})
		res.Steps = append(res.Steps, step)
	}
	return connect.NewResponse(res), nil
}

func (s *contextService) GetContextStep(ctx context.Context, req *connect.Request[letterativ1.GetContextStepRequest]) (*connect.Response[letterativ1.GetContextStepResponse], error) {
	r, sent, err := s.rebuild(ctx, req.Msg.GetAgentId(), req.Msg.GetContextId(), req.Msg.GetStep())
	if err != nil {
		return nil, err
	}
	res := &letterativ1.GetContextStepResponse{Telling: tellings[sent.Tells]}
	if sent.At > 0 {
		res.Before = count(sent.Context.Calls[sent.At-1].Shown)
	}
	for _, p := range sent.Sizes() {
		res.Parts = append(res.Parts, &letterativ1.ContextPart{Part: requestParts[p.Part], Tokens: p.Tokens})
	}
	for _, p := range sent.Pieces {
		if !entryIn(p) {
			if p.Part == prompt.PartNow {
				res.Now = p.Text
			} else if part := requestParts[p.Part]; p.Text != "" && !slices.Contains(res.Head, part) {
				res.Head = append(res.Head, part)
			}
			continue
		}
		it := &letterativ1.ContextItem{
			Position: count(len(res.GetItems()) + 1), Part: requestParts[p.Part], Id: p.Seq, Text: r.passage(p.Text),
			Short: p.Short, Empty: p.Empty, Reasoning: p.Thought, Calls: count(p.Calls),
		}
		if short := prompt.Outline(p.Text); p.Part == prompt.PartHeard && len(short) < len(p.Text) {
			it.Text = &letterativ1.Passage{Text: r.passage(short).GetText(), Length: count(utf8.RuneCountInString(p.Text))}
		}
		for _, f := range p.Pictures {
			it.Pictures = append(it.Pictures, f.Name)
		}
		res.Items = append(res.Items, it)
	}
	return connect.NewResponse(res), nil
}

func (s *contextService) GetContextText(ctx context.Context, req *connect.Request[letterativ1.GetContextTextRequest]) (*connect.Response[letterativ1.GetContextTextResponse], error) {
	_, sent, err := s.rebuild(ctx, req.Msg.GetAgentId(), req.Msg.GetContextId(), req.Msg.GetStep())
	if err != nil {
		return nil, err
	}
	if head := req.Msg.GetHead(); head != letterativ1.RequestPart_REQUEST_PART_UNSPECIFIED {
		// The memories are two pieces of one part.
		var texts []string
		for _, p := range sent.Pieces {
			if !entryIn(p) && requestParts[p.Part] == head {
				texts = append(texts, p.Text)
			}
		}
		if len(texts) == 0 {
			return nil, noContext(contexts.ErrNone)
		}
		return connect.NewResponse(&letterativ1.GetContextTextResponse{Text: strings.Join(texts, "\n\n")}), nil
	}
	position := 0
	i := slices.IndexFunc(sent.Pieces, func(p prompt.Piece) bool {
		if !entryIn(p) {
			return false
		}
		position++
		return position == int(req.Msg.GetPosition())
	})
	if i < 0 {
		return nil, noContext(contexts.ErrNone)
	}
	return connect.NewResponse(&letterativ1.GetContextTextResponse{Text: sent.Pieces[i].Text}), nil
}

// entryIn reports whether a piece of a request is an entry of the context, and not what
// stands around them.
func entryIn(p prompt.Piece) bool {
	switch p.Part {
	case prompt.PartHeard, prompt.PartStep, prompt.PartResult, prompt.PartNote, prompt.PartSummary:
		return true
	}
	return false
}

func (s *contextService) rebuild(ctx context.Context, agent, id string, step int64) (*timelineReader, contexts.Request, error) {
	r, err := s.reader(ctx, agent, maxGlimpse)
	if err != nil {
		return nil, contexts.Request{}, err
	}
	c, err := uuid.Parse(id)
	if err != nil {
		return nil, contexts.Request{}, connect.NewError(connect.CodeInvalidArgument, err)
	}
	sent, err := contexts.Rebuild(ctx, s.Pool, r.agent, roomsAt(s.Runner), c, step)
	return r, sent, noContext(err)
}

func noContext(err error) error {
	if errors.Is(err, contexts.ErrNone) {
		return connect.NewError(connect.CodeNotFound, err)
	}
	return err
}

func summaryOf(c *contexts.Context, in []*letterativ1.TimelineRoom) *letterativ1.ContextSummary {
	out := &letterativ1.ContextSummary{
		Id: c.ID.String(), Number: count(c.Number), ConversationId: c.Conversation.String(), Began: timestamppb.New(c.Began), Ended: contextEnds[c.Ended],
		Previous: linkTo(c.Before), Next: linkTo(c.After), Steps: count(len(c.Calls)),
	}
	if i := slices.IndexFunc(in, func(r *letterativ1.TimelineRoom) bool { return r.GetId() == out.GetConversationId() }); i >= 0 {
		out.Room = in[i]
	}
	if c.Closed != nil {
		out.Closed = timestamppb.New(*c.Closed)
	}
	var input, cached int64
	for _, call := range c.Calls {
		if !call.Usage.CachedUnreported {
			input, cached = input+call.Usage.Input, cached+call.Usage.Cached
		}
	}
	if input > 0 {
		share := float64(cached) / float64(input)
		out.Cached = &share
	}
	if len(c.Calls) > 0 {
		last := c.Calls[len(c.Calls)-1]
		if last.Usage.Input > 0 {
			out.InputTokens = &last.Usage.Input
		}
		if last.Sent != nil {
			out.MostTokens = int64(last.Sent.Most)
		}
	}
	return out
}

func linkTo(c *contexts.Context) *letterativ1.ContextLink {
	if c == nil {
		return nil
	}
	return &letterativ1.ContextLink{Id: c.ID.String(), Number: count(c.Number), Ended: contextEnds[c.Ended]}
}
