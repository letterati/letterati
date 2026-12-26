package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/auth"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type login struct{ Options }

func (s *login) Login(ctx context.Context, req *connect.Request[letterativ1.LoginRequest]) (*connect.Response[letterativ1.LoginResponse], error) {
	token, err := s.Auth.Login(ctx, req.Msg.GetCode())
	switch {
	case errors.Is(err, auth.ErrInvalidCode):
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, auth.ErrTooManyFailures):
		return nil, connect.NewError(connect.CodeResourceExhausted, err)
	case err != nil:
		return nil, err
	}
	res := connect.NewResponse(&letterativ1.LoginResponse{})
	res.Header().Set("Set-Cookie", s.cookie(req.Header(), token).String())
	return res, nil
}

func (s *login) Logout(ctx context.Context, req *connect.Request[letterativ1.LogoutRequest]) (*connect.Response[letterativ1.LogoutResponse], error) {
	if err := s.Auth.Logout(ctx, s.token(req.Header())); err != nil {
		return nil, err
	}
	// What is open at the links ends with it.
	s.Forwards.Recheck(ctx)
	res := connect.NewResponse(&letterativ1.LogoutResponse{})
	res.Header().Set("Set-Cookie", s.cookie(req.Header(), "").String())
	return res, nil
}
