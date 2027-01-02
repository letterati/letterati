package rpcapi

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/rooms"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type roomService struct{ Options }

func (o Options) rooms(ctx context.Context, archived bool) ([]*letterativ1.Room, error) {
	list, err := o.Rooms.List(ctx, archived)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(list))
	for i, r := range list {
		ids[i] = r.ID
	}
	coding, err := o.Coding.In(ctx, ids)
	if err != nil {
		return nil, err
	}
	former, err := o.Coding.Former(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*letterativ1.Room, len(list))
	for i, r := range list {
		out[i] = &letterativ1.Room{
			Id: r.ID.String(), Topic: r.Topic, LastMessageAt: timestamppb.New(r.LastAt),
			Unread: int32(r.Unread), //nolint:gosec // counted in 32 bits
			Pinned: r.Pinned, LastMessage: r.LastMessage, UnderWay: &letterativ1.UnderWay{},
		}
		if c := coding[r.ID]; c != nil {
			out[i].CodingAgent, out[i].UnderWay = codingAgent(c), underWay(c)
		}
		for _, f := range former[r.ID] {
			out[i].FormerCodingAgents = append(out[i].FormerCodingAgents, &letterativ1.FormerCodingAgent{Id: f.ID.String(), Vendor: vendors[f.Vendor], Revision: f.Revision})
		}
		if r.Place.Directory != "" {
			out[i].Place = &letterativ1.RoomPlace{SpaceName: r.Place.Name, Directory: r.Place.Directory}
			if r.Place.Space != uuid.Nil {
				out[i].Place.SpaceId = r.Place.Space.String()
			}
		}
		if r.Recipient != uuid.Nil {
			out[i].Recipient = r.Recipient.String()
		}
		for who, n := range r.Unseen {
			if out[i].Unseen == nil {
				out[i].Unseen = map[string]int32{}
			}
			out[i].Unseen[who.String()] = int32(n) //nolint:gosec // counted in 32 bits
		}
		if !r.NextAt.IsZero() {
			out[i].NextAt = timestamppb.New(r.NextAt)
		}
		if !r.ArchivedAt.IsZero() {
			out[i].ArchivedAt = timestamppb.New(r.ArchivedAt)
		}
		for _, m := range r.Agents {
			one, err := o.member(m)
			if err != nil {
				return nil, err
			}
			out[i].Members = append(out[i].Members, one)
		}
	}
	return out, nil
}

func underWay(c *codingagent.Agent) *letterativ1.UnderWay {
	subagents, commands := c.UnderWay()
	out := &letterativ1.UnderWay{Subagents: count(subagents), BackgroundCommands: count(commands)}
	if c.Turn != nil {
		out.Turns = 1
	}
	return out
}

func (o Options) member(m rooms.Member) (*letterativ1.RoomMember, error) {
	p, err := agents.ReadProblem(m.Problem)
	if err != nil {
		return nil, err
	}
	one := &letterativ1.RoomMember{AgentId: m.Agent.String(), Problem: problem(p)}
	if since := o.Runner.WorkingSince(m.ID); !since.IsZero() {
		one.WorkingSince, one.WorkingIn = timestamppb.New(since), o.Runner.WorkingIn(m.ID)
		one.Searching = o.Runner.Searching(m.ID)
	}
	return one, nil
}

// changed is how a call ends that returns nothing.
func changed[T any](res *T, err error) (*connect.Response[T], error) {
	if err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(res), nil
}

func (s *roomService) Open(ctx context.Context, req *connect.Request[letterativ1.OpenRequest]) (*connect.Response[letterativ1.OpenResponse], error) {
	all, err := parse(append([]string{req.Msg.GetId()}, req.Msg.GetAgentIds()...)...)
	if err != nil {
		return nil, err
	}
	files, err := parse(req.Msg.GetFileIds()...)
	if err != nil {
		return nil, err
	}
	in, directory, err := placeOf(req.Msg)
	if err != nil {
		return nil, err
	}
	o := rooms.Opening{ID: all[0], With: all[1:], Text: req.Msg.GetText(), TZ: req.Msg.GetTimeZone(), Files: files}
	if in == uuid.Nil {
		return changed(&letterativ1.OpenResponse{}, s.Rooms.Open(ctx, o))
	}
	if err := s.Coding.OpenRoom(ctx, o, in, directory); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.OpenResponse{}), nil
}

