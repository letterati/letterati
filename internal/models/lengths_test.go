package models_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/testpg"
)

func TestHowMuchAModelTakes(t *testing.T) {
	t.Parallel()
	ctx, s, o := t.Context(), service(t, testpg.Pool(t)), newOllama(t, "")
	close(o.loaded)
	id, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "Rack", BaseURL: o.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	lists := func(length string) {
		list := fmt.Sprintf(`{"data":[{"id":"calls","context_length":%s},{"id":"other","context_length":128000}]}`, length)
		o.list.Store(&list)
	}
	choose := func() error { // as if it were new to the list each time
		t1 := llm.Target{Provider: id, Model: "calls"}
		if err := s.Try(ctx, t1); err != nil {
			return err
		}
		return s.SetList(ctx, nil, models.Chat, []llm.Target{t1})
	}
	expect := func(when string, listed, said, used int) {
		t.Helper()
		got, err := s.Lengths(ctx)
		if want := (models.Length{Provider: id, Model: "calls", Listed: listed, Said: said}); err != nil || len(got) != 1 || got[0] != want {
			t.Errorf("%s: known are %+v %v", when, got, err)
		}
		if target, err := s.Line(ctx, uuid.New(), models.Chat); err != nil || !slices.Equal(target, []llm.Target{{Provider: id, Model: "calls", Context: used}}) {
			t.Errorf("%s: %+v %v", when, target, err)
		}
	}

	// What the list says is written down with the choice.
	lists("128000")
	if err := choose(); err != nil {
		t.Fatal(err)
	}
	expect("as listed", 128_000, 0, 128_000)

	// With a long one the model is used as if nothing were known, unless the user
	// says it too.
	lists("133331")
	if err := choose(); err != nil {
		t.Fatal(err)
	}
	expect("not quite that long", 133_331, 0, 133_331)
	lists("133332")
	if err := choose(); err != nil {
		t.Fatal(err)
	}
	expect("just that long", 133_332, 0, 0)
	lists("1000000")
	if err := choose(); err != nil {
		t.Fatal(err)
	}
	expect("a million listed", 1_000_000, 0, 0)
	if err := s.SetLength(ctx, id, "calls", 1_000_000); err != nil {
		t.Fatal(err)
	}
	expect("a million said", 1_000_000, 1_000_000, 1_000_000)

	// A list that cannot be read changes nothing, and refuses nothing.
	broken := "<html>"
	o.list.Store(&broken)
	if err := choose(); err != nil {
		t.Fatal(err)
	}
	expect("no list", 1_000_000, 1_000_000, 1_000_000)

	// Too little is refused, unless the user knows better; and then their word
	// cannot be taken back.
	lists("8192")
	if err := choose(); err != nil {
		t.Fatal(err)
	}
	expect("the user knows better", 8_192, 1_000_000, 1_000_000)
	if err := s.SetLength(ctx, id, "calls", 0); kind(err) != llm.KindTooSmall {
		t.Errorf("back to too little: %v", err)
	}
	expect("still", 8_192, 1_000_000, 1_000_000)

	lists("null")
	if err := choose(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLength(ctx, id, "calls", 0); err != nil {
		t.Fatal(err)
	}
	expect("taken back, and not listed", 0, 0, 0)
	asked := o.asked.Load()
	lists("8192")
	if e, _ := errors.AsType[*llm.Error](choose()); e == nil || e.Kind != llm.KindTooSmall || e.Name != "Rack" {
		t.Errorf("chosen, though it takes too little: %v", e)
	}
	if n := o.asked.Load(); n != asked {
		t.Errorf("it was tried all the same, %d times", n-asked)
	}
	expect("refused", 0, 0, 0)

	for name, c := range map[string]struct {
		provider, model string
		said            int
		want            error
	}{
		"too little":            {id, "calls", models.SmallestContext - 1, models.ErrLength},
		"less than nothing":     {id, "calls", -1, models.ErrLength},
		"more than there is":    {id, "calls", 100_000_001, models.ErrLength},
		"no model":              {id, "", 128_000, models.ErrUnknown},
		"another's":             {llm.ProviderOpenAI, "m-1", 128_000, models.ErrUnknown},
		"what is not there":     {llm.NewCompatible(llm.APIOpenAI), "calls", 128_000, nil},
		"taken back, of nobody": {llm.NewCompatible(llm.APIOpenAI), "calls", 0, nil},
	} {
		if err := s.SetLength(ctx, c.provider, c.model, c.said); c.want != nil && !errors.Is(err, c.want) || c.want == nil && kind(err) != llm.KindNotConnected {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.Disconnect(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Lengths(ctx); err != nil || len(got) != 0 {
		t.Errorf("without the provider: %+v %v", got, err)
	}
}

// An agent's own model, and the one that goes with a first letter, which is only
// tried here and chosen elsewhere.
func TestTheLengthOfAModelOfItsOwn(t *testing.T) {
	t.Parallel()
	pool := testpg.Pool(t)
	ctx, s, o, agent := t.Context(), service(t, pool), newOllama(t, ""), uuid.New()
	close(o.loaded)
	list := `[{"id":"calls","max_model_len":130000}]`
	o.list.Store(&list)
	id, err := s.ConnectCompatible(ctx, models.Compatible{API: llm.APIOpenAI, Name: "Rack", BaseURL: o.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `WITH p AS (INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', 'Ferney', now())),
		c AS (INSERT INTO conversations (id, created_at) VALUES ($1, now()))
		INSERT INTO agents (person_id, main_conversation_id, about, user_name, language) VALUES ($1, $1, '', '', 'en')`, agent); err != nil {
		t.Fatal(err)
	}
	own := llm.Target{Provider: id, Model: "calls"}
	for name, choose := range map[string]func() error{
		"its own": func() error { return s.SetList(ctx, &agent, models.Chat, []llm.Target{own}) },
		"with a first letter": func() error {
			if err := s.Tried(ctx, own); err != nil {
				return err
			}
			return models.PutFirst(ctx, pool, agent, &own)
		},
	} {
		if err := choose(); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Line(ctx, agent, models.Chat); err != nil || len(got) != 1 || got[0].Context != 130_000 {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		// Changing the provider has the next one tried again.
		if _, err := pool.Exec(ctx, "DELETE FROM provider_models"); err != nil {
			t.Fatal(err)
		}
		if err := s.Follow(ctx, agent, models.Chat); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ConnectCompatible(ctx, models.Compatible{ID: id, Name: "Rack", BaseURL: o.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
	}
}
