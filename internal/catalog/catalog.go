// Package catalog knows which efforts models take where their provider does not say so, which
// is so with OpenAI, Gemini and nearly every server that speaks one of their APIs. It goes by
// models.dev, a public list of the models of many providers that is kept up by hand.
//
// The whole list is read once a day, whichever models are in use, and nothing is said of
// those: a model is looked up in what was read.
package catalog

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

const (
	// every is how long what was read counts as today's.
	every = 24 * time.Hour
	// again is how long it waits once the list could not be read.
	again = time.Hour
	// timeout bounds reading it, and maxSize how much is read: it has 8 MB, and grows.
	timeout = 2 * time.Minute
	maxSize = 64 << 20
)

// Options are what a Catalog needs.
type Options struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
	// URL is where the list is. Empty reads none, and what was read before no longer counts.
	URL string
}

// Catalog is what the list said when it was last read.
type Catalog struct {
	Options

	mu      sync.Mutex
	efforts map[string][]string
}

// New returns one that knows nothing until it runs.
func New(o Options) *Catalog { return &Catalog{Options: o} }

// Efforts are the levels that a model takes by the list, the least first, and whether that
// says so. There are none where it takes none.
func (c *Catalog) Efforts(model string) (levels []string, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	levels, known = c.efforts[nameOf(model)]
	return levels, known
}

// Run keeps it as of today until ctx ends. What was read last counts from the start and for
// as long as the list cannot be read.
func (c *Catalog) Run(ctx context.Context) {
	if c.URL == "" {
		return
	}
	wait := c.recall(ctx)
	for clock.Sleep(ctx, c.Clock, wait) == nil {
		wait = every
		if err := c.read(ctx); err != nil && ctx.Err() == nil {
			c.Log.Warn("the public list of models could not be read; what it said before counts", "err", err)
			wait = again
		}
	}
}

// recall takes up what was read last, and says how long that is as of today.
func (c *Catalog) recall(ctx context.Context) time.Duration {
	last, err := dbq.New(c.Pool).ModelCatalog(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0
	}
	var efforts map[string][]string
	if err == nil {
		err = json.Unmarshal(last.Efforts, &efforts)
	}
	if err != nil {
		c.Log.Error("what the public list of models said last is not to be had", "err", err)
		return 0
	}
	c.keep(efforts)
	return max(0, every-c.Clock.Now().Sub(last.ReadAt))
}

func (c *Catalog) read(ctx context.Context) error {
	efforts, err := c.fetch(ctx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(efforts)
	if err != nil {
		return err
	}
	c.keep(efforts)
	if err := dbq.New(c.Pool).KeepModelCatalog(ctx, dbq.KeepModelCatalogParams{ReadAt: c.Clock.Now(), Efforts: b}); err != nil {
		return fmt.Errorf("keep what the public list of models says: %w", err)
	}
	return nil
}

func (c *Catalog) keep(efforts map[string][]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.efforts = efforts
}

func (c *Catalog) fetch(ctx context.Context) (map[string][]string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("it answered %s", resp.Status)
	}
	var list map[string]provider
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSize)).Decode(&list); err != nil {
		return nil, fmt.Errorf("it is not as expected: %w", err)
	}
	efforts := effortsIn(list)
	if len(efforts) == 0 {
		// Something else is there now, or it has another form.
		return nil, errors.New("no model in it has an effort")
	}
	return efforts, nil
}

// provider is one in the list, with the models that it serves by what it calls them.
type provider struct {
	Models map[string]model `json:"models"`
}

type model struct {
	// Canonical is the model's maker and its name there, as in "openai/gpt-6-luna".
	Canonical string `json:"canonical_model_id"`
	Tools     bool   `json:"tool_call"`
	Reasons   bool   `json:"reasoning"`
	// Options are the ways to say how hard it thinks: {"type": "effort", "values": ["low"]},
	// {"type": "toggle"}, or {"type": "budget_tokens"}, which is no effort.
	Options []struct {
		Type   string   `json:"type"`
		Values []string `json:"values"`
	} `json:"reasoning_options"`
}

// takes are the levels that it says the model takes, the least first, and whether it says any
// of it: for many that think, whoever wrote it down did not know how to have them do so.
func (m model) takes() (levels []string, said bool) {
	if !m.Reasons {
		return []string{}, true
	}
	var named []string
	for _, o := range m.Options {
		switch o.Type {
		case "effort":
			named = append(named, o.Values...)
		case "toggle":
			named = append(named, "none")
		}
	}
	return llm.InOrder(named), len(m.Options) > 0
}

// effortsIn are the levels of all models in the list that an agent can run on, by their names.
// One model is there many times, once for each provider that serves it, and not all say the
// same. What its maker says counts, and where the maker is no provider there, what most say.
func effortsIn(list map[string]provider) map[string][]string {
	type said struct {
		levels []string
		makers bool
		times  int
	}
	all := map[string][]said{}
	for id, p := range list {
		for called, m := range p.Models {
			levels, is := m.takes()
			if !m.Tools || !is {
				continue
			}
			maker, _, _ := strings.Cut(m.Canonical, "/")
			one := said{levels: levels, makers: maker == id, times: 1}
			name := nameOf(called)
			if i := slices.IndexFunc(all[name], func(s said) bool { return s.makers == one.makers && slices.Equal(s.levels, levels) }); i >= 0 {
				all[name][i].times++
			} else {
				all[name] = append(all[name], one)
			}
		}
	}
	out := make(map[string][]string, len(all))
	for name, ways := range all {
		out[name] = slices.MaxFunc(ways, func(a, b said) int {
			if a.makers != b.makers {
				if a.makers {
					return 1
				}
				return -1
			}
			// Of as many it is the one with more levels: one that is refused is told of, and
			// one that is not offered is missed in silence.
			return cmp.Or(cmp.Compare(a.times, b.times), cmp.Compare(len(a.levels), len(b.levels)), slices.Compare(a.levels, b.levels))
		}).levels
	}
	return out
}

// nameOf is a model's name without what stands before it in the ids of those who serve the
// models of others, as in "moonshotai/kimi-k3.2-flash".
func nameOf(id string) string { return strings.ToLower(id[strings.LastIndex(id, "/")+1:]) }
