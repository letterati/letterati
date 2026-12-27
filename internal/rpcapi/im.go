package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark"
	"github.com/letterati/letterati/internal/im/telegram"
	"github.com/letterati/letterati/internal/rooms"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type imService struct{ Options }

var imProblems = map[string]letterativ1.IMProblem{
	im.ProblemRefused: letterativ1.IMProblem_IM_PROBLEM_REFUSED, im.ProblemElsewhere: letterativ1.IMProblem_IM_PROBLEM_ELSEWHERE,
	im.ProblemDiverted: letterativ1.IMProblem_IM_PROBLEM_DIVERTED, im.ProblemAway: letterativ1.IMProblem_IM_PROBLEM_AWAY,
	im.ProblemDisabled: letterativ1.IMProblem_IM_PROBLEM_DISABLED, im.ProblemUnapproved: letterativ1.IMProblem_IM_PROBLEM_UNAPPROVED,
}

var scanStates = map[lark.State]letterativ1.IMScan_State{
	lark.Waiting: letterativ1.IMScan_STATE_WAITING, lark.Expired: letterativ1.IMScan_STATE_EXPIRED,
	lark.Declined: letterativ1.IMScan_STATE_DECLINED, lark.Failed: letterativ1.IMScan_STATE_FAILED,
}

var imReasons = map[string]letterativ1.Undelivered_Reason{
	im.ReasonBlocked: letterativ1.Undelivered_REASON_BLOCKED, im.ReasonRejected: letterativ1.Undelivered_REASON_REJECTED,
	im.ReasonUnknown: letterativ1.Undelivered_REASON_UNKNOWN, im.ReasonLate: letterativ1.Undelivered_REASON_LATE,
	im.ReasonUnpaired: letterativ1.Undelivered_REASON_UNPAIRED, im.ReasonDisconnected: letterativ1.Undelivered_REASON_DISCONNECTED,
	im.ReasonUnallowed: letterativ1.Undelivered_REASON_UNALLOWED, im.ReasonGone: letterativ1.Undelivered_REASON_GONE,
	rooms.ReasonShut: letterativ1.Undelivered_REASON_SHUT, im.ReasonOriginal: letterativ1.Undelivered_REASON_ORIGINAL,
	im.ReasonNeeds: letterativ1.Undelivered_REASON_NEEDS, im.ReasonNoVoice: letterativ1.Undelivered_REASON_NO_VOICE,
}

