package rpcapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/chatgpt"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/voices"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type modelService struct{ Options }

func (s *modelService) GetModels(ctx context.Context, _ *connect.Request[letterativ1.GetModelsRequest]) (*connect.Response[letterativ1.GetModelsResponse], error) {
	connected, err := s.Models.Providers(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := s.Models.Lists(ctx)
	if err != nil {
		return nil, err
	}
	hearing, chosen := lists.Default[models.Hearing]
	if !chosen {
		if hearing, err = s.Models.Transcribers(ctx); err != nil {
			return nil, err
		}
	}
	res := &letterativ1.GetModelsResponse{
		SmallestContext: llm.SmallestContext,
		Chat:            s.modelList(lists.Default[models.Chat]), Search: s.modelList(lists.Default[models.Search]), Hearing: s.modelList(hearing),
		Outside: s.modelList(lists.Default[models.Outside]), Draw: s.modelList(lists.Default[models.Draw]),
		Background: s.modelList(lists.Default[models.Background]),
	}
	for _, id := range llm.Providers {
		if !slices.ContainsFunc(connected, func(p models.Provider) bool { return p.ID == id }) {
			res.Providers = append(res.Providers, &letterativ1.Provider{Id: id, Efforts: llm.Efforts(id), Speaks: llm.Speaks(id), OnlySpeaks: llm.OnlySpeaks(id)})
			continue
		}
		res.Providers = append(res.Providers, provider(connected[0]))
		connected = connected[1:] // they come in the same order
	}
	for _, p := range connected {
		res.Providers = append(res.Providers, provider(p))
	}
	for _, o := range s.Models.Outages.List() {
		res.Outages = append(res.Outages, s.outage(o))
	}
	return connect.NewResponse(res), nil
}

func (o Options) outage(of models.Outage) *letterativ1.ModelOutage {
	out := &letterativ1.ModelOutage{Problem: modelProblem(of.Err), Model: of.Model, Effort: of.Effort}
	if of.Until.After(o.Clock.Now()) {
		out.Until = timestamppb.New(of.Until)
	}
	return out
}

func (o Options) modelList(list []llm.Target) *letterativ1.ModelList {
	out := &letterativ1.ModelList{}
	for _, t := range list {
		one := chosenModel(t)
		one.Efforts = o.Models.UsualEfforts(t)
		out.Models = append(out.Models, one)
	}
	return out
}

func chosenModel(t llm.Target) *letterativ1.ChosenModel {
	return &letterativ1.ChosenModel{Provider: t.Provider, Model: t.Model, Effort: &t.Effort}
}

func (s *modelService) SetModels(ctx context.Context, req *connect.Request[letterativ1.SetModelsRequest]) (*connect.Response[letterativ1.SetModelsResponse], error) {
	var agent *uuid.UUID
	if req.Msg.AgentId != nil {
		id, err := uuid.Parse(req.Msg.GetAgentId())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		agent = &id
	}
	var err error
	if agent != nil && req.Msg.List == nil {
		err = s.Models.Follow(ctx, *agent, req.Msg.GetUsage())
	} else {
		list, keeps := targets(req.Msg.GetList())
		if of := req.Msg.GetEverywhere(); agent == nil && of != nil {
			err = s.Models.SetEverywhere(ctx, req.Msg.GetUsage(), *target(of), list, keeps...)
		} else {
			err = s.Models.SetList(ctx, agent, req.Msg.GetUsage(), list, keeps...)
		}
	}
	if err != nil {
		return nil, modelError(err)
	}
	s.Bell.Ring() // a page shows the lists of its agents
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.SetModelsResponse{}), nil
}

// targets are the models of a list, and those of them that keep the effort they have.
func targets(of *letterativ1.ModelList) (list, keeps []llm.Target) {
	for _, m := range of.GetModels() {
		t := *target(m)
		if list = append(list, t); m.Effort == nil {
			keeps = append(keeps, t)
		}
	}
	return list, keeps
}

func (s *modelService) ArrangeModels(ctx context.Context, req *connect.Request[letterativ1.ArrangeModelsRequest]) (*connect.Response[letterativ1.ArrangeModelsResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	list, keeps := targets(req.Msg.GetList())
	if req.Msg.List != nil && list == nil {
		return nil, modelError(models.ErrOthers) // and not as without a list
	}
	if err := s.Models.Arrange(ctx, agent, list, keeps...); err != nil {
		return nil, modelError(err)
	}
	s.Bell.Ring()
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.ArrangeModelsResponse{}), nil
}

func provider(p models.Provider) *letterativ1.Provider {
	return &letterativ1.Provider{
		Efforts: llm.Efforts(p.ID), Speaks: llm.Speaks(p.ID), OnlySpeaks: llm.OnlySpeaks(p.ID),
		Id: p.ID, Connected: !p.Lost, Account: p.Account, BaseUrl: p.BaseURL, Compatible: llm.IsCompatible(p.ID), Name: p.Name,
		Api: llm.CompatibleAPI(p.ID),
	}
}

