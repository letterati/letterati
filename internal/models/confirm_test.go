package models_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/testpg"
)

// A model of which nobody can say that it takes enough is only used at the user's word,
// whoever provides it.
func TestTheUserConfirmsWhatNobodyKnows(t *testing.T) {
	t.Parallel()
	ctx, s, o := t.Context(), service(t, testpg.Pool(t)), newOllama(t, "")
	close(o.loaded)
	rack, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "Rack", BaseURL: o.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"a/short","context_length":32768,"supported_parameters":["tools"]},{"id":"a/long","context_length":128000,"supported_parameters":["tools"]}]}`)
	}))
	t.Cleanup(router.Close)
	if err := s.Connect(ctx, llm.ProviderOpenRouter, "k", router.URL); err != nil {
		t.Fatal(err)
	}
	// What is chosen by itself needs no word.
	if got := lists(t, s)[models.Chat]; len(got) != 1 || got[0].Model != "a/long" {
		t.Errorf("begins with %v", got)
	}

	short, calls := llm.Target{Provider: llm.ProviderOpenRouter, Model: "a/short"}, llm.Target{Provider: rack, Model: "calls"}
	asks := func(when string, usage string, of llm.Target, listed int) {
		t.Helper()
		err := s.SetList(ctx, nil, usage, []llm.Target{of})
		if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != llm.KindContext || e.Context != listed {
			t.Errorf("%s: %v", when, err)
		}
	}
	for _, usage := range []string{models.Chat, models.Outside, models.Background} {
		asks("listed with less for "+usage, usage, short, 32_768)
	}
	if err := s.SetList(ctx, nil, models.Search, []llm.Target{short}); err != nil {
		t.Errorf("to search with: %v", err)
	}
	asks("without a list", models.Chat, calls, 0)
	for _, list := range []string{`{"data":[{"id":"other","context_length":128000}]}`, `{"data":[{"id":"calls"}]}`, "no list"} {
		o.list.Store(&list)
		asks(list, models.Chat, calls, 0)
	}
	if n := o.asked.Load(); n != 0 {
		t.Errorf("it was asked %d times before the user said anything", n)
	}

	for _, of := range []llm.Target{short, calls} {
		if err := s.Confirm(ctx, of.Provider, of.Model); err != nil {
			t.Fatal(err)
		}
		if err := s.SetList(ctx, nil, models.Chat, []llm.Target{of}); err != nil {
			t.Errorf("%s, confirmed: %v", of, err)
		}
	}
	// The word is about one model, and does not make it call tools.
	asks("another one", models.Chat, llm.Target{Provider: rack, Model: "speaks"}, 0)
	if err := s.Confirm(ctx, rack, "speaks"); err != nil {
		t.Fatal(err)
	}
	if err := s.Try(ctx, llm.Target{Provider: rack, Model: "speaks"}); kind(err) != llm.KindNoTools {
		t.Errorf("one that calls no tools: %v", err)
	}
	if err := s.Confirm(ctx, llm.NewCompatible(llm.APIOpenAI), "calls"); kind(err) != llm.KindNotConnected {
		t.Errorf("of nobody: %v", err)
	}
	if err := s.Confirm(ctx, rack, ""); !errors.Is(err, models.ErrUnknown) {
		t.Errorf("no model: %v", err)
	}
}