func (s *imService) ListIMPlatforms(ctx context.Context, req *connect.Request[letterativ1.ListIMPlatformsRequest]) (*connect.Response[letterativ1.ListIMPlatformsResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := s.IM.Of(ctx, ids[0])
	if err != nil {
		return nil, err
	}
	chosen, err := s.IM.Chosen(ctx, ids[0])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListIMPlatformsResponse{Chosen: chosen}
	for _, p := range all {
		out := platform(p)
		if scan, ok := s.Lark.Of(ids[0]); ok && p.ID == lark.Platform {
			out.Scan = &letterativ1.IMScan{Url: scan.URL, ExpiresAt: timestamppb.New(scan.Expires), State: scanStates[scan.State]}
		}
		res.Platforms = append(res.Platforms, out)
	}
	return connect.NewResponse(res), nil
}

func platform(p im.Platform) *letterativ1.IMPlatform {
	out := &letterativ1.IMPlatform{Id: p.ID, Name: p.Name}
	if a := p.Account; a != nil {
		out.Account = &letterativ1.IMAccount{Name: a.Name, Handle: a.Handle, Problem: imProblems[a.Problem], Detail: a.Detail, Misnamed: a.Misnamed, NameDetail: a.NameDetail, AvatarBehind: a.AvatarBehind, AvatarDetail: a.AvatarDetail, Account: a.ID}
		if a.Peer != nil {
			out.Account.PairedAt = timestamppb.New(a.PairedAt)
			out.Account.Peer = &letterativ1.IMPerson{Name: a.Peer.Name, Handle: a.Peer.Handle}
		}
	}
	return out
}

func (s *imService) BeginLarkScan(ctx context.Context, req *connect.Request[letterativ1.BeginLarkScanRequest]) (*connect.Response[letterativ1.BeginLarkScanResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	if err = s.Lark.Begin(ctx, ids[0]); err != nil && !errors.Is(err, im.ErrNone) {
		s.Log.Warn("no code to scan could be had", "err", err)
		return nil, imProblem(connect.CodeUnavailable, err, letterativ1.IMError_KIND_UNREACHABLE, "")
	}
	return imAnswer(&letterativ1.BeginLarkScanResponse{}, err)
}

func (s *imService) ChooseIMPlatform(ctx context.Context, req *connect.Request[letterativ1.ChooseIMPlatformRequest]) (*connect.Response[letterativ1.ChooseIMPlatformResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	return imAnswer(&letterativ1.ChooseIMPlatformResponse{}, s.IM.Choose(ctx, ids[0], req.Msg.GetPlatform()))
}

func (s *imService) ConnectTelegram(ctx context.Context, req *connect.Request[letterativ1.ConnectTelegramRequest]) (*connect.Response[letterativ1.ConnectTelegramResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	bot, err := s.Telegram.Check(ctx, req.Msg.GetToken())
	if err != nil {
		if _, refused := errors.AsType[*im.Trouble](err); refused {
			return nil, imProblem(connect.CodeInvalidArgument, err, letterativ1.IMError_KIND_CREDENTIAL, "")
		}
		s.Log.Warn("a bot could not be checked", "err", err)
		return nil, imProblem(connect.CodeUnavailable, err, letterativ1.IMError_KIND_UNREACHABLE, "")
	}
	return imAnswer(&letterativ1.ConnectTelegramResponse{}, s.IM.Connect(ctx, ids[0], bot, nil))
}

func (s *imService) CreateIMLink(ctx context.Context, req *connect.Request[letterativ1.CreateIMLinkRequest]) (*connect.Response[letterativ1.CreateIMLinkResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	if req.Msg.GetPlatform() != telegram.Platform {
		return nil, connect.NewError(connect.CodeNotFound, im.ErrNone)
	}
	secret, bot, until, err := s.IM.Link(ctx, ids[0], telegram.Platform)
	return imAnswer(&letterativ1.CreateIMLinkResponse{Url: telegram.Link(bot.Handle, secret), ExpiresAt: timestamppb.New(until)}, err)
}

func (s *imService) UnpairIM(ctx context.Context, req *connect.Request[letterativ1.UnpairIMRequest]) (*connect.Response[letterativ1.UnpairIMResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	return imAnswer(&letterativ1.UnpairIMResponse{}, s.IM.Unpair(ctx, ids[0], req.Msg.GetPlatform()))
}

func (s *imService) DisconnectIM(ctx context.Context, req *connect.Request[letterativ1.DisconnectIMRequest]) (*connect.Response[letterativ1.DisconnectIMResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	return imAnswer(&letterativ1.DisconnectIMResponse{}, s.IM.Disconnect(ctx, ids[0], req.Msg.GetPlatform()))
}

func (s *imService) ListUndelivered(ctx context.Context, req *connect.Request[letterativ1.ListUndeliveredRequest]) (*connect.Response[letterativ1.ListUndeliveredResponse], error) {
	conversation, err := uuid.Parse(req.Msg.GetConversationId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := s.IM.Undelivered(ctx, conversation)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListUndeliveredResponse{}
	for _, u := range all {
		res.Messages = append(res.Messages, &letterativ1.Undelivered{EventId: u.Event, File: u.File, Aloud: u.Aloud, Reason: imReasons[u.Reason], Detail: u.Detail})
	}
	return connect.NewResponse(res), nil
}

func imAnswer[T any](res *T, err error) (*connect.Response[T], error) {
	taken, ok := errors.AsType[*im.TakenError](err)
	switch {
	case err == nil:
		return connect.NewResponse(res), nil
	case errors.Is(err, im.ErrNone):
		return nil, connect.NewError(connect.CodeNotFound, err)
	case ok:
		return nil, imProblem(connect.CodeAlreadyExists, err, letterativ1.IMError_KIND_TAKEN, taken.Agent)
	}
	return nil, err
}

func imProblem(code connect.Code, err error, kind letterativ1.IMError_Kind, agent string) error {
	out := connect.NewError(code, err)
	if detail, err := connect.NewErrorDetail(&letterativ1.IMError{Kind: kind, Agent: agent}); err == nil {
		out.AddDetail(detail)
	}
	return out
}
