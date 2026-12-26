package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/forward"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type forwardService struct{ Options }

var forwardStates = map[forward.State]letterativ1.ForwardState{
	forward.StateThere:      letterativ1.ForwardState_FORWARD_STATE_THERE,
	forward.StateSilent:     letterativ1.ForwardState_FORWARD_STATE_SILENT,
	forward.StateMissing:    letterativ1.ForwardState_FORWARD_STATE_MISSING,
	forward.StateUnreadable: letterativ1.ForwardState_FORWARD_STATE_UNREADABLE,
}

func (s *forwardService) ListForwards(ctx context.Context, req *connect.Request[letterativ1.ListForwardsRequest]) (*connect.Response[letterativ1.ListForwardsResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := s.Forwards.Look(ctx, ids[0])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListForwardsResponse{Ready: s.Forwards.Ready()}
	for _, f := range all {
		out := &letterativ1.Forward{
			Id: f.ID.String(), Name: f.Name, SpaceId: f.Space.String(), Public: f.Public, Url: f.Link, State: forwardStates[f.State], CreatedAt: at(f.CreatedAt),
			To: &letterativ1.Forward_Path{Path: f.To.Path},
		}
		if f.To.Path == "" {
			out.To = &letterativ1.Forward_Port{Port: int32(f.To.Port)} //nolint:gosec // at most 65535
		}
		res.Forwards = append(res.Forwards, out)
	}
	return connect.NewResponse(res), nil
}

func (s *forwardService) CloseForward(ctx context.Context, req *connect.Request[letterativ1.CloseForwardRequest]) (*connect.Response[letterativ1.CloseForwardResponse], error) {
	ids, err := parse(req.Msg.GetForwardId())
	if err == nil {
		err = forwardError(s.Forwards.CloseByUser(ctx, ids[0]))
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.CloseForwardResponse{}), nil
}

func (s *forwardService) SetForwardPublic(ctx context.Context, req *connect.Request[letterativ1.SetForwardPublicRequest]) (*connect.Response[letterativ1.SetForwardPublicResponse], error) {
	ids, err := parse(req.Msg.GetForwardId())
	if err == nil {
		err = forwardError(s.Forwards.SetPublic(ctx, ids[0], req.Msg.GetPublic()))
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.SetForwardPublicResponse{}), nil
}

func (s *forwardService) EnterForward(ctx context.Context, req *connect.Request[letterativ1.EnterForwardRequest]) (*connect.Response[letterativ1.EnterForwardResponse], error) {
	url, err := s.Forwards.Enter(ctx, auth.SessionKey(s.token(req.Header())), req.Msg.GetName(), req.Msg.GetPath())
	if err != nil {
		return nil, forwardError(err)
	}
	return connect.NewResponse(&letterativ1.EnterForwardResponse{Url: url}), nil
}

func forwardError(err error) error {
	if errors.Is(err, forward.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, err)
	}
	return err
}
