package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/rooms"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type groupService struct{ Options }

var groupAccesses = map[letterativ1.GroupAccess]string{
	letterativ1.GroupAccess_GROUP_ACCESS_UNSPECIFIED: rooms.Undecided, letterativ1.GroupAccess_GROUP_ACCESS_ALLOWED: rooms.Allowed,
	letterativ1.GroupAccess_GROUP_ACCESS_MUTED: rooms.Muted, letterativ1.GroupAccess_GROUP_ACCESS_BLOCKED: rooms.Blocked,
}

func (s *groupService) ListGroups(ctx context.Context, req *connect.Request[letterativ1.ListGroupsRequest]) (*connect.Response[letterativ1.ListGroupsResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, wakes, err := s.Rooms.Groups(ctx, ids[0])
	if err != nil {
		return nil, contactError(err)
	}
	res := &letterativ1.ListGroupsResponse{Wakes: count(wakes)}
	for _, g := range all {
		one, err := s.group(g)
		if err != nil {
			return nil, err
		}
		res.Groups = append(res.Groups, one)
	}
	deaf, err := s.IM.Deaf(ctx, ids[0])
	if err != nil {
		return nil, err
	}
	for _, d := range deaf {
		res.Deaf = append(res.Deaf, &letterativ1.GroupDeafness{Platform: d.Platform, Name: d.Name, Account: d.Account})
	}
	return connect.NewResponse(res), nil
}

func (s *groupService) GetGroup(ctx context.Context, req *connect.Request[letterativ1.GetGroupRequest]) (*connect.Response[letterativ1.GetGroupResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	g, err := s.Rooms.Group(ctx, ids[0])
	if err != nil {
		return nil, contactError(err)
	}
	res := &letterativ1.GetGroupResponse{}
	if res.Group, err = s.group(g); err != nil {
		return nil, err
	}
	people, err := s.Rooms.PeopleIn(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	for _, p := range people {
		res.People = append(res.People, &letterativ1.GroupPerson{Id: p.ID.String(), Name: p.Name, Handle: p.Handle})
	}
	return connect.NewResponse(res), nil
}

func (s *groupService) SetGroupAccess(ctx context.Context, req *connect.Request[letterativ1.SetGroupAccessRequest]) (*connect.Response[letterativ1.SetGroupAccessResponse], error) {
	ids, err := parse(req.Msg.GetId(), req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	access, ok := groupAccesses[req.Msg.GetAccess()]
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, rooms.ErrInvalid)
	}
	if err := s.Rooms.SetGroupAccess(ctx, ids[0], ids[1], access); err != nil {
		return nil, contactError(err)
	}
	s.IM.Changed() // what waited to be sent there is dropped, and the account may have to leave
	return connect.NewResponse(&letterativ1.SetGroupAccessResponse{}), nil
}

func (s *groupService) SetGroupRules(ctx context.Context, req *connect.Request[letterativ1.SetGroupRulesRequest]) (*connect.Response[letterativ1.SetGroupRulesResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	if err := s.Rooms.SetGroupRules(ctx, ids[0], int(req.Msg.GetWakes())); err != nil {
		return nil, contactError(err)
	}
	s.IM.Changed()
	return connect.NewResponse(&letterativ1.SetGroupRulesResponse{}), nil
}

func (s *groupService) CheckGroupHearing(ctx context.Context, req *connect.Request[letterativ1.CheckGroupHearingRequest]) (*connect.Response[letterativ1.CheckGroupHearingResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	if err := s.IM.CheckHearing(ctx, ids[0]); err != nil {
		s.Log.Warn("a messaging account cannot tell what it hears in groups", "agent", ids[0], "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("a platform cannot be reached"))
	}
	return connect.NewResponse(&letterativ1.CheckGroupHearingResponse{}), nil
}

func (s *groupService) GetGroupMemory(ctx context.Context, req *connect.Request[letterativ1.GetGroupMemoryRequest]) (*connect.Response[letterativ1.GetGroupMemoryResponse], error) {
	ids, err := parse(req.Msg.GetId(), req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := s.Rooms.GroupMemory(ctx, ids[0], ids[1])
	if err != nil {
		return nil, contactError(err)
	}
	res := &letterativ1.GetGroupMemoryResponse{Max: memory.MaxDocument}
	for _, v := range all {
		res.Versions = append(res.Versions, remembered(memory.Version{Version: v.Version, Text: v.Text, At: v.At}))
	}
	return connect.NewResponse(res), nil
}

func (s *groupService) SetGroupMemory(ctx context.Context, req *connect.Request[letterativ1.SetGroupMemoryRequest]) (*connect.Response[letterativ1.SetGroupMemoryResponse], error) {
	ids, err := parse(req.Msg.GetId(), req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	switch err := s.Rooms.SetGroupMemory(ctx, ids[0], ids[1], req.Msg.GetText(), int(req.Msg.GetBasedOn())); {
	case errors.Is(err, memory.ErrChanged):
		return nil, connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, memory.ErrLong):
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	case err != nil:
		return nil, contactError(err)
	}
	return connect.NewResponse(&letterativ1.SetGroupMemoryResponse{}), nil
}

func (s *groupService) group(g rooms.GroupChat) (*letterativ1.Group, error) {
	out := &letterativ1.Group{Id: g.ID.String(), Name: g.Name, Platform: g.PlatformName, LastMessageAt: timestamppb.New(g.LastAt), Unread: count(g.Unread)}
	if g.Recipient != uuid.Nil {
		out.RecipientId = g.Recipient.String()
	}
	for _, a := range g.Agents {
		self, err := s.member(a.Self)
		if err != nil {
			return nil, err
		}
		one := &letterativ1.GroupAgent{
			AgentId: a.Agent.String(), Present: a.Present, InvitedByUser: a.ByUser, Inviter: a.Inviter, JoinedAt: timestamppb.New(a.JoinedAt), Member: self,
		}
		for to, access := range groupAccesses {
			if access == a.Access {
				one.Access = to
			}
		}
		if !a.NextAt.IsZero() {
			one.NextAt = timestamppb.New(a.NextAt)
		}
		out.Agents = append(out.Agents, one)
	}
	return out, nil
}
