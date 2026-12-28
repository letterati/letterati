package rpcapi

import (
	"bytes"
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/push"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type notificationService struct{ Options }

var pushResults = map[push.Result]letterativ1.PushResult{
	push.Accepted: letterativ1.PushResult_PUSH_RESULT_ACCEPTED,
	push.Gone:     letterativ1.PushResult_PUSH_RESULT_GONE,
	push.Busy:     letterativ1.PushResult_PUSH_RESULT_BUSY,
	push.Unknown:  letterativ1.PushResult_PUSH_RESULT_UNKNOWN,
	push.Refused:  letterativ1.PushResult_PUSH_RESULT_REFUSED,
}

func pushError(err error) error {
	for known, code := range map[error]connect.Code{push.ErrInvalid: connect.CodeInvalidArgument, push.ErrChanged: connect.CodeAborted, push.ErrTooSoon: connect.CodeResourceExhausted} {
		if errors.Is(err, known) {
			return connect.NewError(code, known)
		}
	}
	return err
}

func pushRef(id string, revision int64) (push.Ref, error) {
	ids, err := parse(id)
	if err != nil {
		return push.Ref{}, err
	}
	return push.Ref{ID: ids[0], Revision: revision}, nil
}

func (s *notificationService) GetNotifications(ctx context.Context, req *connect.Request[letterativ1.GetNotificationsRequest]) (*connect.Response[letterativ1.GetNotificationsResponse], error) {
	at, standing := s.place(req.Header())
	res := &letterativ1.GetNotificationsResponse{Standing: standing, PublicKey: s.Push.PublicKey()}
	if standing == letterativ1.ListPasskeysResponse_STANDING_ELSEWHERE {
		res.PublicUrl = at.Origin
	}
	all, err := s.Push.Devices(ctx)
	if err != nil {
		return nil, err
	}
	login := auth.SessionKey(s.token(req.Header()))
	for _, d := range all {
		res.Devices = append(res.Devices, &letterativ1.NotificationDevice{
			Id: d.ID.String(), Revision: d.Revision, Name: d.Name, Platform: d.Platform, Enabled: d.Enabled,
			Valid: d.Reaches, ThisLogin: bytes.Equal(d.Session, login), LastResult: pushResults[d.Last],
		})
	}
	return connect.NewResponse(res), nil
}

func (s *notificationService) SubscribeDevice(ctx context.Context, req *connect.Request[letterativ1.SubscribeDeviceRequest]) (*connect.Response[letterativ1.SubscribeDeviceResponse], error) {
	if _, standing := s.place(req.Header()); standing != ready {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("notifications do not work at this address"))
	}
	m := req.Msg
	in := push.Subscription{
		Session: auth.SessionKey(s.token(req.Header())), Name: m.GetName(), Platform: m.GetPlatform(),
		PublicKey: m.GetPublicKey(), Endpoint: m.GetEndpoint(), P256dh: m.GetP256Dh(), Auth: m.GetAuth(),
	}
	if m.GetId() != "" {
		var err error
		if in.Ref, err = pushRef(m.GetId(), m.GetRevision()); err != nil {
			return nil, err
		}
	}
	if m.GetExpiresAt() != nil {
		at := m.GetExpiresAt().AsTime()
		in.ExpiresAt = &at
	}
	id, err := s.Push.Subscribe(ctx, in)
	if err != nil {
		return nil, pushError(err)
	}
	return connect.NewResponse(&letterativ1.SubscribeDeviceResponse{Id: id.String()}), nil
}

func (s *notificationService) ChangeDevice(ctx context.Context, req *connect.Request[letterativ1.ChangeDeviceRequest]) (*connect.Response[letterativ1.ChangeDeviceResponse], error) {
	ref, err := pushRef(req.Msg.GetId(), req.Msg.GetRevision())
	if err != nil {
		return nil, err
	}
	if err := s.Push.Change(ctx, ref, req.Msg.Name, req.Msg.Enabled); err != nil {
		return nil, pushError(err)
	}
	return connect.NewResponse(&letterativ1.ChangeDeviceResponse{}), nil
}

func (s *notificationService) DeleteDevice(ctx context.Context, req *connect.Request[letterativ1.DeleteDeviceRequest]) (*connect.Response[letterativ1.DeleteDeviceResponse], error) {
	ref, err := pushRef(req.Msg.GetId(), req.Msg.GetRevision())
	if err != nil {
		return nil, err
	}
	if err := s.Push.Delete(ctx, ref); err != nil {
		return nil, pushError(err)
	}
	return connect.NewResponse(&letterativ1.DeleteDeviceResponse{}), nil
}

func (s *notificationService) TestDevice(ctx context.Context, req *connect.Request[letterativ1.TestDeviceRequest]) (*connect.Response[letterativ1.TestDeviceResponse], error) {
	ref, err := pushRef(req.Msg.GetId(), req.Msg.GetRevision())
	if err != nil {
		return nil, err
	}
	result, err := s.Push.Test(ctx, ref)
	if err != nil {
		return nil, pushError(err)
	}
	return connect.NewResponse(&letterativ1.TestDeviceResponse{Result: pushResults[result]}), nil
}

func (s *notificationService) SetAwayMinutes(ctx context.Context, req *connect.Request[letterativ1.SetAwayMinutesRequest]) (*connect.Response[letterativ1.SetAwayMinutesResponse], error) {
	m := req.Msg.GetMinutes()
	if m != 10 && m != 15 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("either 10 or 15 minutes"))
	}
	if err := s.Presence.SetAwayAfter(ctx, time.Duration(m)*time.Minute); err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.SetAwayMinutesResponse{}), nil
}
