package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/voices"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type voiceService struct{ Options }

func (s *voiceService) ListProviderVoices(ctx context.Context, req *connect.Request[letterativ1.ListProviderVoicesRequest]) (*connect.Response[letterativ1.ListProviderVoicesResponse], error) {
	list, err := s.Voices.Offered(ctx, req.Msg.GetProvider())
	if err != nil {
		return nil, modelError(err)
	}
	res := &letterativ1.ListProviderVoicesResponse{}
	for _, v := range list {
		res.Voices = append(res.Voices, &letterativ1.Voice{Provider: req.Msg.GetProvider(), Id: v.ID, Name: v.Name, About: v.About})
	}
	return connect.NewResponse(res), nil
}

func (s *voiceService) SetVoices(ctx context.Context, req *connect.Request[letterativ1.SetVoicesRequest]) (*connect.Response[letterativ1.SetVoicesResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	list := make([]voices.Voice, len(req.Msg.GetVoices()))
	for i, v := range req.Msg.GetVoices() {
		list[i] = voiceOf(v)
	}
	if err := s.Voices.Set(ctx, ids[0], list); err != nil {
		return nil, modelError(err)
	}
	s.Bell.Ring() // a page shows the voices of its agents
	return connect.NewResponse(&letterativ1.SetVoicesResponse{}), nil
}

func voiceOf(v *letterativ1.Voice) voices.Voice {
	return voices.Voice{Provider: v.GetProvider(), ID: v.GetId(), Name: v.GetName()}
}

// tried is what a voice says for the user to hear what it is like, in each language. No model
// reads it, so it is not in internal/prompt.
var tried = map[string]string{
	"en":      "Hello! This is what I sound like. It is good to talk with you.",
	"zh-Hans": "你好，我说话就是这个声音。很高兴和你聊天。",
}

func (s *voiceService) TryVoice(ctx context.Context, req *connect.Request[letterativ1.TryVoiceRequest]) (*connect.Response[letterativ1.TryVoiceResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	a, err := dbq.New(s.Pool).AgentOnIM(ctx, ids[0])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, modelError(models.ErrUnknown)
	}
	if err != nil {
		return nil, err
	}
	sound, kind, err := s.Voices.Try(ctx, voiceOf(req.Msg.GetVoice()), tried[a.Language])
	if err != nil {
		return nil, modelError(err)
	}
	return connect.NewResponse(&letterativ1.TryVoiceResponse{Sound: sound, Type: kind}), nil
}
