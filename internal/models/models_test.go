package models_test

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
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
		_, _ = io.WriteString(w, `{"data":[{"id":"m-1"},{"id":"m-2"}]}`)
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
	targets, err := s.Targets(ctx)
	if want := map[string]llm.Target{models.Chat: {Provider: llm.ProviderOpenAI, Model: "m-1"}}; err != nil || !reflect.DeepEqual(targets, want) {
		t.Errorf("targets %+v %v", targets, err)
	}
	if err := s.SetTarget(ctx, models.Chat, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-2"}); err != nil {
		t.Fatal(err)
	}
	if targets, _ := s.Targets(ctx); targets[models.Chat].Model != "m-2" {
		t.Errorf("after choosing: %+v", targets)
	}

	// Without its provider a use has no model.
	if err := s.Disconnect(ctx, llm.ProviderAnthropic); err != nil {
		t.Fatal(err)
	}
	if targets, _ := s.Targets(ctx); len(targets) != 0 {
		t.Errorf("after disconnecting: %+v", targets)
	}
	if err := s.SetTarget(ctx, models.Chat, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-2"}); kind(err) != llm.KindNotConnected {
		t.Errorf("choosing what is not connected: %v", err)
	}
}

// An agent searches with the model chosen for that, or else with its own, if that
// can.
func TestWhoSearches(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s, agent := service(t, pool), uuid.New()
	searches := func(when string, want llm.Target) {
		t.Helper()
		if got, _, err := s.SearchTarget(ctx, agent); err != nil || got != want {
			t.Errorf("%s: %v searches, not %v (%v)", when, got, want, err)
		}
	}
	searches("nothing is connected", llm.Target{})
	if err := s.Connect(ctx, llm.ProviderAnthropic, "good", url); err != nil {
		t.Fatal(err)
	}
	searches("its model cannot", llm.Target{})
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", url); err != nil {
		t.Fatal(err)
	}
	searches("another could, but nobody chose it", llm.Target{})
	claude, gpt, small := llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}
	if err := s.SetTarget(ctx, models.Search, claude); !errors.Is(err, models.ErrNoSearch) {
		t.Errorf("chosen, though it cannot: %v", err)
	}
	if err := s.SetTarget(ctx, models.Search, small); err != nil {
		t.Fatal(err)
	}
	searches("it is chosen", small)
	if err := s.SetTarget(ctx, models.Chat, gpt); err != nil {
		t.Fatal(err)
	}
	searches("it is still chosen", small)
	if err := s.SetTarget(ctx, models.Search, llm.Target{}); err != nil {
		t.Fatal(err)
	}
	searches("nobody is chosen any more", gpt)
	if err := s.SetTarget(ctx, models.Chat, llm.Target{}); !errors.Is(err, models.ErrUnknown) {
		t.Errorf("nobody to talk with: %v", err)
	}
	if err := s.SetTarget(ctx, models.Search, small); err != nil {
		t.Fatal(err)
	}
	if err := s.Disconnect(ctx, llm.ProviderOpenAI); err != nil {
		t.Fatal(err)
	}
	searches("its provider is gone", llm.Target{})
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

func TestAnAgentMayHaveAModelOfItsOwn(t *testing.T) {
	t.Parallel()
	pool := testpg.Pool(t)
	ctx, s, url := t.Context(), service(t, pool), provider(t)
	agent, other := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{agent, other} {
		if _, err := pool.Exec(ctx, `WITH p AS (INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', 'Ferney', now())),
			c AS (INSERT INTO conversations (id, created_at) VALUES ($1, now()))
			INSERT INTO agents (person_id, main_conversation_id, about, user_name, language) VALUES ($1, $1, '', '', 'en')`, id); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(what string, id uuid.UUID, want llm.Target) {
		t.Helper()
		if got, err := s.Target(ctx, id, models.Chat); err != nil || got != want {
			t.Errorf("%s: %+v %v", what, got, err)
		}
	}
	expect("nothing is connected", agent, llm.Target{})
	for _, id := range []string{llm.ProviderOpenAI, llm.ProviderAnthropic} {
		if err := s.Connect(ctx, id, "good", url); err != nil {
			t.Fatal(err)
		}
	}
	byDefault, own := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-2"}
	expect("the default", agent, byDefault)
	if err := s.SetOwn(ctx, agent, models.Chat, &own); err != nil {
		t.Fatal(err)
	}
	expect("its own", agent, own)
	expect("the other's", other, byDefault)

	// Neither waits for the other: its own does without a default.
	if err := s.Disconnect(ctx, llm.ProviderOpenAI); err != nil {
		t.Fatal(err)
	}
	expect("its own, without a default", agent, own)
	expect("the other's, without a default", other, llm.Target{})
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", url); err != nil {
		t.Fatal(err)
	}
	if err := s.Disconnect(ctx, llm.ProviderAnthropic); err != nil {
		t.Fatal(err)
	}
	expect("its own is disconnected", agent, byDefault)

	if err := s.SetOwn(ctx, agent, models.Chat, &own); kind(err) != llm.KindNotConnected {
		t.Errorf("choosing what is not connected: %v", err)
	}
	if err := s.SetOwn(ctx, uuid.New(), models.Chat, &byDefault); !errors.Is(err, models.ErrUnknown) {
		t.Errorf("for nobody: %v", err)
	}
	if err := s.SetOwn(ctx, agent, models.Chat, &llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOwn(ctx, agent, models.Chat, nil); err != nil {
		t.Fatal(err)
	}
	expect("back to the default", agent, byDefault)
}