func (s *roomService) Invite(ctx context.Context, req *connect.Request[letterativ1.InviteRequest]) (*connect.Response[letterativ1.InviteResponse], error) {
	both, err := parse(req.Msg.GetRoomId(), req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	return changed(&letterativ1.InviteResponse{}, s.Rooms.Invite(ctx, both[0], both[1]))
}

func (s *roomService) Remove(ctx context.Context, req *connect.Request[letterativ1.RemoveRequest]) (*connect.Response[letterativ1.RemoveResponse], error) {
	both, err := parse(req.Msg.GetRoomId(), req.Msg.GetMemberId())
	if err != nil {
		return nil, err
	}
	return changed(&letterativ1.RemoveResponse{}, s.Rooms.Remove(ctx, both[0], both[1]))
}

func (s *roomService) SetRecipient(ctx context.Context, req *connect.Request[letterativ1.SetRecipientRequest]) (*connect.Response[letterativ1.SetRecipientResponse], error) {
	both, err := parse(req.Msg.GetRoomId(), req.Msg.GetMemberId())
	if err != nil {
		return nil, err
	}
	return changed(&letterativ1.SetRecipientResponse{}, s.Rooms.SpeakTo(ctx, both[0], both[1]))
}

func (s *roomService) Nudge(ctx context.Context, req *connect.Request[letterativ1.NudgeRequest]) (*connect.Response[letterativ1.NudgeResponse], error) {
	all, err := parse(req.Msg.GetRoomId(), req.Msg.GetId(), req.Msg.GetMemberId())
	if err != nil {
		return nil, err
	}
	return changed(&letterativ1.NudgeResponse{}, s.Rooms.Nudge(ctx, all[0], all[1], all[2], req.Msg.GetTimeZone()))
}

func (s *roomService) Rename(ctx context.Context, req *connect.Request[letterativ1.RenameRequest]) (*connect.Response[letterativ1.RenameResponse], error) {
	id, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	return changed(&letterativ1.RenameResponse{}, s.Rooms.Rename(ctx, id[0], req.Msg.GetTopic()))
}

func (s *roomService) Stop(ctx context.Context, req *connect.Request[letterativ1.StopRequest]) (*connect.Response[letterativ1.StopResponse], error) {
	id, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	return changed(&letterativ1.StopResponse{}, s.Rooms.Stop(ctx, id[0]))
}

func (s *roomService) Archive(ctx context.Context, req *connect.Request[letterativ1.ArchiveRequest]) (*connect.Response[letterativ1.ArchiveResponse], error) {
	id, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	res, err := changed(&letterativ1.ArchiveResponse{}, s.Rooms.Archive(ctx, id[0]))
	if err == nil {
		if err := s.Coding.Archived(ctx, id[0]); err != nil {
			// They are ended all the same when the machine is looked at next.
			s.Log.Warn("end the terminals of an archived room", "room", id[0], "err", err)
		}
	}
	return res, err
}

func (s *roomService) Unarchive(ctx context.Context, req *connect.Request[letterativ1.UnarchiveRequest]) (*connect.Response[letterativ1.UnarchiveResponse], error) {
	id, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	return changed(&letterativ1.UnarchiveResponse{}, s.Rooms.Unarchive(ctx, id[0]))
}

func (s *roomService) ListArchived(ctx context.Context, _ *connect.Request[letterativ1.ListArchivedRequest]) (*connect.Response[letterativ1.ListArchivedResponse], error) {
	list, err := s.rooms(ctx, true)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.ListArchivedResponse{Rooms: list}), nil
}

func (s *roomService) SetPlace(ctx context.Context, req *connect.Request[letterativ1.SetPlaceRequest]) (*connect.Response[letterativ1.SetPlaceResponse], error) {
	ids, err := parse(req.Msg.GetRoomId(), req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if err := s.Coding.SetPlace(ctx, ids[0], ids[1], req.Msg.GetDirectory(), req.Msg.GetCreateDirectory()); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.SetPlaceResponse{}), nil
}

func (s *roomService) SetPinned(ctx context.Context, req *connect.Request[letterativ1.SetPinnedRequest]) (*connect.Response[letterativ1.SetPinnedResponse], error) {
	id, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	return changed(&letterativ1.SetPinnedResponse{}, s.Rooms.SetPinned(ctx, id[0], req.Msg.GetPinned()))
}