func (s *modelService) Connect(ctx context.Context, req *connect.Request[letterativ1.ConnectRequest]) (*connect.Response[letterativ1.ConnectResponse], error) {
	if err := s.Models.Connect(ctx, req.Msg.GetProvider(), req.Msg.GetKey(), req.Msg.GetBaseUrl()); err != nil {
		return nil, modelError(err)
	}
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.ConnectResponse{}), nil
}

func (s *modelService) ConnectCompatible(ctx context.Context, req *connect.Request[letterativ1.ConnectCompatibleRequest]) (*connect.Response[letterativ1.ConnectCompatibleResponse], error) {
	id, err := s.Models.ConnectCompatible(ctx, models.Compatible{
		ID: req.Msg.GetId(), API: req.Msg.GetApi(), Name: req.Msg.GetName(), BaseURL: req.Msg.GetBaseUrl(), Key: req.Msg.Key,
	})
	if err != nil {
		return nil, modelError(err)
	}
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.ConnectCompatibleResponse{Id: id}), nil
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

// tryAgain has the agents go on with the models as they are now.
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
	s.Bell.Ring() // a page shows the lists of its agents, and a compatible one's models left them
	s.tryAgain(ctx)
	return connect.NewResponse(&letterativ1.DisconnectResponse{}), nil
}

func (s *modelService) ListProviderModels(ctx context.Context, req *connect.Request[letterativ1.ListProviderModelsRequest]) (*connect.Response[letterativ1.ListProviderModelsResponse], error) {
	ask := s.Models.Models
	if req.Msg.GetDraw() {
		ask = s.Models.ModelsThatDraw
	}
	list, err := ask(ctx, req.Msg.GetProvider())
	if err != nil {
		return nil, modelError(err)
	}
	res := &letterativ1.ListProviderModelsResponse{}
	for _, m := range list {
		res.Models = append(res.Models, &letterativ1.ListProviderModelsResponse_Model{
			Id: m.ID, Name: m.Name, Searches: llm.Target{Provider: req.Msg.GetProvider(), Model: m.ID}.Searches(), Efforts: m.Efforts,
		})
	}
	return connect.NewResponse(res), nil
}

func (s *modelService) TryModel(ctx context.Context, req *connect.Request[letterativ1.TryModelRequest]) (*connect.Response[letterativ1.TryModelResponse], error) {
	if err := s.Models.Try(ctx, llm.Target{Provider: req.Msg.GetProvider(), Model: req.Msg.GetModel()}); err != nil {
		return nil, modelError(err)
	}
	return connect.NewResponse(&letterativ1.TryModelResponse{}), nil
}

func (s *modelService) ConfirmModel(ctx context.Context, req *connect.Request[letterativ1.ConfirmModelRequest]) (*connect.Response[letterativ1.ConfirmModelResponse], error) {
	if err := s.Models.Confirm(ctx, req.Msg.GetProvider(), req.Msg.GetModel()); err != nil {
		return nil, modelError(err)
	}
	return connect.NewResponse(&letterativ1.ConfirmModelResponse{}), nil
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
	llm.KindNoModel:      {letterativ1.ModelProblem_KIND_NO_MODEL, connect.CodeFailedPrecondition},
	llm.KindNoTools:      {letterativ1.ModelProblem_KIND_NO_TOOLS, connect.CodeFailedPrecondition},
	llm.KindEffort:       {letterativ1.ModelProblem_KIND_EFFORT, connect.CodeFailedPrecondition},
	llm.KindContext:      {letterativ1.ModelProblem_KIND_CONTEXT, connect.CodeFailedPrecondition},
	llm.KindUnknown:      {letterativ1.ModelProblem_KIND_UNSPECIFIED, connect.CodeUnknown},
}

func modelProblem(e *llm.Error) *letterativ1.ModelProblem {
	p := &letterativ1.ModelProblem{Kind: kinds[e.Kind].kind, Provider: e.Provider, ProviderName: e.Name, Context: int32(e.Context)} //nolint:gosec // internal/llm keeps it in 32 bits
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
	if errors.Is(err, models.ErrUnknown) || errors.Is(err, models.ErrNoSearch) || errors.Is(err, models.ErrDeaf) || errors.Is(err, models.ErrNoDrawing) || errors.Is(err, models.ErrBaseURL) || errors.Is(err, models.ErrCompatible) || errors.Is(err, models.ErrEffort) || errors.Is(err, models.ErrList) || errors.Is(err, voices.ErrVoices) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	if errors.Is(err, chatgpt.ErrNotCallback) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	if errors.Is(err, chatgpt.ErrExpired) || errors.Is(err, models.ErrOthers) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if errors.Is(err, chatgpt.ErrDenied) {
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return err
}
