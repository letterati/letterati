package rpcapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/clock"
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
