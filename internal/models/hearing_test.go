package models_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/testpg"
)

// Nobody gets a recording whom the user did not choose, but for Gemini and OpenAI as
// long as they chose nothing at all.
func TestWhoTranscribes(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s := service(t, pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	choose := func(list ...llm.Target) error { return s.SetList(ctx, nil, models.Hearing, list) }
	hears := func(when string, want ...llm.Target) {
		t.Helper()
		if got, err := s.Transcribers(ctx); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v, not %v (%v)", when, got, want, err)
		}
	}
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"models":[]}`) }))
	t.Cleanup(google.Close)
	gemini, openai := llm.Transcribers[0], llm.Transcribers[1]

	hears("nothing is connected")
	must(s.Connect(ctx, llm.ProviderAnthropic, "good", url))
	hears("one that cannot")
	must(s.Connect(ctx, llm.ProviderOpenAI, "good", url))
	hears("OpenAI alone", openai)
	must(s.Connect(ctx, llm.ProviderGemini, "good", google.URL))
	hears("Gemini too", gemini)

	must(choose(openai, gemini))
	hears("both are chosen", openai, gemini)
	must(s.Disconnect(ctx, llm.ProviderOpenAI))
	hears("the first is not connected", gemini)
	must(s.Disconnect(ctx, llm.ProviderGemini))
	hears("none that was chosen is connected")
	must(s.Connect(ctx, llm.ProviderOpenAI, "good", url))
	hears("one is again", openai)
	must(s.Connect(ctx, llm.ProviderGemini, "good", google.URL))
	hears("and both", openai, gemini)
	must(choose(openai))
	must(choose())
	hears("nobody is wanted")

	must(choose(gemini))
	for _, t1 := range []llm.Target{{Provider: llm.ProviderAnthropic, Model: "m-1"}, {Provider: llm.ProviderOpenAI, Model: "m-1"}} {
		if err := choose(gemini, t1); !errors.Is(err, models.ErrDeaf) {
			t.Errorf("%v: %v", t1, err)
		}
	}
	if err := choose(llm.Target{Provider: llm.NewCompatible(llm.APIOpenAI), Model: "whisper"}); kind(err) != llm.KindNotConnected {
		t.Error(err)
	}
	if ada := somebody(t, pool); !errors.Is(s.SetList(ctx, &ada, models.Hearing, []llm.Target{openai}), models.ErrUnknown) {
		t.Error("an agent has a list of its own")
	}
	hears("nothing else took its place", gemini)
}

func TestAServerOfOnesOwnTranscribes(t *testing.T) {
	t.Parallel()
	ctx, s := t.Context(), service(t, testpg.Pool(t))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.FormValue("model") != "whisper" {
			http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"text":""}`)
	}))
	t.Cleanup(srv.Close)
	id, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "My computer", BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Transcribers(ctx); err != nil || len(got) > 0 {
		t.Errorf("nobody chose %v (%v)", got, err)
	}
	err = s.SetList(ctx, nil, models.Hearing, []llm.Target{{Provider: id, Model: "gone"}})
	if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != llm.KindNoModel || e.Name != "My computer" {
		t.Errorf("one that is not there: %v", err)
	}
	whisper := llm.Target{Provider: id, Model: "whisper"}
	if err := s.SetList(ctx, nil, models.Hearing, []llm.Target{whisper}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Transcribers(ctx); err != nil || !slices.Equal(got, []llm.Target{whisper}) {
		t.Errorf("%v %v", got, err)
	}
}
