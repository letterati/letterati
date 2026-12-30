package models_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/testpg"
)

// ollama is a compatible server that wants the key, if any. "speaks" calls no
// tools, "gone" is not there, and "calls" does what it is asked to, once loaded
// lets it. Unlike the real one it may have a list.
type ollama struct {
	*httptest.Server
	key    string
	list   atomic.Pointer[string]
	loaded chan struct{}
	asked  atomic.Int32
}

func newOllama(t *testing.T, key string) *ollama {
	t.Helper()
	o := &ollama{key: key, loaded: make(chan struct{})}
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.key != "" && r.Header.Get("Authorization") != "Bearer "+o.key {
			http.Error(w, `{"error":"this server wants a key"}`, http.StatusUnauthorized)
			return
		}
		if list := o.list.Load(); list != nil && r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, *list)
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		o.asked.Add(1)
		var body struct {
			Model string `json:"model"`
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Tools) != 1 {
			t.Errorf("asked with %+v %v", body, err)
			return
		}
		switch body.Model {
		case "speaks":
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"Yes, I can."},"finish_reason":"stop"}]}`+"\n\n")
		case "calls":
			<-o.loaded
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"`+body.Tools[0].Function.Name+`","arguments":"{\"word\":\"yes\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
		default:
			http.Error(w, `{"error":{"message":"model \"gone\" not found"}}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(o.Close)
	return o
}

// confirmed has the user say that these take enough, which such a server does not.
func confirmed(t *testing.T, s *models.Service, provider string, all ...string) {
	t.Helper()
	for _, model := range all {
		if err := s.Confirm(t.Context(), provider, model); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCompatibleProvidersSideBySide(t *testing.T) {
	t.Parallel()
	ctx, s := t.Context(), service(t, testpg.Pool(t))
	open, locked := newOllama(t, ""), newOllama(t, "secret-1")
	close(open.loaded)

	key := "secret-1"
	first, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: " My computer ", BaseURL: open.URL + "/v1/"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "Rack", BaseURL: locked.URL + "/v1"}); kind(err) != llm.KindAuth {
		t.Errorf("without the key: %v", err)
	}
	second, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "Rack", BaseURL: locked.URL + "/v1", Key: &key})
	if err != nil || second == first {
		t.Fatalf("%s %v", second, err)
	}
	// Neither has a list, and nothing was chosen for the user.
	if list, err := s.Models(ctx, first); err != nil || len(list) != 0 {
		t.Errorf("offers %v %v", list, err)
	}
	if targets := lists(t, s); len(targets) != 0 {
		t.Errorf("chosen by itself: %v", targets)
	}
	got, err := s.Providers(ctx)
	if err != nil || len(got) != 2 ||
		!slices.Contains(got, models.Provider{ID: first, Name: "My computer", BaseURL: open.URL + "/v1"}) ||
		!slices.Contains(got, models.Provider{ID: second, Name: "Rack", BaseURL: locked.URL + "/v1"}) {
		t.Errorf("providers %+v %v", got, err)
	}

	// What does not work is not chosen.
	confirmed(t, s, first, "speaks", "gone", "calls")
	for model, why := range map[string]llm.ErrorKind{"speaks": llm.KindNoTools, "gone": llm.KindNoModel} {
		err := s.SetList(ctx, nil, models.Chat, []llm.Target{{Provider: first, Model: model}})
		if e, _ := errors.AsType[*llm.Error](err); e == nil || e.Kind != why || e.Name != "My computer" {
			t.Errorf("%s: %v", model, err)
		}
	}
	if targets := lists(t, s); len(targets) != 0 {
		t.Errorf("chosen: %v", targets)
	}
	works := llm.Target{Provider: first, Model: "calls"}
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{works}); err != nil {
		t.Fatal(err)
	}
	if list := lists(t, s)[models.Chat]; !slices.Equal(list, []llm.Target{{Provider: first, Model: "calls"}}) {
		t.Errorf("chosen: %v", list)
	}

	// Its name and address change without the key, and it stays what is chosen.
	if _, err := s.ConnectCompatible(ctx, models.Compatible{ID: second, Name: "The rack", BaseURL: locked.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Access(ctx, second); err != nil || a != (llm.Access{Key: key, BaseURL: locked.URL + "/v1", Name: "The rack"}) {
		t.Errorf("access %+v %v", a, err)
	}
	none := ""
	if _, err := s.ConnectCompatible(ctx, models.Compatible{ID: second, Name: "The rack", BaseURL: locked.URL, Key: &none}); kind(err) != llm.KindAuth {
		t.Errorf("its key taken away: %v", err)
	}
	if err := s.Disconnect(ctx, first); err != nil {
		t.Fatal(err)
	}
	if targets := lists(t, s); len(targets) != 0 {
		t.Errorf("chosen, though it is gone: %v", targets)
	}
	if _, err := s.ConnectCompatible(ctx, models.Compatible{ID: first, Name: "My computer", BaseURL: open.URL}); kind(err) != llm.KindNotConnected {
		t.Errorf("changing what is gone: %v", err)
	}
}

// DeepSeek's address has no list and no /v1, which Anthropic's own programs add. That it
// speaks as Anthropic does stays with it when the rest is changed.
func TestAProviderThatSpeaksAsAnthropicDoes(t *testing.T) {
	t.Parallel()
	ctx, s := t.Context(), service(t, testpg.Pool(t))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/anthropic/v1/messages" || r.Header.Get("x-api-key") != "secret-1" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"a","name":"`+prompt.Trial().Tools[0].Name+`"}}`+"\n\n"+
			`data: {"type":"content_block_stop","index":0}`+"\n\n"+`data: {"type":"message_stop"}`+"\n\n")
	}))
	t.Cleanup(srv.Close)
	key := "secret-1"
	id, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIAnthropic, Name: "DeepSeek", BaseURL: srv.URL + "/anthropic", Key: &key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConnectCompatible(ctx, models.Compatible{ID: id, API: llm.APIOpenAI, Name: "Deep", BaseURL: srv.URL + "/anthropic/"}); err != nil {
		t.Fatal(err)
	}
	of := llm.Target{Provider: id, Model: "deepseek-flash"}
	confirmed(t, s, id, of.Model)
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{of}); err != nil {
		t.Error(err)
	}
	if err := s.SetList(ctx, nil, models.Hearing, []llm.Target{of}); !errors.Is(err, models.ErrDeaf) {
		t.Errorf("to transcribe: %v", err)
	}
}

