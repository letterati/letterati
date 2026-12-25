package models

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// Hearing is the use of turning the user's recordings into words. It is one for the
// whole installation, and no agent has one of its own, so it is not among Usages.
const Hearing = "hearing"

// ErrDeaf means that a model turns no recordings into words.
var ErrDeaf = errors.New("this model does not transcribe")

// HearingTarget is the model that does: the one the user chose, or, if they never
// did, the first of llm.Transcribers that is connected. Its Provider is empty when
// there is none, or the user wants none. One that was chosen and is not connected
// any more gives way to no other: nobody chose that the recordings go there.
func (s *Service) HearingTarget(ctx context.Context) (llm.Target, error) {
	connected, err := s.Providers(ctx)
	if err != nil {
		return llm.Target{}, err
	}
	there := func(t llm.Target) bool {
		return slices.ContainsFunc(connected, func(p Provider) bool { return p.ID == t.Provider && !p.Lost })
	}
	r, err := dbq.New(s.pool).GetHearing(ctx)
	if err == nil {
		if t := (llm.Target{Provider: r.Provider, Model: r.Model}); there(t) {
			return t, nil
		}
		return llm.Target{}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return llm.Target{}, fmt.Errorf("read what transcribes: %w", err)
	}
	if i := slices.IndexFunc(llm.Transcribers, there); i >= 0 {
		return llm.Transcribers[i], nil
	}
	return llm.Target{}, nil
}

// SetHearing chooses it, or with an empty target that nothing does. A compatible
// provider's is tried first.
func (s *Service) SetHearing(ctx context.Context, t llm.Target) error {
	if t != (llm.Target{}) {
		if !t.Transcribes() {
			return ErrDeaf
		}
		access, err := s.Access(ctx, t.Provider)
		if err != nil {
			return err
		}
		if llm.IsCompatible(t.Provider) {
			if err := s.client.TryTranscribing(ctx, t); err != nil {
				if e, ok := errors.AsType[*llm.Error](err); ok {
					e.Name = access.Name
				}
				return err
			}
		}
	}
	if err := dbq.New(s.pool).PutHearing(ctx, dbq.PutHearingParams{Provider: t.Provider, Model: t.Model}); err != nil {
		return fmt.Errorf("choose what transcribes: %w", err)
	}
	return nil
}
