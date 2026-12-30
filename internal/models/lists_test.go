package models_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/testpg"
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

// lists are the default ones.
func lists(t *testing.T, s *models.Service) map[string][]llm.Target {
	t.Helper()
	all, err := s.Lists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return all.Default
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
		if err := s.SetList(ctx, agent, models.Chat, list); err != nil {
			t.Fatal(err)
		}
	}
	expect("nothing is connected", ada)
	for _, id := range []string{llm.ProviderOpenAI, llm.ProviderAnthropic} {
		if err := s.Connect(ctx, id, "good", url); err != nil {
			t.Fatal(err)
		}
	}
	gpt, mini := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}
	claude, haiku := llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-2"}
	expect("only the first that was connected", ada, gpt)
	set(nil, claude, gpt, mini)
	expect("the default", ada, claude, gpt, mini)

	set(&bea, haiku, claude)
	expect("a list of its own", bea, haiku, claude)
	expect("which the other has not", ada, claude, gpt, mini)
	set(nil, mini)
	expect("another default", ada, mini)
	expect("which changes nothing for it", bea, haiku, claude)
	if all, err := s.Lists(ctx); err != nil || !reflect.DeepEqual(all, models.Lists{
		Default: map[string][]llm.Target{models.Chat: {mini}}, Own: map[uuid.UUID]map[string][]llm.Target{bea: {models.Chat: {haiku, claude}}},
	}) {
		t.Errorf("all lists %+v %v", all, err)
	}
	if err := s.Follow(ctx, bea, models.Chat); err != nil {
		t.Fatal(err)
	}
	expect("the default again", bea, mini)

	// What is no list changes nothing.
	many := []llm.Target{gpt, mini, claude, haiku, {Provider: llm.ProviderOpenAI, Model: "m-3"}, {Provider: llm.ProviderOpenAI, Model: "m-4"}}
	nobody := uuid.New()
	for name, c := range map[string]struct {
		agent *uuid.UUID
		usage string
		list  []llm.Target
		want  error
	}{
		"too many":  {nil, models.Chat, append(many, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-5"}), models.ErrList},
		"none":      {nil, models.Chat, nil, models.ErrList},
		"twice":     {nil, models.Chat, []llm.Target{claude, claude}, models.ErrList},
		"no model":  {nil, models.Chat, []llm.Target{{Provider: llm.ProviderOpenAI}}, models.ErrUnknown},
		"for what?": {nil, "drawing", []llm.Target{gpt}, models.ErrUnknown},
		"for whom?": {&nobody, models.Chat, []llm.Target{claude}, models.ErrUnknown},
		"nobody's":  {&nobody, models.Search, nil, models.ErrUnknown},
	} {
		if err := s.SetList(ctx, c.agent, c.usage, c.list); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{claude, {Provider: llm.ProviderOpenRouter, Model: "m"}}); kind(err) != llm.KindNotConnected {
		t.Errorf("not connected: %v", err)
	}
	expect("nothing has changed", ada, mini)
	set(nil, many...)
	expect("as many as there may be", ada, many...)

	// Without their provider they keep their places, and are passed over.
	set(&ada, claude, haiku)
	set(&bea, haiku, gpt)
	if err := s.Disconnect(ctx, llm.ProviderAnthropic); err != nil {
		t.Fatal(err)
	}
	expect("the default", uuid.New(), gpt, mini, many[4], many[5])
	expect("what is connected of its own", bea, gpt)
	expect("none of its own, and so nobody else", ada, claude, haiku)
	// Such a list may still be put in order and get another one, but none like it.
	set(&bea, gpt, haiku, mini)
	if err := s.SetList(ctx, &bea, models.Chat, []llm.Target{gpt, haiku, claude}); kind(err) != llm.KindNotConnected {
		t.Errorf("added what is not connected: %v", err)
	}
	if err := s.Connect(ctx, llm.ProviderAnthropic, "good", url); err != nil {
		t.Fatal(err)
	}
	expect("as before", uuid.New(), many...)
	expect("its own again", ada, claude, haiku)
	expect("in its place", bea, gpt, haiku, mini)
}

// Private chats with others have a list of their own, and without one, or with an empty
// one, an agent talks there as it does elsewhere.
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
	must(s.SetList(ctx, &ada, models.Chat, []llm.Target{claude, mini}))
	expect("its own", claude, mini)
	must(s.SetList(ctx, nil, models.Outside, []llm.Target{gpt, haiku}))
	expect("the default for this", gpt, haiku)
	must(s.SetList(ctx, &ada, models.Outside, []llm.Target{haiku}))
	expect("its own for this", haiku)
	if got, err := s.Line(ctx, ada, models.Chat); err != nil || !slices.Equal(got, []llm.Target{claude, mini}) {
		t.Errorf("elsewhere %v %v", got, err)
	}
	if got, err := s.Line(ctx, ada, models.Background); err != nil || !slices.Equal(got, []llm.Target{claude, mini}) {
		t.Errorf("in the background, where nothing was chosen, %v %v", got, err)
	}
	must(s.Disconnect(ctx, llm.ProviderAnthropic))
	expect("not connected, and nobody takes its place", haiku)
	must(s.SetList(ctx, &ada, models.Outside, nil))
	expect("as elsewhere, whatever the default for this is", mini)
	must(s.Follow(ctx, ada, models.Outside))
	expect("the default for this again", gpt)
}

