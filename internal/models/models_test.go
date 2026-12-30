package models_test

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/vault"
)

var quiet = slog.New(slog.DiscardHandler)

func service(t *testing.T, pool *pgxpool.Pool) *models.Service {
	t.Helper()
	v, err := vault.Open(filepath.Join(t.TempDir(), "key"), quiet)
	if err != nil {
		t.Fatal(err)
	}
	return models.New(pool, v, clock.NewFake(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)), quiet)
}

// provider takes the key "good" and offers two models.
func provider(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.Header.Get("Authorization")+r.Header.Get("x-api-key"), "good") {
			http.Error(w, `{"error":{"message":"no"}}`, http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"m-1","context_length":200000,"max_input_tokens":200000},{"id":"m-2","context_length":200000,"max_input_tokens":200000}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func kind(err error) llm.ErrorKind {
	if e, ok := errors.AsType[*llm.Error](err); ok {
		return e.Kind
	}
	return ""
}

func TestConnectingGivesTheUsesAModel(t *testing.T) {
	t.Parallel()
	ctx, s, url := t.Context(), service(t, testpg.Pool(t)), provider(t)
	if err := s.Connect(ctx, llm.ProviderOpenAI, " good\n", url+"/"); err != nil {
		t.Fatal(err)
	}
	// The second one is there, but nothing that was chosen changes.
	if err := s.Connect(ctx, llm.ProviderAnthropic, "good", url); err != nil {
		t.Fatal(err)
	}
	got, err := s.Providers(ctx)
	if want := []models.Provider{{ID: llm.ProviderAnthropic, BaseURL: url}, {ID: llm.ProviderOpenAI, BaseURL: url}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("providers %+v %v", got, err)
	}
	if access, err := s.Access(ctx, llm.ProviderOpenAI); err != nil || access.Key != "good" || access.BaseURL != url {
		t.Errorf("access %+v %v", access, err)
	}
	if got, want := lists(t, s), map[string][]llm.Target{models.Chat: {{Provider: llm.ProviderOpenAI, Model: "m-1"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("lists %+v", got)
	}
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{{Provider: llm.ProviderAnthropic, Model: "m-2"}}); err != nil {
		t.Fatal(err)
	}
	if got := lists(t, s)[models.Chat]; len(got) != 1 || got[0].Model != "m-2" {
		t.Errorf("after choosing: %+v", got)
	}

	// Without its provider it stays chosen.
	if err := s.Disconnect(ctx, llm.ProviderAnthropic); err != nil {
		t.Fatal(err)
	}
	if got := lists(t, s)[models.Chat]; len(got) != 1 || got[0].Model != "m-2" {
		t.Errorf("after disconnecting: %+v", got)
	}
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{{Provider: llm.ProviderAnthropic, Model: "m-1"}}); kind(err) != llm.KindNotConnected {
		t.Errorf("choosing what is not connected: %v", err)
	}
}

// An agent searches with the model chosen for that, or else with its own, if that
// can.
func TestWhoSearches(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s, agent := service(t, pool), somebody(t, pool)
	searches := func(when string, chosen bool, want ...llm.Target) {
		t.Helper()
		if got, is, err := s.Searchers(ctx, agent); err != nil || !slices.Equal(got, want) || is != chosen {
			t.Errorf("%s: %v searches, not %v (%v %v)", when, got, want, is, err)
		}
	}
	searches("nothing is connected", false)
	if err := s.Connect(ctx, llm.ProviderAnthropic, "good", url); err != nil {
		t.Fatal(err)
	}
	searches("its model cannot", false)
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", url); err != nil {
		t.Fatal(err)
	}
	searches("another could, but nobody chose it", false)
	claude, gpt, small := llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}
	if err := s.SetList(ctx, nil, models.Search, []llm.Target{claude}); !errors.Is(err, models.ErrNoSearch) {
		t.Errorf("chosen, though it cannot: %v", err)
	}
	if err := s.SetList(ctx, nil, models.Search, []llm.Target{small}); err != nil {
		t.Fatal(err)
	}
	searches("it is chosen", true, small)
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{gpt}); err != nil {
		t.Fatal(err)
	}
	searches("it is still chosen", true, small)
	if err := s.SetList(ctx, nil, models.Search, nil); err != nil {
		t.Fatal(err)
	}
	searches("nobody is chosen any more", false, gpt)
	if err := s.SetList(ctx, nil, models.Chat, nil); !errors.Is(err, models.ErrList) {
		t.Errorf("nobody to talk with: %v", err)
	}
	if err := s.SetList(ctx, nil, models.Search, []llm.Target{small, gpt}); err != nil {
		t.Fatal(err)
	}
	searches("two are chosen", true, small, gpt)

	// One with an empty list of its own does not have the default.
	if err := s.SetList(ctx, &agent, models.Search, nil); err != nil {
		t.Fatal(err)
	}
	searches("none of its own", false, gpt)
	if err := s.SetList(ctx, &agent, models.Search, []llm.Target{gpt}); err != nil {
		t.Fatal(err)
	}
	searches("one of its own", true, gpt)
	if err := s.Follow(ctx, agent, models.Search); err != nil {
		t.Fatal(err)
	}
	searches("the default again", true, small, gpt)
	if err := s.Disconnect(ctx, llm.ProviderOpenAI); err != nil {
		t.Fatal(err)
	}
	searches("its provider is gone, and nobody takes its place", true)
}

