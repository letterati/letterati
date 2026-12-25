package rpcapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	if err != nil || len(res.Msg.GetProviders()) != 5 || len(res.Msg.GetUsages()) != 0 {
		t.Errorf("afterwards %v %v", res, err)
	}
}

func TestAPageArrangesTheBackups(t *testing.T) {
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
	backups := func(of ...string) *letterativ1.Backups {
		out := &letterativ1.Backups{}
		for _, one := range of {
			provider, model, _ := strings.Cut(one, "/")
			out.Models = append(out.Models, &letterativ1.Backup{Provider: provider, Model: model})
		}
		return out
	}
	set := func(agent *string, to *letterativ1.Backups) connect.Code {
		_, err := api.SetBackups(ctx, connect.NewRequest(&letterativ1.SetBackupsRequest{AgentId: agent, Backups: to}))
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
	common, nobody := backups("anthropic/m-1", "openai/m-2"), "nobody"
	if code := set(nil, common); code != 0 || !proto.Equal(get().GetBackups(), common) {
		t.Errorf("%v, and there are %v", code, get().GetBackups())
	}
	for name, got := range map[string]connect.Code{
		"twice": set(nil, backups("openai/m-1", "openai/m-1")), "too many": set(nil, backups("openai/1", "openai/2", "openai/3", "openai/4", "openai/5", "openai/6")), "for nobody": set(&nobody, common),
	} {
		if got != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, got)
		}
	}
	if code := set(nil, backups("gemini/m")); code != connect.CodeFailedPrecondition {
		t.Errorf("one that is not connected: %v", code)
	}

	see("those of all", func(a *letterativ1.Agent) bool { return a.Backups == nil })
	for _, own := range []*letterativ1.Backups{backups("openai/m-2"), backups(), nil} {
		if code := set(&ada, own); code != 0 {
			t.Fatal(code)
		}
		see("its own", func(a *letterativ1.Agent) bool {
			return (a.Backups == nil) == (own == nil) && proto.Equal(a.GetBackups(), own)
		})
	}

	// What the agents found out of the models, and who answers for one.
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
	if _, err := c.pool.Exec(ctx, `UPDATE members SET stand_in = '{"provider":"anthropic","model":"m-1","for":"m-1","problem":{"kind":"limit","provider":"openai"},"until":"2026-12-23T10:00:00Z"}'`); err != nil {
		t.Fatal(err)
	}
	c.ring.Ring()
	see("who stands in", func(a *letterativ1.Agent) bool {
		in := a.GetStandIn()
		return in.GetProvider() == "anthropic" && in.GetFor() == "m-1" && in.GetProblem().GetKind() == letterativ1.ModelProblem_KIND_LIMIT
	})
	c.clock.Advance(time.Hour)
	c.ring.Ring()
	see("it should be well again", func(a *letterativ1.Agent) bool { return a.StandIn == nil })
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
