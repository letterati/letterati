package rpcapi

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type agentService struct{ Options }

func (o Options) agent(a agents.Agent) *letterativ1.Agent {
	out := &letterativ1.Agent{
		Id: a.ID.String(), Name: a.Name, About: a.About, Awake: a.Awake, MainConversationId: a.Conversation.String(),
		Unread: int32(a.Unread), //nolint:gosec // counted in 32 bits
	}
	if a.Model != nil {
		out.Model = &letterativ1.ChatModel{Provider: a.Model.Provider, Model: a.Model.Model}
	}
	if a.Hue != nil {
		hue := int32(*a.Hue) //nolint:gosec // 0 to 359
		out.Hue = &hue
	}
	if since := o.Runner.WorkingSince(a.Member); !since.IsZero() {
		out.WorkingSince = timestamppb.New(since)
	}
	if p := a.Problem; p != nil {
		out.Problem = modelProblem(&llm.Error{Kind: p.Kind, Provider: p.Provider})
		out.Problem.Detail = p.Detail
	}
	return out
}

func (s *agentService) WriteFirstLetter(ctx context.Context, req *connect.Request[letterativ1.WriteFirstLetterRequest]) (*connect.Response[letterativ1.WriteFirstLetterResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	l := req.Msg.GetLetter()
	err = s.Agents.Write(ctx, agents.First{
		Agent: id, Model: target(req.Msg.GetModel()),
		Letter: events.Letter{To: l.GetTo(), Text: l.GetText(), Sign: l.GetSign(), Place: l.GetPlace()},
		About:  req.Msg.GetAbout(), Language: req.Msg.GetLanguage(), TZ: req.Msg.GetTimeZone(),
	})
	if err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.WriteFirstLetterResponse{}), nil
}

func (s *agentService) WithdrawLetter(ctx context.Context, req *connect.Request[letterativ1.WithdrawLetterRequest]) (*connect.Response[letterativ1.WithdrawLetterResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.Withdraw(ctx, id); err != nil {
		return nil, agentError(err)
	}
	s.Spaces.Notify() // it may have had some
	return connect.NewResponse(&letterativ1.WithdrawLetterResponse{}), nil
}

func (s *agentService) SetModel(ctx context.Context, req *connect.Request[letterativ1.SetModelRequest]) (*connect.Response[letterativ1.SetModelResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Models.SetOwn(ctx, id, models.Chat, target(req.Msg.GetModel())); err != nil {
		return nil, modelError(err)
	}
	s.Bell.Ring()
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.SetModelResponse{}), nil
}

func target(m *letterativ1.ChatModel) *llm.Target {
	if m == nil {
		return nil
	}
	return &llm.Target{Provider: m.GetProvider(), Model: m.GetModel()}
}

func (s *agentService) SetLanguage(ctx context.Context, req *connect.Request[letterativ1.SetLanguageRequest]) (*connect.Response[letterativ1.SetLanguageResponse], error) {
	if err := s.Agents.SetLanguage(ctx, req.Msg.GetLanguage()); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SetLanguageResponse{}), nil
}

func (s *agentService) TryAgain(ctx context.Context, _ *connect.Request[letterativ1.TryAgainRequest]) (*connect.Response[letterativ1.TryAgainResponse], error) {
	if err := s.Agents.TryAgain(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.TryAgainResponse{}), nil
}

func agentError(err error) error {
	switch {
	case errors.Is(err, agents.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, agents.ErrExists), errors.Is(err, agents.ErrNobody):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return modelError(err)
}

type conversationService struct{ Options }

// pageSize is how many events a page is given at a time.
const pageSize = 60

func (s *conversationService) ListEvents(ctx context.Context, req *connect.Request[letterativ1.ListEventsRequest]) (*connect.Response[letterativ1.ListEventsResponse], error) {
	id, err := uuid.Parse(req.Msg.GetConversationId())
	if err != nil || req.Msg.GetBefore() < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no such conversation or event"))
	}
	found, more, err := events.Before(ctx, s.Pool, id, req.Msg.GetBefore(), pageSize)
	if err != nil {
		return nil, err
	}
	out, err := s.events(ctx, found)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.ListEventsResponse{Events: out, More: more}), nil
}

func (s *conversationService) Say(ctx context.Context, req *connect.Request[letterativ1.SayRequest]) (*connect.Response[letterativ1.SayResponse], error) {
	conversation, err := uuid.Parse(req.Msg.GetConversationId())
	id, err2 := uuid.Parse(req.Msg.GetId())
	if err := errors.Join(err, err2); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.Say(ctx, agents.Said{Conversation: conversation, ID: id, Text: req.Msg.GetText(), TZ: req.Msg.GetTimeZone()}); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SayResponse{}), nil
}

func (s *conversationService) MarkRead(ctx context.Context, req *connect.Request[letterativ1.MarkReadRequest]) (*connect.Response[letterativ1.MarkReadResponse], error) {
	id, err := uuid.Parse(req.Msg.GetConversationId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.MarkRead(ctx, id, req.Msg.GetEventId()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.MarkReadResponse{}), nil
}

func (s *conversationService) events(ctx context.Context, found []events.Event) ([]*letterativ1.Event, error) {
	list, err := s.Agents.List(ctx)
	if err != nil {
		return nil, err
	}
	return told(found, list)
}

// told is what a page is told of what happened: what was said. The rest
// happens in no conversation.
func told(found []events.Event, list []agents.Agent) ([]*letterativ1.Event, error) {
	var out []*letterativ1.Event
	for _, e := range found {
		if e.Conversation == uuid.Nil {
			continue
		}
		byAgent := slices.ContainsFunc(list, func(a agents.Agent) bool { return a.ID == e.Author })
		one, err := event(e, byAgent)
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, nil
}

func event(e events.Event, byAgent bool) (*letterativ1.Event, error) {
	out := &letterativ1.Event{Id: e.ID, At: timestamppb.New(e.At), TimeZone: e.TZ, ConversationId: e.Conversation.String()}
	if byAgent {
		out.AgentId = e.Author.String()
	}
	if id, ok := strings.CutPrefix(e.RequestID, agents.UserRequest); ok {
		out.SentId = id
	}
	switch e.Kind {
	case events.KindLetter:
		var l events.Letter
		if err := e.Decode(&l); err != nil {
			return nil, err
		}
		out.Body = &letterativ1.Event_Letter{Letter: &letterativ1.Letter{To: l.To, Text: l.Text, Sign: l.Sign, Place: l.Place}}
	case events.KindMessage:
		var m events.Message
		if err := e.Decode(&m); err != nil {
			return nil, err
		}
		out.Body = &letterativ1.Event_Message{Message: &letterativ1.Message{Text: m.Text}}
	}
	return out, nil
}
