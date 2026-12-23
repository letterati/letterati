package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type agentService struct{ Options }

func (s *agentService) WatchAgents(ctx context.Context, _ *connect.Request[letterativ1.WatchAgentsRequest], stream *connect.ServerStream[letterativ1.WatchAgentsResponse]) error {
	return s.watch(ctx, func() error {
		list, err := s.Agents.List(ctx)
		if err != nil {
			return err
		}
		res := &letterativ1.WatchAgentsResponse{}
		for _, a := range list {
			res.Agents = append(res.Agents, s.agent(a))
		}
		return stream.Send(res)
	})
}

func (s *agentService) agent(a agents.Agent) *letterativ1.Agent {
	out := &letterativ1.Agent{Id: a.ID.String(), Name: a.Name, About: a.About, Awake: a.Awake, MainConversationId: a.Conversation.String()}
	if a.Hue != nil {
		hue := int32(*a.Hue) //nolint:gosec // 0 to 359
		out.Hue = &hue
	}
	if since := s.Runner.WorkingSince(a.Member); !since.IsZero() {
		out.WorkingSince = timestamppb.New(since)
	}
	if p := a.Problem; p != nil {
		out.Problem = modelProblem(&llm.Error{Kind: p.Kind, Provider: p.Provider})
		out.Problem.Detail = p.Detail
	}
	return out
}

func (s *agentService) WriteFirstLetter(ctx context.Context, req *connect.Request[letterativ1.WriteFirstLetterRequest]) (*connect.Response[letterativ1.WriteFirstLetterResponse], error) {
	l := req.Msg.GetLetter()
	err := s.Agents.Write(ctx, agents.First{
		Letter: events.Letter{To: l.GetTo(), Text: l.GetText(), Sign: l.GetSign(), Place: l.GetPlace()},
		About:  req.Msg.GetAbout(), Language: req.Msg.GetLanguage(), TZ: req.Msg.GetTimeZone(),
	})
	if err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.WriteFirstLetterResponse{}), nil
}

func (s *agentService) SetLanguage(ctx context.Context, req *connect.Request[letterativ1.SetLanguageRequest]) (*connect.Response[letterativ1.SetLanguageResponse], error) {
	if err := s.Agents.SetLanguage(ctx, req.Msg.GetLanguage()); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SetLanguageResponse{}), nil
}

func agentError(err error) error {
	switch {
	case errors.Is(err, agents.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, agents.ErrExists):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return err
}

type conversationService struct{ Options }

func (s *conversationService) WatchConversation(ctx context.Context, req *connect.Request[letterativ1.WatchConversationRequest], stream *connect.ServerStream[letterativ1.WatchConversationResponse]) error {
	id, err := uuid.Parse(req.Msg.GetConversationId())
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	list, err := s.Agents.List(ctx)
	if err != nil {
		return err
	}
	isAgent := map[uuid.UUID]bool{}
	for _, a := range list {
		isAgent[a.ID] = true
	}
	after := req.Msg.GetAfter()
	return s.watch(ctx, func() error {
		found, err := events.After(ctx, s.Pool, id, after)
		if err != nil {
			return err
		}
		res := &letterativ1.WatchConversationResponse{}
		for _, e := range found {
			m, err := event(e, isAgent[e.Author])
			if err != nil {
				return err
			}
			res.Events, after = append(res.Events, m), e.ID
		}
		return stream.Send(res)
	})
}

func event(e events.Event, byAgent bool) (*letterativ1.Event, error) {
	out := &letterativ1.Event{Id: e.ID, At: timestamppb.New(e.At), TimeZone: e.TZ}
	if byAgent {
		out.AgentId = e.Author.String()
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

// watch calls send now and after every ring, until the page leaves. A line
// that carries nothing for long is cut by proxies, so it is also sent then.
func (o Options) watch(ctx context.Context, send func() error) error {
	for {
		ring := o.Bell.Next()
		if err := send(); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ring:
		case <-o.Clock.After(heartbeat):
		}
	}
}
