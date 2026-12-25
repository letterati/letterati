package models_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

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
	hears := func(when string, want llm.Target) {
		t.Helper()
		if got, err := s.HearingTarget(ctx); err != nil || got != want {
			t.Errorf("%s: %v, not %v (%v)", when, got, want, err)
		}
	}
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"models":[]}`) }))
	t.Cleanup(google.Close)
	gemini, openai, none := llm.Transcribers[0], llm.Transcribers[1], llm.Target{}

	hears("nothing is connected", none)
	must(s.Connect(ctx, llm.ProviderAnthropic, "good", url))
	hears("one that cannot", none)
	must(s.Connect(ctx, llm.ProviderOpenAI, "good", url))
	hears("OpenAI alone", openai)
	must(s.Connect(ctx, llm.ProviderGemini, "good", google.URL))
	hears("Gemini too", gemini)

	must(s.SetHearing(ctx, openai))
	hears("it is chosen", openai)
	must(s.Disconnect(ctx, llm.ProviderOpenAI))
	hears("the one that was chosen is gone", none)
	must(s.Connect(ctx, llm.ProviderOpenAI, "good", url))
	hears("it is there again", openai)
	must(s.SetHearing(ctx, none))
	hears("nobody is wanted", none)
	must(s.Disconnect(ctx, llm.ProviderGemini))
	must(s.Connect(ctx, llm.ProviderGemini, "good", google.URL))
	hears("still nobody", none)

	if err := s.SetHearing(ctx, gemini); err != nil {
		t.Error(err)
	}
	for _, t1 := range []llm.Target{{Provider: llm.ProviderAnthropic, Model: "m-1"}, {Provider: llm.ProviderOpenAI, Model: "m-1"}, {Provider: llm.NewCompatible()}, {Model: "m-1"}} {
		if err := s.SetHearing(ctx, t1); !errors.Is(err, models.ErrDeaf) {
			t.Errorf("%v: %v", t1, err)
		}
	}
	if err := s.SetHearing(ctx, llm.Target{Provider: llm.NewCompatible(), Model: "whisper"}); kind(err) != llm.KindNotConnected {
		t.Error(err)
	}
	if err := s.SetOwn(ctx, uuid.New(), models.Hearing, &openai); !errors.Is(err, models.ErrUnknown) {
		t.Errorf("an agent has one of its own: %v", err)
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
	id, err := s.ConnectCompatible(ctx, models.Compatible{Name: "My computer", BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.HearingTarget(ctx); err != nil || got.Provider != "" {
		t.Errorf("nobody chose %v (%v)", got, err)
	}
	err = s.SetHearing(ctx, llm.Target{Provider: id, Model: "gone"})
	if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != llm.KindNoModel || e.Name != "My computer" {
		t.Errorf("one that is not there: %v", err)
	}
	whisper := llm.Target{Provider: id, Model: "whisper"}
	if err := s.SetHearing(ctx, whisper); err != nil {
		t.Fatal(err)
	}
	if got, err := s.HearingTarget(ctx); err != nil || got != whisper {
		t.Errorf("%v %v", got, err)
	}
}
