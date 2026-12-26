package models_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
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

// somebody makes an agent.
func somebody(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(t.Context(), `WITH p AS (INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', 'Ferney', now())),
		c AS (INSERT INTO conversations (id, created_at) VALUES ($1, now()))
		INSERT INTO agents (person_id, main_conversation_id, about, user_name, language) VALUES ($1, $1, '', '', 'en')`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestWhoIsAskedInWhichOrder(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s, ada, bea := service(t, pool), somebody(t, pool), somebody(t, pool)
	expect := func(when string, id uuid.UUID, want ...llm.Target) {
		t.Helper()
		if got, err := s.Line(ctx, id, models.Chat); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v", when, got, err)
		}
	}
	set := func(agent *uuid.UUID, list ...llm.Target) {
		t.Helper()
		if err := s.SetBackups(ctx, agent, list); err != nil {
			t.Fatal(err)
		}
	}
	expect("nothing is connected", ada, llm.Target{})
	for _, id := range []string{llm.ProviderOpenAI, llm.ProviderAnthropic} {
		if err := s.Connect(ctx, id, "good", url); err != nil {
			t.Fatal(err)
		}
	}
	gpt, mini := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}
	claude, haiku := llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-2"}
	expect("none are chosen", ada, gpt)
	set(nil, claude, gpt, mini)
	expect("the main one is not asked twice", ada, gpt, claude, mini)

	// One with a model of its own has the same backups, and the default is none of them
	// unless it stands there.
	if err := s.SetOwn(ctx, bea, models.Chat, &claude); err != nil {
		t.Fatal(err)
	}
	expect("a model of its own", bea, claude, gpt, mini)
	set(nil, mini)
	expect("the default is not in the list", bea, claude, mini)

	set(&ada, haiku, claude)
	expect("a list of its own", ada, gpt, haiku, claude)
	expect("which the other has not", bea, claude, mini)
	set(&ada)
	expect("an empty one", ada, gpt)
	if all, err := s.Backups(ctx); err != nil || !slices.Equal(all.Common, []llm.Target{mini}) || len(all.Own) != 0 {
		t.Errorf("all lists %+v %v", all, err)
	}
	if err := s.ShareBackups(ctx, ada); err != nil {
		t.Fatal(err)
	}
	expect("that of all again", ada, gpt, mini)

	// What is no list changes nothing.
	many := []llm.Target{gpt, mini, claude, haiku, {Provider: llm.ProviderOpenAI, Model: "m-3"}, {Provider: llm.ProviderOpenAI, Model: "m-4"}}
	nobody := uuid.New()
	for name, c := range map[string]struct {
		agent *uuid.UUID
		list  []llm.Target
		want  error
	}{
		"too many":  {nil, many, models.ErrBackups},
		"twice":     {nil, []llm.Target{claude, claude}, models.ErrBackups},
		"no model":  {nil, []llm.Target{{Provider: llm.ProviderOpenAI}}, models.ErrUnknown},
		"for whom?": {&nobody, []llm.Target{claude}, models.ErrUnknown},
	} {
		if err := s.SetBackups(ctx, c.agent, c.list); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.SetBackups(ctx, nil, []llm.Target{claude, {Provider: llm.ProviderOpenRouter, Model: "m"}}); kind(err) != llm.KindNotConnected {
		t.Errorf("not connected: %v", err)
	}
	expect("nothing has changed", ada, gpt, mini)
	set(nil, many[1:]...)
	expect("as many as there may be", ada, append([]llm.Target{gpt}, many[1:]...)...)

	// Without their provider they are gone, from every list.
	set(&bea, gpt, haiku)
	if err := s.Disconnect(ctx, llm.ProviderAnthropic); err != nil {
		t.Fatal(err)
	}
	expect("without a provider", ada, gpt, mini, many[4], many[5])
	expect("without that of its own", bea, gpt)
}

// Private chats with others go with a model of their own, if there is one, and otherwise
// as the agent talks elsewhere.
func TestWhoIsAskedInPrivateChats(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s, ada := service(t, pool), somebody(t, pool)
	for _, id := range []string{llm.ProviderOpenAI, llm.ProviderAnthropic} {
		if err := s.Connect(ctx, id, "good", url); err != nil {
			t.Fatal(err)
		}
	}
	gpt, mini := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}
	claude, haiku := llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-2"}
	expect := func(when string, want ...llm.Target) {
		t.Helper()
		if got, err := s.Line(ctx, ada, models.Outside); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v", when, got, err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expect("none is chosen", gpt)
	must(s.SetBackups(ctx, nil, []llm.Target{mini}))
	must(s.SetOwn(ctx, ada, models.Chat, &claude))
	expect("its own", claude, mini)
	must(s.SetTarget(ctx, models.Outside, gpt))
	expect("that of all", gpt, mini)
	must(s.SetOwn(ctx, ada, models.Outside, &haiku))
	expect("its own for this", haiku, mini)
	if got, err := s.Line(ctx, ada, models.Chat); err != nil || !slices.Equal(got, []llm.Target{claude, mini}) {
		t.Errorf("elsewhere %v %v", got, err)
	}
	must(s.SetOwn(ctx, ada, models.Outside, nil))
	must(s.SetTarget(ctx, models.Outside, llm.Target{}))
	expect("none again", claude, mini)
}

// What a compatible provider lists of a model's length counts for a backup too, and
// only one that is new to the list is tried.
func TestACompatibleBackupIsTriedOnce(t *testing.T) {
	t.Parallel()
	ctx, pool := t.Context(), testpg.Pool(t)
	s, ada := service(t, pool), somebody(t, pool)
	o, list := newOllama(t, ""), `{"data":[{"id":"calls","context_length":64000},{"id":"speaks"}]}`
	close(o.loaded)
	o.list.Store(&list)
	id, err := s.ConnectCompatible(ctx, models.Compatible{Name: "Rack", BaseURL: o.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	good, mute := llm.Target{Provider: id, Model: "calls"}, llm.Target{Provider: id, Model: "speaks"}
	if err := s.SetBackups(ctx, nil, []llm.Target{mute}); kind(err) != llm.KindNoTools {
		t.Errorf("one that calls no tools: %v", err)
	}
	if err := s.SetBackups(ctx, nil, []llm.Target{good}); err != nil {
		t.Fatal(err)
	}
	tried := o.asked.Load()
	for _, agent := range []*uuid.UUID{nil, &ada} {
		if err := s.SetBackups(ctx, agent, []llm.Target{good}); err != nil || o.asked.Load() != tried {
			t.Errorf("tried %d times, before %d (%v)", o.asked.Load(), tried, err)
		}
	}
	if got, err := s.Line(ctx, ada, models.Chat); err != nil || !reflect.DeepEqual(got, []llm.Target{{}, {Provider: id, Model: "calls", Context: 64_000}}) {
		t.Errorf("asks %+v %v", got, err)
	}
}

func TestWhatIsKnownOfOutages(t *testing.T) {
	t.Parallel()
	c := clock.NewFake(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC))
	o := models.NewOutages(c)
	gpt, mini, claude := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1", Context: 5}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}
	fails := func(of llm.Target, kind llm.ErrorKind, after time.Duration) {
		o.Failed(of, &llm.Error{Kind: kind, Provider: of.Provider, RetryAfter: after})
	}
	lasts := func(what string, of llm.Target, want time.Duration) {
		t.Helper()
		one, is := o.Of(of)
		if got := one.Until.Sub(c.Now()); is != (want > 0) || is && got != want {
			t.Errorf("%s: %v for %v, not %v", what, is, got, want)
		}
	}
	lasts("nothing is known", gpt, 0)
	for _, want := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		fails(gpt, llm.KindUnavailable, 0)
		fails(gpt, llm.KindUnavailable, 0) // another agent asked at the same time
		lasts("it doubles", gpt, want*time.Minute)
		lasts("the other is well", mini, 0)
		c.Advance(want * time.Minute)
		lasts("it is over", gpt, 0)
	}
	if n := len(o.List()); n != 0 {
		t.Errorf("%d are told of that may be well again", n)
	}
	o.Worked(gpt)
	fails(gpt, llm.KindRateLimited, 0)
	lasts("it begins anew", gpt, time.Minute)

	// The rest is the same with all of a provider's models.
	fails(mini, llm.KindAuth, 0)
	lasts("the key is refused", llm.Target{Provider: llm.ProviderOpenAI, Model: "m-9"}, time.Minute)
	lasts("another's is not", claude, 0)
	c.Advance(time.Hour)
	if list := o.List(); len(list) != 1 || list[0].Model != "" || list[0].Provider != llm.ProviderOpenAI || list[0].Err.Kind != llm.KindAuth {
		t.Errorf("told of %+v", list)
	}
	o.Worked(gpt)
	fails(claude, llm.KindLimit, 5*time.Hour)
	lasts("the provider says how long", claude, 5*time.Hour)
	fails(claude, llm.KindLimit, 0)
	lasts("which still holds", claude, 5*time.Hour)
	c.Advance(5 * time.Hour)
	if n := len(o.List()); n != 0 {
		t.Errorf("%d are told of that should be well again", n)
	}
}

func TestConnectingOrChoosingForgetsAnOutage(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	v, err := vault.Open(filepath.Join(t.TempDir(), "key"), quiet)
	if err != nil {
		t.Fatal(err)
	}
	s, ada := models.New(pool, v, clock.NewFake(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)), quiet), somebody(t, pool)
	gpt, mini := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", url); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		do      func() error
		forgets bool
	}{
		"connecting":           {func() error { return s.Connect(ctx, llm.ProviderOpenAI, "good", url) }, true},
		"a key that is no use": {func() error { _ = s.Connect(ctx, llm.ProviderOpenAI, "bad", url); return nil }, false},
		"choosing":             {func() error { return s.SetTarget(ctx, models.Chat, gpt) }, true},
		"choosing its own":     {func() error { return s.SetOwn(ctx, ada, models.Chat, &gpt) }, true},
		"with a letter":        {func() error { return s.Tried(ctx, gpt) }, true},
		"a new backup":         {func() error { return s.SetBackups(ctx, nil, []llm.Target{mini, gpt}) }, true},
		"another order": {func() error {
			err := s.SetBackups(ctx, nil, []llm.Target{gpt, mini})
			s.Outages.Failed(gpt, &llm.Error{Kind: llm.KindAuth, Provider: gpt.Provider})
			return errors.Join(err, s.SetBackups(ctx, nil, []llm.Target{mini, gpt}))
		}, false},
	} {
		if err := s.SetBackups(ctx, nil, nil); err != nil {
			t.Fatal(err)
		}
		s.Outages.Failed(gpt, &llm.Error{Kind: llm.KindAuth, Provider: gpt.Provider})
		if err := c.do(); err != nil {
			t.Fatal(err)
		}
		if _, is := s.Outages.Of(gpt); is == c.forgets {
			t.Errorf("%s: still in trouble %v", name, is)
		}
	}
}
