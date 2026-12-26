package rpcapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/vault"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestAProviderThatRefusesSaysWhy(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"This key was revoked"}}`, http.StatusUnauthorized)
	}))
	t.Cleanup(provider.Close)
	api := letterativ1connect.NewModelServiceClient(h, c.URL+rpcapi.Prefix)

	_, err := api.Connect(t.Context(), connect.NewRequest(&letterativ1.ConnectRequest{Provider: "openai", Key: "very-secret", BaseUrl: provider.URL}))
	problem := &letterativ1.ModelProblem{}
	if e, ok := err.(*connect.Error); ok && len(e.Details()) == 1 { //nolint:errorlint // a client's error is not wrapped
		if v, err := e.Details()[0].Value(); err == nil {
			problem, _ = v.(*letterativ1.ModelProblem)
		}
	}
	if problem.GetKind() != letterativ1.ModelProblem_KIND_AUTH || problem.GetProvider() != "openai" || !strings.Contains(problem.GetDetail(), "This key was revoked") {
		t.Errorf("got %v: %v", err, problem)
	}
	if strings.Contains(err.Error()+problem.String(), "very-secret") {
		t.Error("the key came back")
	}

	res, err := api.GetModels(t.Context(), connect.NewRequest(&letterativ1.GetModelsRequest{}))
	if err != nil || len(res.Msg.GetProviders()) != 5 || len(res.Msg.GetChat().GetModels()) != 0 {
		t.Errorf("afterwards %v %v", res, err)
	}
}

