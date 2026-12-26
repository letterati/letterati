package models

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// ErrLength means that a model cannot take as much as the user said, or that an
// agent could do nothing with so little.
var ErrLength = fmt.Errorf("a model of a compatible provider takes from %d to %d tokens", SmallestContext, maxContext)

const (
	// SmallestContext is how many tokens a model has to take. The instructions
	// and tools of an agent with Spaces and rooms have about 7,000 and a full memory
	// list in Chinese about 9,000. What is left has to hold a reply, the latest summaries,
	// and enough of a conversation that it can go on for a while before it is
	// summed up again; a test in internal/wake counts it. Models are mostly set to
	// this or to half of it, and with half a full list would not fit.
	SmallestContext = 32_000
	// maxContext is more than any model takes.
	maxContext = 100_000_000
	// plenty is from where on what a list says makes no difference: an agent sums up
	// at three quarters of what its model takes (internal/wake), and with this that
	// is where it does with a model of which nothing is known.
	plenty = llm.SumUpAt / 3 * 4
)

// Length is how many tokens a compatible provider's model takes: as the
// provider's list said when the model was last chosen, and as the user says. Each
// is 0 where it is not known.
type Length struct {
	Provider, Model string
	Listed, Said    int
}

// context is what a Target has of it. A list may say a million, and an agent that
// sums up only at three quarters of that costs the user many times as much at every
// wake. Only their own number has it do so.
func (l Length) context() int {
	if l.Said > 0 || l.Listed >= plenty {
		return l.Said
	}
	return l.Listed
}

// Lengths lists what is known.
func (s *Service) Lengths(ctx context.Context) ([]Length, error) {
	rows, err := dbq.New(s.pool).ListProviderModels(ctx)
	if err != nil {
		return nil, fmt.Errorf("list how much the models take: %w", err)
	}
	out := make([]Length, len(rows))
	for i, r := range rows {
		out[i] = Length{Provider: r.Provider, Model: r.Model, Listed: int(r.ListedContextLength), Said: int(r.CustomContextLength)}
	}
	return out, nil
}

// SetLength keeps how much a model takes by the user's word, for all that use it.
// With 0 the provider's list counts again, unless that says too little for an
// agent.
func (s *Service) SetLength(ctx context.Context, provider, model string, said int) error {
	if !llm.IsCompatible(provider) || model == "" {
		return ErrUnknown
	}
	if said != 0 && (said < SmallestContext || said > maxContext) {
		return ErrLength
	}
	if said == 0 {
		l, err := s.length(ctx, provider, model)
		if err != nil {
			return err
		}
		if tooSmall(l.ListedContextLength) {
			return &llm.Error{Kind: llm.KindTooSmall, Provider: provider}
		}
	}
	return chosen(provider, dbq.New(s.pool).PutCustomContextLength(ctx, dbq.PutCustomContextLengthParams{Provider: provider, Model: model, CustomContextLength: int32(said)})) //nolint:gosec // at most maxContext
}

func (s *Service) length(ctx context.Context, provider, model string) (dbq.ProviderModel, error) {
	l, err := dbq.New(s.pool).GetProviderModel(ctx, dbq.GetProviderModelParams{Provider: provider, Model: model})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return l, fmt.Errorf("read how much a model takes: %w", err)
	}
	return l, nil
}

func tooSmall(listed int32) bool { return listed > 0 && listed < SmallestContext }

// listedLength is what a provider's list says a model takes. It reports false where
// there is no telling now, which is no reason not to choose the model.
func (s *Service) listedLength(ctx context.Context, t llm.Target, access llm.Access) (int32, bool) {
	list, err := llm.Models(ctx, t.Provider, access)
	if err != nil {
		s.log.Warn("no list that says how much a model takes", "provider", t.Provider, "err", err)
		return 0, false
	}
	for _, m := range list {
		if m.ID == t.Model {
			return int32(m.Context), true //nolint:gosec // internal/llm keeps it in 32 bits
		}
	}
	return 0, true
}
