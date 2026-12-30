package models

import (
	"context"
	"fmt"
	"slices"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// Confirm keeps that the user said a model takes enough for an agent, whatever its
// provider's list says of that or does not. It holds for all who are to use the model.
func (s *Service) Confirm(ctx context.Context, provider, model string) error {
	if model == "" || llm.OnlySpeaks(provider) {
		return ErrUnknown
	}
	return chosen(provider, dbq.New(s.pool).ConfirmModel(ctx, dbq.ConfirmModelParams{Provider: provider, Model: model}))
}

// takesEnough makes sure that a model takes llm.SmallestContext, by its provider's list or
// by the user's word. A list may be wrong, and many servers have none, so that is for the
// user to decide, and nobody else can.
func (s *Service) takesEnough(ctx context.Context, t llm.Target, access llm.Access) error {
	// Where a vendor itself does not say it, the user is not asked: that all of its models
	// take enough is known, but for OpenAI's old ones.
	own := access.BaseURL == "" && slices.Contains([]string{llm.ProviderChatGPT, llm.ProviderAnthropic, llm.ProviderOpenAI, llm.ProviderGemini}, t.Provider) &&
		(t.Provider != llm.ProviderOpenAI || !llm.BeforeGPT5(t.Model))
	if t.Provider == llm.ProviderChatGPT || own && t.Provider == llm.ProviderOpenAI {
		return nil // and these never do
	}
	confirmed, err := dbq.New(s.pool).IsModelConfirmed(ctx, dbq.IsModelConfirmedParams{Provider: t.Provider, Model: t.Model})
	if err != nil {
		return fmt.Errorf("read whether a model is confirmed: %w", err)
	}
	if confirmed {
		return nil
	}
	list, err := llm.Models(ctx, t.Provider, access)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.log.Warn("no list that says how much a model takes", "provider", t.Provider, "err", err)
	}
	listed := 0
	if i := slices.IndexFunc(list, func(m llm.Model) bool { return m.ID == t.Model }); i >= 0 {
		listed = list[i].Context
	}
	if listed >= llm.SmallestContext || own && listed == 0 {
		return nil
	}
	return &llm.Error{Kind: llm.KindContext, Provider: t.Provider, Name: access.Name, Context: listed}
}
