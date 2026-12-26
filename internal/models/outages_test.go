package models_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/vault"
)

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

	o.Worked(gpt)
	hard := gpt
	hard.Effort = "max"
	fails(hard, llm.KindEffort, 0)
	lasts("it does not take the effort", hard, time.Minute)
	lasts("and can be asked without", gpt, 0)
	if list := o.List(); len(list) != 1 || list[0].Effort != "max" {
		t.Errorf("told of %+v", list)
	}
	o.Worked(hard)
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
		"choosing":             {func() error { return s.SetList(ctx, nil, models.Chat, []llm.Target{gpt}) }, true},
		"choosing its own":     {func() error { return s.SetList(ctx, &ada, models.Chat, []llm.Target{gpt}) }, true},
		"with a letter":        {func() error { return s.Tried(ctx, gpt) }, true},
		"another order": {func() error {
			err := s.SetList(ctx, nil, models.Chat, []llm.Target{gpt, mini})
			s.Outages.Failed(gpt, &llm.Error{Kind: llm.KindAuth, Provider: gpt.Provider})
			return errors.Join(err, s.SetList(ctx, nil, models.Chat, []llm.Target{mini, gpt}))
		}, false},
	} {
		if err := errors.Join(s.SetList(ctx, nil, models.Chat, []llm.Target{mini}), s.Follow(ctx, ada, models.Chat)); err != nil {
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
