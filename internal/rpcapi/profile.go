package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/agents"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type profileService struct{ Options }

func (s *profileService) ChangeProfile(ctx context.Context, req *connect.Request[letterativ1.ChangeProfileRequest]) (*connect.Response[letterativ1.ChangeProfileResponse], error) {
	err := s.Agents.ChangeProfile(ctx, agents.ProfileChange{Name: req.Msg.Name, TimeZone: req.Msg.HomeTimeZone, Bio: req.Msg.Bio})
	switch {
	case errors.Is(err, agents.ErrZone):
		return nil, connect.NewError(connect.CodeOutOfRange, err)
	case err != nil:
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.ChangeProfileResponse{}), nil
}