// The model that a first letter was written with comes first, and the others are asked
// after it as they are for everybody.
func TestAModelWithAFirstLetter(t *testing.T) {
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
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{gpt, claude, mini}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		first *llm.Target
		want  []llm.Target
	}{
		{&haiku, []llm.Target{haiku, claude, mini}},
		{&claude, []llm.Target{claude, mini}}, // written once more
		{nil, []llm.Target{gpt, claude, mini}},
	} {
		if err := models.PutFirst(ctx, pool, ada, c.first); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Line(ctx, ada, models.Chat); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("with %v: %v %v", c.first, got, err)
		}
	}

	// It comes in place of the one that would have answered.
	if err := s.Disconnect(ctx, llm.ProviderOpenAI); err != nil {
		t.Fatal(err)
	}
	if err := models.PutFirst(ctx, pool, ada, &haiku); err != nil {
		t.Fatal(err)
	}
	if all, err := s.Lists(ctx); err != nil || !slices.Equal(all.Own[ada][models.Chat], []llm.Target{haiku, gpt, mini}) {
		t.Errorf("its own are %v %v", all.Own[ada], err)
	}
	if err := models.PutFirst(ctx, pool, ada, &gpt); kind(err) != llm.KindNotConnected {
		t.Errorf("one that is not connected: %v", err)
	}
}

// Whoever connects a provider when no model can be used wants to use it.
func TestConnectingWhenNoModelIsConnected(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s := service(t, pool)
	gpt, claude := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}
	steps := []struct {
		do   func() error
		want []llm.Target
	}{
		{func() error { return s.Connect(ctx, gpt.Provider, "good", url) }, []llm.Target{{Provider: gpt.Provider, Model: "m-1"}}},
		{func() error { return s.SetList(ctx, nil, models.Chat, []llm.Target{gpt}) }, []llm.Target{gpt}},
		{func() error { return s.Disconnect(ctx, gpt.Provider) }, []llm.Target{gpt}},
		{func() error { return s.Connect(ctx, gpt.Provider, "good", url) }, []llm.Target{gpt}},
		{func() error { return s.Disconnect(ctx, gpt.Provider) }, []llm.Target{gpt}},
		{func() error { return s.Connect(ctx, claude.Provider, "good", url) }, []llm.Target{gpt, claude}},
	}
	for i, step := range steps {
		if err := step.do(); err != nil {
			t.Fatal(err)
		}
		if got := lists(t, s)[models.Chat]; !slices.Equal(got, step.want) {
			t.Errorf("after step %d: %v", i, got)
		}
	}
}

