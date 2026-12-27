package rpcapi

import (
	"context"
	"errors"
	"net/http"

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
	return opened(s.Options, req.Header(), token, &letterativ1.LoginResponse{}), nil
}

// opened gives the browser the session that it has opened.
func opened[T any](o Options, request http.Header, token string, answer *T) *connect.Response[T] {
	res := connect.NewResponse(answer)
	res.Header().Set("Set-Cookie", o.cookie(request, token).String())
	return res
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
