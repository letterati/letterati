package models

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// The uses there are.
const (
	// Chat is talking with the owner. Its list is never empty once there was a model.
	Chat = "chat"
	// Search is searching the web for an agent. Without any model of its own the one
	// that the agent talks with does it, if it can.
	Search = "search"
	// Hearing is turning the user's recordings into words. It is one for the whole
	// installation, and no agent has a list of its own for it.
	Hearing = "hearing"
)

// MaxModels is how many models a list may have.
const MaxModels = 6

var (
	// ErrList means that a list is too long, has a model twice, or lacks one where
	// there has to be one.
	ErrList = fmt.Errorf("a list has up to %d models, each of them once, and at least one to talk with", MaxModels)
	// ErrNoSearch means that a model cannot search the web.
	ErrNoSearch = errors.New("this model cannot search the web")
	// ErrDeaf means that a model turns no recordings into words.
	ErrDeaf = errors.New("this model does not transcribe")
)

// Lists are the models of each use, in the order in which they are taken. A use that
// is missing has no list, and one with an empty list has one.
type Lists struct {
	Default map[string][]llm.Target
	// Own are those of the agents that have any of their own.
	Own map[uuid.UUID]map[string][]llm.Target
}

// Lists returns all of them.
func (s *Service) Lists(ctx context.Context) (Lists, error) {
	rows, err := dbq.New(s.pool).ListModels(ctx)
	if err != nil {
		return Lists{}, fmt.Errorf("list the models: %w", err)
	}
	out := Lists{Default: map[string][]llm.Target{}, Own: map[uuid.UUID]map[string][]llm.Target{}}
	for _, r := range rows {
		of := out.Default
		if r.AgentID != nil {
			if of = out.Own[*r.AgentID]; of == nil {
				of = map[string][]llm.Target{}
				out.Own[*r.AgentID] = of
			}
		}
		if of[r.Usage] == nil {
			of[r.Usage] = []llm.Target{}
		}
		if r.Provider != nil {
			of[r.Usage] = append(of[r.Usage], llm.Target{Provider: *r.Provider, Model: *r.Model})
		}
	}
	return out, nil
}

// Line is every model that an agent may talk with, in the order in which they are
// asked. It is empty when none is chosen. Nobody else is ever asked: what is said to an
// agent goes to these providers, and only the user decides on that.
func (s *Service) Line(ctx context.Context, agent uuid.UUID) ([]llm.Target, error) {
	line, _, err := s.list(ctx, agent, Chat)
	return line, err
}

// Searchers are the models that an agent may have search the web, the one that does it
// by default first. Where its list is empty it is the first one that the agent talks
// with, if that can. chosen tells the two apart.
func (s *Service) Searchers(ctx context.Context, agent uuid.UUID) (list []llm.Target, chosen bool, err error) {
	if list, _, err = s.list(ctx, agent, Search); err != nil || len(list) > 0 {
		return list, true, err
	}
	line, err := s.Line(ctx, agent)
	if err != nil || len(line) == 0 || !line[0].Searches() {
		return nil, false, err
	}
	return line[:1], false, nil
}

