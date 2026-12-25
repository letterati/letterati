package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/rooms"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type contactService struct{ Options }

var accesses = map[letterativ1.Access]string{
	letterativ1.Access_ACCESS_UNSPECIFIED: rooms.Undecided, letterativ1.Access_ACCESS_ALLOWED: rooms.Allowed, letterativ1.Access_ACCESS_BLOCKED: rooms.Blocked,
}

func (s *contactService) ListContacts(ctx context.Context, req *connect.Request[letterativ1.ListContactsRequest]) (*connect.Response[letterativ1.ListContactsResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := s.Rooms.Contacts(ctx, ids[0])
	if err != nil {
		return nil, contactError(err)
	}
	res := &letterativ1.ListContactsResponse{
		Rules:   &letterativ1.ContactRules{Open: all.Open, Wakes: int32(all.Turns)}, //nolint:gosec // at most rooms.MaxTurns
		Allowed: int32(all.Allowed), Refused: int32(all.Refused),                    //nolint:gosec // nobody has that many
	}
	for _, c := range all.Chats {
		one, err := s.contact(c)
		if err != nil {
			return nil, err
		}
		res.Contacts = append(res.Contacts, one)
	}
	return connect.NewResponse(res), nil
}

func (s *contactService) GetContact(ctx context.Context, req *connect.Request[letterativ1.GetContactRequest]) (*connect.Response[letterativ1.GetContactResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	c, err := s.Rooms.Contact(ctx, ids[0])
	if err != nil {
		return nil, contactError(err)
	}
	one, err := s.contact(c)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.GetContactResponse{Contact: one}), nil
}

func (s *contactService) SetAccess(ctx context.Context, req *connect.Request[letterativ1.SetAccessRequest]) (*connect.Response[letterativ1.SetAccessResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	access, ok := accesses[req.Msg.GetAccess()]
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, rooms.ErrInvalid)
	}
	if err := s.Rooms.SetAccess(ctx, ids[0], access); err != nil {
		return nil, contactError(err)
	}
	s.IM.Changed() // what waited to be sent to them is dropped
	return connect.NewResponse(&letterativ1.SetAccessResponse{}), nil
}

func (s *contactService) SetContactRules(ctx context.Context, req *connect.Request[letterativ1.SetContactRulesRequest]) (*connect.Response[letterativ1.SetContactRulesResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	if err := s.Rooms.SetRules(ctx, ids[0], req.Msg.GetRules().GetOpen(), int(req.Msg.GetRules().GetWakes())); err != nil {
		return nil, contactError(err)
	}
	s.IM.Changed()
	return connect.NewResponse(&letterativ1.SetContactRulesResponse{}), nil
}

func (s *contactService) contact(c rooms.PrivateChat) (*letterativ1.Contact, error) {
	self, err := s.member(c.Self)
	if err != nil {
		return nil, err
	}
	out := &letterativ1.Contact{
		Id: c.ID.String(), AgentId: c.Agent.String(), PersonId: c.Person.String(), Name: c.Name, Handle: c.Handle, Platform: c.PlatformName,
		Open: c.Open, Stopped: c.Stopped, LastMessageAt: timestamppb.New(c.LastAt), Agent: self,
		Unread: int32(c.Unread), //nolint:gosec // counted in 32 bits
	}
	for to, access := range accesses {
		if access == c.Access {
			out.Access = to
		}
	}
	if !c.NextAt.IsZero() {
		out.NextAt = timestamppb.New(c.NextAt)
	}
	return out, nil
}

func contactError(err error) error {
	switch {
	case errors.Is(err, agents.ErrNobody):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, agents.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return err
}