// What a compatible provider lists of a model's length counts wherever the model stands,
// and only one that is new to the list is tried.
func TestACompatibleModelIsTriedOnce(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s, ada := service(t, pool), somebody(t, pool)
	o, list := newOllama(t, ""), `{"data":[{"id":"calls","context_length":128000},{"id":"speaks"}]}`
	close(o.loaded)
	o.list.Store(&list)
	id, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "Rack", BaseURL: o.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(ctx, llm.ProviderOpenAI, "good", url); err != nil {
		t.Fatal(err)
	}
	gpt, good, mute := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: id, Model: "calls"}, llm.Target{Provider: id, Model: "speaks"}
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{gpt, mute}); kind(err) != llm.KindNoTools {
		t.Errorf("one that calls no tools: %v", err)
	}
	if err := s.SetList(ctx, nil, models.Chat, []llm.Target{gpt, good}); err != nil {
		t.Fatal(err)
	}
	tried := o.asked.Load()
	for _, agent := range []*uuid.UUID{nil, &ada} {
		if err := s.SetList(ctx, agent, models.Chat, []llm.Target{good, gpt}); err != nil || o.asked.Load() != tried {
			t.Errorf("tried %d times, before %d (%v)", o.asked.Load(), tried, err)
		}
	}
	if got, err := s.Line(ctx, ada, models.Chat); err != nil || !reflect.DeepEqual(got, []llm.Target{{Provider: id, Model: "calls", Context: 128_000}, gpt}) {
		t.Errorf("asks %+v %v", got, err)
	}
}

// It belongs to the place in the list, and stays with it.
func TestTheEffortOfAModelInAList(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s, ada, bea := service(t, pool), somebody(t, pool), somebody(t, pool)
	for _, id := range []string{llm.ProviderOpenAI, llm.ProviderAnthropic} {
		if err := s.Connect(ctx, id, "good", url); err != nil {
			t.Fatal(err)
		}
	}
	gpt, claude := llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}
	with := func(t llm.Target, effort string) llm.Target { t.Effort = effort; return t }
	expect := func(when string, id uuid.UUID, want ...llm.Target) {
		t.Helper()
		if got, err := s.Line(ctx, id, models.Chat); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v", when, got, err)
		}
	}
	set := func(agent *uuid.UUID, list []llm.Target, keeps ...llm.Target) {
		t.Helper()
		if err := s.SetList(ctx, agent, models.Chat, list, keeps...); err != nil {
			t.Fatal(err)
		}
	}
	set(nil, []llm.Target{with(gpt, "high")})
	set(nil, []llm.Target{claude, gpt}, claude, gpt)
	expect("one is added before it", ada, claude, with(gpt, "high"))
	set(&ada, []llm.Target{gpt, with(claude, "low")}, gpt)
	expect("her own begins with the default", ada, with(gpt, "high"), with(claude, "low"))
	set(&ada, []llm.Target{with(claude, "low"), with(gpt, "max")})
	expect("it has another in her own", ada, with(claude, "low"), with(gpt, "max"))
	expect("which is nothing to the others", bea, claude, with(gpt, "high"))
	set(nil, []llm.Target{claude, gpt})
	expect("it is taken back", bea, claude, gpt)

	set(nil, []llm.Target{claude, with(gpt, "high")})
	if err := models.PutFirst(ctx, pool, bea, &gpt); err != nil {
		t.Fatal(err)
	}
	expect("she begins with one of the default", bea, with(gpt, "high"))

	for usage, of := range map[string]llm.Target{models.Hearing: {Provider: llm.ProviderOpenAI, Model: "gpt-transcribe", Effort: "low"}, models.Search: with(gpt, "ultra")} {
		if err := s.SetList(ctx, nil, usage, []llm.Target{of}); !errors.Is(err, models.ErrEffort) {
			t.Errorf("%s with %s: %v", usage, of.Effort, err)
		}
	}
}