// Transcribers are the models that turn recordings into words, in the order in which
// they are asked: those the user chose, which may be none, or, if they never did, the
// first of llm.Transcribers that is connected. A recording goes to nobody else.
func (s *Service) Transcribers(ctx context.Context) ([]llm.Target, error) {
	list, made, err := s.list(ctx, uuid.Nil, Hearing)
	if err != nil || made {
		return list, err
	}
	connected, err := s.Providers(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range llm.Transcribers {
		if slices.ContainsFunc(connected, func(p Provider) bool { return p.ID == t.Provider }) {
			return []llm.Target{t}, nil
		}
	}
	return nil, nil
}

// list is an agent's own for a use, or else the default. made says that there is one,
// which may be empty.
func (s *Service) list(ctx context.Context, agent uuid.UUID, usage string) (list []llm.Target, made bool, err error) {
	rows, err := dbq.New(s.pool).ModelsOf(ctx, dbq.ModelsOfParams{Usage: usage, AgentID: &agent})
	if err != nil {
		return nil, false, fmt.Errorf("read the models for %s of agent %s: %w", usage, agent, err)
	}
	for _, r := range rows {
		if r.Provider != nil {
			list = append(list, llm.Target{Provider: *r.Provider, Model: *r.Model, Context: Length{Listed: int(r.Listed), Said: int(r.Said)}.context()})
		}
	}
	return list, len(rows) > 0, nil
}

// SetList replaces the default list for a use, or with agent that one's own. All their
// providers have to be connected. A model that is new to it is tried first where its
// provider is a compatible one, and with any other what kept it from being asked until
// now is forgotten.
func (s *Service) SetList(ctx context.Context, agent *uuid.UUID, usage string, list []llm.Target) error {
	if usage != Chat && usage != Search && usage != Hearing || usage == Hearing && agent != nil {
		return ErrUnknown
	}
	if len(list) > MaxModels || usage == Chat && len(list) == 0 {
		return ErrList
	}
	for i, t := range list {
		switch {
		case t.Provider == "" || t.Model == "":
			return ErrUnknown
		case slices.ContainsFunc(list[:i], t.Same):
			return ErrList
		case usage == Search && !t.Searches():
			return ErrNoSearch
		case usage == Hearing && !t.Transcribes():
			return ErrDeaf
		}
	}
	all, err := s.Lists(ctx)
	if err != nil {
		return err
	}
	had := slices.Clone(all.Default[usage])
	if agent != nil {
		had = append(had, all.Own[*agent][usage]...) // it may begin with the default
	}
	for _, t := range list {
		if slices.ContainsFunc(had, t.Same) {
			continue
		}
		if usage == Hearing {
			err = s.tryHearing(ctx, t)
		} else {
			err = s.Try(ctx, t)
		}
		if err != nil {
			return err
		}
	}
	return s.change(ctx, func(tx pgx.Tx) error { return put(ctx, tx, agent, usage, list) })
}

// Follow gives an agent the default list for a use again.
func (s *Service) Follow(ctx context.Context, agent uuid.UUID, usage string) error {
	return s.change(ctx, func(tx pgx.Tx) error {
		return dbq.New(tx).ClearModels(ctx, dbq.ClearModelsParams{AgentID: &agent, Usage: usage})
	})
}

// change has one page set lists at a time: when two do at once, the later one's holds.
func (s *Service) change(ctx context.Context, fn func(tx pgx.Tx) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := dbq.New(tx).LockInstallation(ctx); err != nil {
			return err
		}
		return fn(tx)
	})
	if _, refused := errors.AsType[*llm.Error](err); err != nil && !refused && !errors.Is(err, ErrUnknown) {
		return fmt.Errorf("set the models: %w", err)
	}
	return err
}

// PutFirst has an agent talk with one model first, within a transaction that has the
// installation locked, and so without a try. Whoever calls it has seen to that before
// (Tried). The agent gets a list of its own for that: the default one with this model in
// the first place. With nil it has the default list.
func PutFirst(ctx context.Context, db dbq.DBTX, agent uuid.UUID, first *llm.Target) error {
	q := dbq.New(db)
	if err := q.ClearModels(ctx, dbq.ClearModelsParams{AgentID: &agent, Usage: Chat}); err != nil {
		return fmt.Errorf("go back to the default models: %w", err)
	}
	if first == nil {
		return nil
	}
	if first.Model == "" {
		return ErrUnknown
	}
	rows, err := q.ModelsOf(ctx, dbq.ModelsOfParams{Usage: Chat, AgentID: &agent})
	if err != nil {
		return fmt.Errorf("read the default models: %w", err)
	}
	list := []llm.Target{*first}
	for i, r := range rows {
		if t := (llm.Target{Provider: *r.Provider, Model: *r.Model}); i > 0 && !t.Same(*first) {
			list = append(list, t)
		}
	}
	return put(ctx, db, &agent, Chat, list)
}

func put(ctx context.Context, db dbq.DBTX, agent *uuid.UUID, usage string, list []llm.Target) error {
	q := dbq.New(db)
	if err := q.ClearModels(ctx, dbq.ClearModelsParams{AgentID: agent, Usage: usage}); err != nil {
		return fmt.Errorf("clear the models: %w", err)
	}
	if usage != Chat { // it may be empty, and is there all the same
		if err := chosen("", q.AddModel(ctx, dbq.AddModelParams{AgentID: agent, Usage: usage})); err != nil {
			return err
		}
	}
	for i, t := range list {
		err := q.AddModel(ctx, dbq.AddModelParams{AgentID: agent, Usage: usage, Place: int32(i) + 1, Provider: &t.Provider, Model: &t.Model}) //nolint:gosec // at most MaxModels
		if err := chosen(t.Provider, err); err != nil {
			return err
		}
	}
	return nil
}

// chosen says what became of choosing a provider's model.
func chosen(provider string, err error) error {
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "23503" { // foreign_key_violation
		if e.ConstraintName == "model_lists_agent_id_fkey" {
			return ErrUnknown
		}
		return &llm.Error{Kind: llm.KindNotConnected, Provider: provider}
	}
	if err != nil {
		return fmt.Errorf("choose the model: %w", err)
	}
	return nil
}

// tryHearing finds out with a second of silence whether a compatible provider's model
// transcribes.
func (s *Service) tryHearing(ctx context.Context, t llm.Target) error {
	if !llm.IsCompatible(t.Provider) {
		return nil
	}
	access, err := s.Access(ctx, t.Provider)
	if err != nil {
		return err
	}
	err = s.client.TryTranscribing(ctx, t)
	if e, ok := errors.AsType[*llm.Error](err); ok {
		e.Name = access.Name
	}
	return err
}