func TestAPageArrangesTheModels(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"m-1"},{"id":"m-2"}]}`)
	}))
	t.Cleanup(provider.Close)
	ctx, url := t.Context(), c.URL+rpcapi.Prefix
	api, people := letterativ1connect.NewModelServiceClient(h, url), letterativ1connect.NewAgentServiceClient(h, url)
	for _, id := range []string{"openai", "anthropic"} {
		if _, err := api.Connect(ctx, connect.NewRequest(&letterativ1.ConnectRequest{Provider: id, Key: "good", BaseUrl: provider.URL})); err != nil {
			t.Fatal(err)
		}
	}
	ada := uuid.NewString()
	if _, err := people.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: ada, Letter: &letterativ1.Letter{To: "Ada", Text: "Hello."}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	watched := c.watch(t, h)
	see := func(what string, true func(*letterativ1.Agent) bool) {
		t.Helper()
		for watched.Receive() {
			if true(watched.Msg().GetAgents()[0]) {
				return
			}
		}
		t.Fatalf("never: %s, %v", what, watched.Err())
	}
	list := func(of ...string) *letterativ1.ModelList {
		out := &letterativ1.ModelList{}
		for _, one := range of {
			provider, model, _ := strings.Cut(one, "/")
			out.Models = append(out.Models, &letterativ1.ChosenModel{Provider: provider, Model: model, Effort: new(string)})
		}
		return out
	}
	set := func(agent *string, usage string, to *letterativ1.ModelList) connect.Code {
		_, err := api.SetModels(ctx, connect.NewRequest(&letterativ1.SetModelsRequest{AgentId: agent, Usage: usage, List: to}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	get := func() *letterativ1.GetModelsResponse {
		t.Helper()
		res, err := api.GetModels(ctx, connect.NewRequest(&letterativ1.GetModelsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	both, nobody := list("anthropic/m-1", "openai/m-2"), "nobody"
	if code := set(nil, "chat", both); code != 0 || !proto.Equal(get().GetChat(), both) {
		t.Errorf("%v, and there are %v", code, get().GetChat())
	}
	// What a page does not name stays as it is.
	both.Models[1].Effort = proto.String("high")
	moved := proto.CloneOf(both)
	slices.Reverse(moved.GetModels())
	if code := set(nil, "chat", both); code != 0 {
		t.Error(code)
	}
	for _, m := range moved.GetModels() {
		m.Effort = nil
	}
	code := set(nil, "chat", moved)
	if got := get().GetChat().GetModels(); code != 0 || got[0].GetModel() != "m-2" || got[0].GetEffort() != "high" || got[1].Effort == nil || got[1].GetEffort() != "" {
		t.Errorf("%v, and there are %v", code, got)
	}
	unheard := list("openai/m-1")
	unheard.Models[0].Effort = proto.String("unheard of")
	find := list("openai/m-2", "openai/m-1")
	if code := set(nil, "search", find); code != 0 || !proto.Equal(get().GetSearch(), find) {
		t.Errorf("%v, and %v search", code, get().GetSearch())
	}
	for name, got := range map[string]connect.Code{
		"twice": set(nil, "chat", list("openai/m-1", "openai/m-1")), "none": set(nil, "chat", nil), "for nobody": set(&nobody, "chat", both), "for nothing": set(nil, "", both),
		"too many":     set(nil, "chat", list("openai/1", "openai/2", "openai/3", "openai/4", "openai/5", "openai/6", "openai/7")),
		"no effort":    set(nil, "chat", unheard),
		"cannot":       set(nil, "search", list("anthropic/m-1")),
		"its own ears": set(&ada, "hearing", list()),
	} {
		if got != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, got)
		}
	}
	if code := set(nil, "chat", list("gemini/m")); code != connect.CodeFailedPrecondition {
		t.Errorf("one that is not connected: %v", code)
	}

	see("the default", func(a *letterativ1.Agent) bool { return a.Chat == nil && a.Search == nil })
	for _, own := range []*letterativ1.ModelList{list("openai/m-2"), list(), nil} {
		if code := set(&ada, "search", own); code != 0 {
			t.Fatal(code)
		}
		see("its own", func(a *letterativ1.Agent) bool {
			return (a.Search == nil) == (own == nil) && proto.Equal(a.GetSearch(), own) && a.Chat == nil
		})
	}

	// What the agents found out of the models.
	c.models.Outages.Failed(llm.Target{Provider: "openai", Model: "m-1"}, &llm.Error{Kind: llm.KindLimit, Provider: "openai", RetryAfter: time.Hour})
	c.models.Outages.Failed(llm.Target{Provider: "anthropic", Model: "m-1"}, &llm.Error{Kind: llm.KindNoModel, Provider: "anthropic"})
	c.clock.Advance(2 * time.Minute)
	for _, o := range get().GetOutages() {
		kind, model, until := letterativ1.ModelProblem_KIND_LIMIT, "", start.Add(time.Hour)
		if o.GetProblem().GetProvider() == "anthropic" {
			kind, model, until = letterativ1.ModelProblem_KIND_NO_MODEL, "m-1", time.Unix(0, 0)
		}
		if o.GetProblem().GetKind() != kind || o.GetModel() != model || !o.GetUntil().AsTime().Equal(until) {
			t.Errorf("outage %v", o)
		}
	}
	if n := len(get().GetOutages()); n != 2 {
		t.Errorf("%d outages", n)
	}

	// Where another one answers, the page has that among what happened.
	if _, err := c.pool.Exec(ctx, `INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz)
		SELECT 'r', 'replaced', m.conversation_id, m.id, '{"provider":"openai","model":"m-1","kind":"limit","by":"m-9"}', now(), '' FROM members m WHERE m.person_id = $1`, ada); err != nil {
		t.Fatal(err)
	}
	c.ring.Ring()
	want := &letterativ1.Replaced{Model: "m-1", By: "m-9", Problem: &letterativ1.ModelProblem{Kind: letterativ1.ModelProblem_KIND_LIMIT, Provider: "openai"}}
	see("another one answers", func(a *letterativ1.Agent) bool {
		return a.GetUnread() == 0 && slices.ContainsFunc(watched.Msg().GetEvents(), func(e *letterativ1.Event) bool { return e.GetAgentId() == ada && proto.Equal(e.GetReplaced(), want) })
	})
}

func TestTheChatGPTCallbackAnswersInTheBrowsersLanguage(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.DiscardHandler)
	v, err := vault.Open(filepath.Join(t.TempDir(), "key"), log)
	if err != nil {
		t.Fatal(err)
	}
	h := rpcapi.ChatGPTCallback(rpcapi.Options{Log: log, Models: models.New(testpg.Pool(t), v, clock.NewFake(start), log)})
	for language, want := range map[string]string{"zh-CN,zh;q=0.9": "没能连接 ChatGPT", "en": "Couldn’t connect ChatGPT", "": "Couldn’t connect ChatGPT"} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/callback?state=%3Cb%3E&code=c", nil)
		r.Header.Set("Accept-Language", language)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body, _ := io.ReadAll(w.Result().Body)
		if w.Code != http.StatusBadRequest || !strings.HasPrefix(string(body), want) {
			t.Errorf("%q: %d %s", language, w.Code, body)
		}
	}
}
