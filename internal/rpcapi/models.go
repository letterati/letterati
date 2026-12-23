package rpcapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/chatgpt"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type modelService struct{ Options }

func (s *modelService) GetModels(ctx context.Context, _ *connect.Request[letterativ1.GetModelsRequest]) (*connect.Response[letterativ1.GetModelsResponse], error) {
	connected, err := s.Models.Providers(ctx)
	if err != nil {
		return nil, err
	}
	targets, err := s.Models.Targets(ctx)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.GetModelsResponse{}
	for _, id := range llm.Providers {
		p := &letterativ1.Provider{Id: id}
		if i := slices.IndexFunc(connected, func(p models.Provider) bool { return p.ID == id }); i >= 0 {
			p.Connected, p.Account, p.BaseUrl = true, connected[i].Account, connected[i].BaseURL
		}
		res.Providers = append(res.Providers, p)
	}
	for _, usage := range models.Usages {
		if t, ok := targets[usage]; ok {
			res.Usages = append(res.Usages, &letterativ1.Usage{Id: usage, Provider: t.Provider, Model: t.Model})
		}
	}
	return connect.NewResponse(res), nil
}

func (s *modelService) Connect(ctx context.Context, req *connect.Request[letterativ1.ConnectRequest]) (*connect.Response[letterativ1.ConnectResponse], error) {
	if err := s.Models.Connect(ctx, req.Msg.GetProvider(), req.Msg.GetKey(), req.Msg.GetBaseUrl()); err != nil {
		return nil, modelError(err)
	}
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.ConnectResponse{}), nil
}

func (s *modelService) StartChatGPTLogin(ctx context.Context, _ *connect.Request[letterativ1.StartChatGPTLoginRequest]) (*connect.Response[letterativ1.StartChatGPTLoginResponse], error) {
	page, err := s.Models.StartChatGPT(ctx, s.Port)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.StartChatGPTLoginResponse{AuthorizeUrl: page}), nil
}

func (s *modelService) FinishChatGPTLogin(ctx context.Context, req *connect.Request[letterativ1.FinishChatGPTLoginRequest]) (*connect.Response[letterativ1.FinishChatGPTLoginResponse], error) {
	if err := s.Models.FinishChatGPT(ctx, req.Msg.GetCallbackUrl()); err != nil {
		return nil, modelError(err)
	}
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.FinishChatGPTLoginResponse{}), nil
}

// tryAgain has the agents that failed try again: what kept them from going on
// may have been the model.
func (o Options) tryAgain(ctx context.Context) {
	if err := o.Agents.TryAgain(ctx); err != nil {
		o.Log.Error("try again with the model as it is now", "err", err) // they will on their own
	}
}

// ChatGPTCallback is where the browser returns to after a ChatGPT login. The
// owner may have opened the Web UI under another name, such as localhost, so
// there may be no session here; the login's own state stands for them.
func ChatGPTCallback(o Options) http.Handler {
	words := map[bool][2]string{
		true:  {"ChatGPT 已连接。可以关掉这一页，回到 Letterati。", "没能连接 ChatGPT。请回到 Letterati 再试一次。"},
		false: {"ChatGPT is connected. You can close this page and go back to Letterati.", "Couldn’t connect ChatGPT. Go back to Letterati and try again."},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		say := words[strings.HasPrefix(r.Header.Get("Accept-Language"), "zh")]
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err := o.Models.FinishChatGPT(r.Context(), r.URL.String()); err != nil {
			o.Log.Warn("a ChatGPT login failed", "err", err)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, say[1]+"\n")
			return
		}
		o.tryAgain(r.Context())
		_, _ = io.WriteString(w, say[0]+"\n")
	})
}

func (s *modelService) Disconnect(ctx context.Context, req *connect.Request[letterativ1.DisconnectRequest]) (*connect.Response[letterativ1.DisconnectResponse], error) {
	if err := s.Models.Disconnect(ctx, req.Msg.GetProvider()); err != nil {
		return nil, err
	}
	// Agents that had one of its models for their own have the default now.
	s.Bell.Ring()
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.DisconnectResponse{}), nil
}

func (s *modelService) ListProviderModels(ctx context.Context, req *connect.Request[letterativ1.ListProviderModelsRequest]) (*connect.Response[letterativ1.ListProviderModelsResponse], error) {
	list, err := s.Models.Models(ctx, req.Msg.GetProvider())
	if err != nil {
		return nil, modelError(err)
	}
	res := &letterativ1.ListProviderModelsResponse{}
	for _, m := range list {
		res.Models = append(res.Models, &letterativ1.ListProviderModelsResponse_Model{Id: m.ID, Name: m.Name})
	}
	return connect.NewResponse(res), nil
}

func (s *modelService) SetUsage(ctx context.Context, req *connect.Request[letterativ1.SetUsageRequest]) (*connect.Response[letterativ1.SetUsageResponse], error) {
	u := req.Msg.GetUsage()
	if err := s.Models.SetTarget(ctx, u.GetId(), llm.Target{Provider: u.GetProvider(), Model: u.GetModel()}); err != nil {
		return nil, modelError(err)
	}
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.SetUsageResponse{}), nil
}

// kinds are the failures the page has words for, with the code each goes out
// with.
var kinds = map[llm.ErrorKind]struct {
	kind letterativ1.ModelProblem_Kind
	code connect.Code
}{
	llm.KindNotConnected: {letterativ1.ModelProblem_KIND_NOT_CONNECTED, connect.CodeFailedPrecondition},
	llm.KindAuth:         {letterativ1.ModelProblem_KIND_AUTH, connect.CodeInvalidArgument},
	llm.KindLimit:        {letterativ1.ModelProblem_KIND_LIMIT, connect.CodeResourceExhausted},
	llm.KindRateLimited:  {letterativ1.ModelProblem_KIND_RATE_LIMITED, connect.CodeResourceExhausted},
	llm.KindUnavailable:  {letterativ1.ModelProblem_KIND_UNAVAILABLE, connect.CodeUnavailable},
	llm.KindBadRequest:   {letterativ1.ModelProblem_KIND_BAD_REQUEST, connect.CodeInvalidArgument},
	llm.KindUnknown:      {letterativ1.ModelProblem_KIND_UNSPECIFIED, connect.CodeUnknown},
}

func modelProblem(e *llm.Error) *letterativ1.ModelProblem {
	p := &letterativ1.ModelProblem{Kind: kinds[e.Kind].kind, Provider: e.Provider}
	if e.Err != nil {
		p.Detail = e.Err.Error()
	}
	return p
}

func modelError(err error) error {
	if e, ok := errors.AsType[*llm.Error](err); ok {
		out := connect.NewError(kinds[e.Kind].code, err)
		if detail, err := connect.NewErrorDetail(modelProblem(e)); err == nil {
			out.AddDetail(detail)
		}
		return out
	}
	if errors.Is(err, models.ErrUnknown) || errors.Is(err, models.ErrBaseURL) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	if errors.Is(err, chatgpt.ErrNotCallback) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	if errors.Is(err, chatgpt.ErrExpired) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if errors.Is(err, chatgpt.ErrDenied) {
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return err
}
