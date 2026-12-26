package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/rooms"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type avatarService struct{ Options }

func (s *avatarService) ListAvatars(ctx context.Context, req *connect.Request[letterativ1.ListAvatarsRequest]) (*connect.Response[letterativ1.ListAvatarsResponse], error) {
	whose, err := whoseAvatar(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := s.Agents.Avatars(ctx, whose)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListAvatarsResponse{}
	for _, a := range all {
		res.Avatars = append(res.Avatars, avatar(a))
	}
	return connect.NewResponse(res), nil
}

func (s *avatarService) SetAvatar(ctx context.Context, req *connect.Request[letterativ1.SetAvatarRequest]) (*connect.Response[letterativ1.SetAvatarResponse], error) {
	whose, err := whoseAvatar(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	sent, err := parse(req.Msg.GetFileId())
	if err != nil {
		return nil, err
	}
	made, err := s.Files.Avatar(ctx, sent[0])
	if err != nil {
		return nil, avatarProblem(err)
	}
	a, err := s.Agents.SetAvatar(ctx, whose, &made.ID, false)
	if err != nil {
		return nil, avatarProblem(err)
	}
	return connect.NewResponse(&letterativ1.SetAvatarResponse{Avatar: avatar(a)}), nil
}

func (s *avatarService) RestoreAvatar(ctx context.Context, req *connect.Request[letterativ1.RestoreAvatarRequest]) (*connect.Response[letterativ1.RestoreAvatarResponse], error) {
	whose, err := whoseAvatar(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	a, err := s.Agents.RestoreAvatar(ctx, whose, int(req.Msg.GetVersion()), false)
	if err != nil {
		return nil, avatarProblem(err)
	}
	return connect.NewResponse(&letterativ1.RestoreAvatarResponse{Avatar: avatar(a)}), nil
}

func (s *avatarService) RemoveAvatar(ctx context.Context, _ *connect.Request[letterativ1.RemoveAvatarRequest]) (*connect.Response[letterativ1.RemoveAvatarResponse], error) {
	if _, err := s.Agents.SetAvatar(ctx, agents.TheUser, nil, false); err != nil {
		return nil, avatarProblem(err)
	}
	return connect.NewResponse(&letterativ1.RemoveAvatarResponse{}), nil
}

// whoseAvatar is an agent, or agents.TheUser where the page names nobody.
func whoseAvatar(agent string) (uuid.UUID, error) {
	if agent == "" {
		return agents.TheUser, nil
	}
	ids, err := parse(agent)
	if err != nil {
		return uuid.Nil, err
	}
	if ids[0] == agents.TheUser { // which would be taken for them
		return uuid.Nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no agent has this id"))
	}
	return ids[0], nil
}

func avatar(a agents.Avatar) *letterativ1.Avatar {
	out := &letterativ1.Avatar{Version: int32(a.Version), BySelf: a.BySelf, RestoredFrom: int32(a.RestoredFrom), At: timestamppb.New(a.At)} //nolint:gosec // counted in 32 bits
	if a.File != nil {
		out.FileId = a.File.String()
	}
	return out
}

func avatarProblem(err error) error {
	for why, code := range map[error]connect.Code{
		files.ErrKind:      connect.CodeInvalidArgument,
		files.ErrShut:      connect.CodeOutOfRange,
		files.ErrNone:      connect.CodeAborted,
		rooms.ErrFiles:     connect.CodeAborted,
		files.ErrStorage:   connect.CodeUnavailable,
		agents.ErrNobody:   connect.CodeFailedPrecondition,
		agents.ErrNoAvatar: connect.CodeNotFound,
	} {
		if errors.Is(err, why) {
			return connect.NewError(code, why) // the storage says more, which is not for the page
		}
	}
	return err
}