// Only OpenRouter offers models of which it says that they take no pictures.
func TestWhichModelsSee(t *testing.T) {
	t.Parallel()
	ctx, s := t.Context(), service(t, testpg.Pool(t))
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			asked++
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"a/sees","supported_parameters":["tools"],"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}},{"id":"a/reads","supported_parameters":["tools"],"architecture":{"input_modalities":["text"],"output_modalities":["text"]}}]}`)
	}))
	defer srv.Close()
	if err := s.Connect(ctx, llm.ProviderOpenRouter, "k", srv.URL); err != nil {
		t.Fatal(err)
	}
	asked = 0
	for target, want := range map[llm.Target]bool{
		{Provider: llm.ProviderAnthropic, Model: "any"}: true, {Provider: llm.ProviderOpenRouter, Model: "a/sees"}: true, {Provider: llm.ProviderOpenRouter, Model: "a/reads"}: false,
	} {
		for range 2 {
			if got := s.Sees(ctx, target); got != want {
				t.Errorf("%s sees: %v", target, got)
			}
		}
	}
	if asked != 1 {
		t.Errorf("the list was asked for %d times", asked)
	}
}

func TestWhatDoesNotWorkIsNotKept(t *testing.T) {
	t.Parallel()
	ctx, s, url := t.Context(), service(t, testpg.Pool(t)), provider(t)
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", url); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(ctx, llm.ProviderOpenAI, "bad", url); kind(err) != llm.KindAuth {
		t.Errorf("a refused key: %v", err)
	}
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", "http://127.0.0.1:1"); kind(err) != llm.KindUnavailable {
		t.Errorf("nobody there: %v", err)
	}
	for _, bad := range []string{"api.example.com", "ftp://example.com", "https://", "https://u:p@example.com", "https://example.com?a=b"} {
		if err := s.Connect(ctx, llm.ProviderOpenAI, "good", bad); !errors.Is(err, models.ErrBaseURL) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	for _, unknown := range []string{"", "nobody", llm.ProviderChatGPT} {
		if err := s.Connect(ctx, unknown, "good", url); !errors.Is(err, models.ErrUnknown) {
			t.Errorf("%q: %v", unknown, err)
		}
	}
	if access, err := s.Access(ctx, llm.ProviderOpenAI); err != nil || access.Key != "good" || access.BaseURL != url {
		t.Errorf("the first one is gone: %+v %v", access, err)
	}
}

func TestWithoutItsKeyFileAProviderHasToBeConnectedAgain(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	if err := service(t, pool).Connect(ctx, llm.ProviderOpenAI, "good", url); err != nil {
		t.Fatal(err)
	}
	var stored []byte
	if err := pool.QueryRow(ctx, "SELECT credential FROM providers").Scan(&stored); err != nil || strings.Contains(string(stored), "good") {
		t.Errorf("stored %q %v", stored, err)
	}
	s := service(t, pool)
	if got, err := s.Providers(ctx); err != nil || len(got) != 0 {
		t.Errorf("providers %+v %v", got, err)
	}
	if _, err := s.Access(ctx, llm.ProviderOpenAI); kind(err) != llm.KindNotConnected {
		t.Errorf("access: %v", err)
	}
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", url); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Providers(ctx); len(got) != 1 {
		t.Errorf("connected again: %+v", got)
	}
}