func TestWhatACompatibleProviderCannotBe(t *testing.T) {
	t.Parallel()
	ctx, s, o := t.Context(), service(t, testpg.Pool(t)), newOllama(t, "")
	for name, c := range map[string]struct {
		models.Compatible
		want error
	}{
		"an unknown API": {models.Compatible{API: "gemini", Name: "a", BaseURL: o.URL}, models.ErrUnknown},
		"no name":        {models.Compatible{API: llm.APIOpenAI, Name: " ", BaseURL: o.URL}, models.ErrCompatible},
		"two lines":      {models.Compatible{API: llm.APIOpenAI, Name: "a\nb", BaseURL: o.URL}, models.ErrCompatible},
		"a long name":    {models.Compatible{API: llm.APIOpenAI, Name: strings.Repeat("a", 61), BaseURL: o.URL}, models.ErrCompatible},
		"no address":     {models.Compatible{API: llm.APIOpenAI, Name: "a"}, models.ErrBaseURL},
		"half of one":    {models.Compatible{API: llm.APIOpenAI, Name: "a", BaseURL: "localhost:11434"}, models.ErrBaseURL},
		"another's id":   {models.Compatible{ID: llm.ProviderOpenAI, Name: "a", BaseURL: o.URL}, models.ErrUnknown},
		"nobody's id":    {models.Compatible{ID: llm.NewCompatible(llm.APIOpenAI), Name: "a", BaseURL: o.URL}, nil},
		"nobody's there": {models.Compatible{API: llm.APIOpenAI, Name: "a", BaseURL: "http://127.0.0.1:1/v1"}, nil},
	} {
		_, err := s.ConnectCompatible(ctx, c.Compatible)
		if err == nil || c.want != nil && !errors.Is(err, c.want) || c.want == nil && kind(err) == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, _ := s.Providers(ctx); len(got) != 0 {
		t.Errorf("providers %+v", got)
	}
}

// A model on somebody's own computer has to be loaded first. Whatever else there
// is to do goes on meanwhile.
func TestChoosingAModelThatTakesLong(t *testing.T) {
	t.Parallel()
	ctx, s, o := t.Context(), service(t, testpg.Pool(t)), newOllama(t, "")
	id, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "My computer", BaseURL: o.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	confirmed(t, s, id, "calls")
	chosen := make(chan error)
	go func() { chosen <- s.SetList(ctx, nil, models.Chat, []llm.Target{{Provider: id, Model: "calls"}}) }()
	for o.asked.Load() == 0 {
		if _, err := s.Lists(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", provider(t)); err != nil {
		t.Fatal(err)
	}
	close(o.loaded)
	if err := <-chosen; err != nil {
		t.Fatal(err)
	}
	if list := lists(t, s)[models.Chat]; len(list) != 1 || list[0].Provider != id {
		t.Errorf("chosen %v", list)
	}
	// It need not show it twice, but for one who chooses it.
	if err := s.Tried(ctx, llm.Target{Provider: id, Model: "calls"}); err != nil || o.asked.Load() != 1 {
		t.Errorf("asked %d times, %v", o.asked.Load(), err)
	}
	// One that went away meanwhile is not chosen.
	if err := s.Disconnect(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{{Provider: id, Model: "calls"}}); kind(err) != llm.KindNotConnected {
		t.Errorf("chosen, though it is gone: %v", err)
	}
}

func TestWithoutItsKeyFileACompatibleProviderIsStillKnown(t *testing.T) {
	t.Parallel()
	ctx, pool, o := t.Context(), testpg.Pool(t), newOllama(t, "")
	id, err := service(t, pool).ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "My computer", BaseURL: o.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	s := service(t, pool)
	if got, err := s.Providers(ctx); err != nil || len(got) != 1 || !got[0].Lost || got[0].Name != "My computer" {
		t.Errorf("providers %+v %v", got, err)
	}
	if _, err := s.ConnectCompatible(ctx, models.Compatible{ID: id, Name: "My computer", BaseURL: o.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Providers(ctx); len(got) != 1 || got[0].Lost {
		t.Errorf("connected again: %+v", got)
	}
}
