package catalog_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/catalog"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/testpg"
)

// list is in the form of models.dev's.
const list = `{
	"acme": {"id": "acme", "models": {
		"roadrunner": {"canonical_model_id": "acme/roadrunner", "tool_call": true, "reasoning": true, "reasoning_options": [{"type": "toggle"}, {"type": "effort", "values": ["high", "low", "default"]}]},
		"anvil": {"canonical_model_id": "acme/anvil", "tool_call": true, "reasoning": false},
		"deaf": {"canonical_model_id": "acme/deaf", "tool_call": false, "reasoning": true, "reasoning_options": [{"type": "toggle"}]}
	}},
	"relay": {"id": "relay", "models": {
		"Acme/Roadrunner": {"canonical_model_id": "acme/roadrunner", "tool_call": true, "reasoning": true, "reasoning_options": [{"type": "effort", "values": ["low", "medium", "high"]}]},
		"coyote": {"tool_call": true, "reasoning": true, "reasoning_options": [{"type": "budget_tokens", "min": 1024}]},
		"puzzle": {"tool_call": true, "reasoning": true, "reasoning_options": []}
	}},
	"second": {"id": "second", "models": {
		"roadrunner": {"tool_call": true, "reasoning": true, "reasoning_options": [{"type": "effort", "values": ["low", "medium", "high"]}]},
		"x/coyote": {"tool_call": true, "reasoning": true, "reasoning_options": [{"type": "effort", "values": ["max"]}]}
	}},
	"third": {"id": "third", "models": {
		"coyote": {"tool_call": true, "reasoning": true, "reasoning_options": [{"type": "effort", "values": ["max"]}]}
	}}
}`

func TestWhatTheListSaysOutlivesIt(t *testing.T) {
	pool, clk := testpg.Pool(t), clock.NewFake(time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC))
	var asked atomic.Int32
	var gone atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if b, _ := io.ReadAll(r.Body); r.Method != http.MethodGet || r.URL.RequestURI() != "/api.json" || len(b) > 0 {
			t.Errorf("it was told something: %s %s %s", r.Method, r.URL, b)
		}
		if gone.Load() {
			_, _ = io.WriteString(w, `{"moved": {}}`)
			return
		}
		_, _ = io.WriteString(w, list)
	}))
	defer srv.Close()

	// rests waits until the one at work has done what there was to do.
	rests := func() {
		t.Helper()
		for range 1000 {
			if awake, asleep := clk.Work(); awake == 0 && asleep == 1 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("it does not come to rest")
	}
	// run has one at work until the test stops it.
	run := func() (*catalog.Catalog, func()) {
		t.Helper()
		c := catalog.New(catalog.Options{Pool: pool, Clock: clk, Log: slog.New(slog.DiscardHandler), URL: srv.URL + "/api.json"})
		ctx, stop := context.WithCancel(t.Context())
		ctx, end := clock.BeginWork(ctx, clk)
		var at sync.WaitGroup
		at.Go(func() { defer end(); c.Run(ctx) })
		rests()
		return c, func() { stop(); at.Wait() }
	}
	check := func(c *catalog.Catalog) {
		t.Helper()
		for model, want := range map[string][]string{
			"roadrunner":      {"none", "low", "high"}, // as its maker says, and not as most do
			"acme/Roadrunner": {"none", "low", "high"},
			"anvil":           {},
			"coyote":          {"max"}, // as most say
		} {
			if got, known := c.Efforts(model); !known || !reflect.DeepEqual(got, want) {
				t.Errorf("%s takes %q, %v", model, got, known)
			}
		}
		for _, model := range []string{"puzzle", "deaf", "unheard"} {
			if got, known := c.Efforts(model); known {
				t.Errorf("%s is said to take %q", model, got)
			}
		}
	}

	first, stop := run()
	check(first)
	stop()

	// Another one does not ask again on the same day. A day later there is no such list any
	// more: it goes on with what it has, and asks again sooner.
	gone.Store(true)
	second, stop := run()
	defer stop()
	check(second)
	for _, step := range []struct {
		passes time.Duration
		asked  int32
	}{{0, 1}, {24 * time.Hour, 2}, {time.Hour, 3}} {
		clk.Advance(step.passes)
		rests()
		if n := asked.Load(); n != step.asked {
			t.Errorf("after %s it has asked %d times, not %d", step.passes, n, step.asked)
		}
		check(second)
	}
}
