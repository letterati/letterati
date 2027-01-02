package models_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/testpg"
)

// What an agent has arranged lies over the list that the user decides on, whatever becomes of
// that: it never brings a model back, keeps none out, and is nothing to anybody else.
func TestAnArrangement(t *testing.T) {
	t.Parallel()
	ctx, pool := t.Context(), testpg.Pool(t)
	offers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		all := []string{}
		for _, id := range strings.Split("abcdefgh", "") {
			all = append(all, `{"id":"`+id+`","context_length":200000,"max_input_tokens":200000}`)
		}
		_, _ = io.WriteString(w, `{"data":[`+strings.Join(all, ",")+`]}`)
	}))
	t.Cleanup(offers.Close)
	s, ada, bea := service(t, pool), somebody(t, pool), somebody(t, pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Connect(ctx, llm.ProviderOpenAI, "good", offers.URL))
	// list reads b:high as the model b with that effort.
	list := func(text string) (out []llm.Target) {
		for _, one := range strings.Fields(text) {
			model, effort, _ := strings.Cut(one, ":")
			out = append(out, llm.Target{Provider: llm.ProviderOpenAI, Model: model, Effort: effort})
		}
		return out
	}
	is := func(when string, agent uuid.UUID, usage, want string) {
		t.Helper()
		if got, err := s.Line(ctx, agent, usage); err != nil || !slices.Equal(got, list(want)) {
			t.Errorf("%s: %v %v, not %s", when, got, err, want)
		}
	}
	// arranges is what the agent does itself.
	arranges := func(text string) error {
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return models.Arrange(ctx, tx, ada, list(text), true, time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC))
		})
	}

	must(s.SetList(ctx, nil, models.Chat, list("a b:low c d e f g")))
	must(arranges("c a b:high d e f g"))
	is("arranged", ada, models.Chat, "c a b:high d e f g")
	is("in private chats", ada, models.Outside, "c a b:high d e f g")
	is("in the background", ada, models.Background, "a b:low c d e f g")
	is("somebody else", bea, models.Chat, "a b:low c d e f g")
	for _, text := range []string{"c a b:high", "c a b d e f h", "a a b c d e f"} {
		if err := arranges(text); !errors.Is(err, models.ErrOthers) {
			t.Errorf("%s: %v", text, err)
		}
	}
	if err := arranges("a b:most c d e f g"); !errors.Is(err, models.ErrEffort) {
		t.Errorf("no such effort: %v", err)
	}

	must(s.SetList(ctx, nil, models.Chat, list("a:low h b:low c")))
	is("one more, before b, and others gone", ada, models.Chat, "c a:low h b:high")

	// A list of its own begins with what it had. One that is only added to keeps the order.
	must(s.SetList(ctx, &ada, models.Chat, list("d c a:low h b:high"), list("c a h b")...))
	is("one of its own", ada, models.Chat, "d c a:low h b:high")
	must(arranges("b:high d c a:low h"))
	must(s.SetList(ctx, &ada, models.Chat, list("b:high d c a:low"), list("b d c a")...))
	is("without one", ada, models.Chat, "b:high d c a:low")
	must(s.SetList(ctx, &ada, models.Chat, list("c b d a")))
	is("as the user puts it", ada, models.Chat, "c b d a")

	// The user may have a model be in all lists, or in none.
	must(s.SetList(ctx, &ada, models.Search, list("b")))
	must(s.SetList(ctx, &bea, models.Chat, list("e")))
	must(s.SetEverywhere(ctx, models.Chat, list("g")[0], list("a g b c")))
	is("everywhere", ada, models.Chat, "c g b d a")
	is("everywhere, where it has no neighbour", bea, models.Chat, "e g")
	must(s.SetEverywhere(ctx, models.Chat, list("g")[0], list("a e b c")))
	is("nowhere", ada, models.Chat, "c b d a")
	must(s.SetEverywhere(ctx, models.Chat, list("e")[0], list("a b c")))
	is("without any of its own", bea, models.Chat, "a b c")
	all, err := s.Lists(ctx)
	if _, own := all.Own[bea][models.Chat]; err != nil || own || !slices.Equal(all.Own[ada][models.Search], list("b")) {
		t.Errorf("lists of their own: %v %v", all.Own, err)
	}
	if got, chosen, err := s.Searchers(ctx, bea); err != nil || chosen || !slices.Equal(got, list("a")) {
		t.Errorf("who searches: %v %v %v", got, chosen, err)
	}
}

// A model that cannot search does not keep the next one from it.
func TestTheFirstThatCanSearches(t *testing.T) {
	t.Parallel()
	ctx, pool, url := t.Context(), testpg.Pool(t), provider(t)
	s, ada := service(t, pool), somebody(t, pool)
	claude, gpt := llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}, llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}
	for _, err := range []error{s.Connect(ctx, claude.Provider, "good", url), s.Connect(ctx, gpt.Provider, "good", url), s.SetList(ctx, nil, models.Chat, []llm.Target{claude, gpt})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got, chosen, err := s.Searchers(ctx, ada); err != nil || chosen || !slices.Equal(got, []llm.Target{gpt}) {
		t.Errorf("%v %v %v", got, chosen, err)
	}
}

// What is known of a model by its name counts only where its provider's list does not say, and
// without what the provider's API has no way to ask for.
func TestWhichEffortsAreOffered(t *testing.T) {
	t.Parallel()
	ctx, pool := t.Context(), testpg.Pool(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[
			{"id":"told","max_input_tokens":200000,"capabilities":{"effort":{"low":{"supported":true}}}},
			{"id":"untold","max_input_tokens":200000},
			{"id":"strange","max_input_tokens":200000}]}`)
	}))
	t.Cleanup(srv.Close)
	s := service(t, pool)
	if err := s.Connect(ctx, llm.ProviderAnthropic, "good", srv.URL); err != nil {
		t.Fatal(err)
	}
	usual := "low medium high xhigh max"
	is := func(provider, model, want string) {
		t.Helper()
		if got := strings.Join(s.Efforts(ctx, llm.Target{Provider: provider, Model: model}), " "); got != want {
			t.Errorf("%s of %s is offered %q, not %q", model, provider, got, want)
		}
	}
	is(llm.ProviderAnthropic, "untold", usual)

	// It comes to be known after the list was read.
	s.Known = func(model string) ([]string, bool) { return []string{"none", "high"}, model != "strange" }
	is(llm.ProviderAnthropic, "untold", "high")
	is(llm.ProviderAnthropic, "told", "low")
	is(llm.ProviderAnthropic, "strange", usual)
	is(llm.ProviderAnthropic, "unlisted", "high")
	is(llm.ProviderOpenAI, "unlisted", "none high") // it is not connected, so there is no list
	is(llm.ProviderChatGPT, "unlisted", "none low medium high")

	offered, err := s.Models(ctx, llm.ProviderAnthropic)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range offered {
		is(llm.ProviderAnthropic, m.ID, strings.Join(m.Efforts, " "))
	}
}
