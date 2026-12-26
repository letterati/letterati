package models

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// MaxBackups is how many backups there may be in a list.
const MaxBackups = 5

// ErrBackups means that a list of backups is too long, or has a model twice.
var ErrBackups = fmt.Errorf("there may be up to %d backups, each of them once", MaxBackups)

// Backups are the lists of backup models, each in the order in which they are asked.
type Backups struct {
	Common []llm.Target
	// Own are those of the agents that have a list of their own. One that is empty may
	// be missing here: agents.Agent says who has one.
	Own map[uuid.UUID][]llm.Target
}

// Backups returns all lists.
func (s *Service) Backups(ctx context.Context) (Backups, error) {
	rows, err := dbq.New(s.pool).ListBackups(ctx)
	if err != nil {
		return Backups{}, fmt.Errorf("list the backups: %w", err)
	}
	out := Backups{Own: map[uuid.UUID][]llm.Target{}}
	for _, r := range rows {
		t := llm.Target{Provider: r.Provider, Model: r.Model}
		if r.AgentID == nil {
			out.Common = append(out.Common, t)
		} else {
			out.Own[*r.AgentID] = append(out.Own[*r.AgentID], t)
		}
	}
	return out, nil
}

// Line is every model that an agent may talk with, for Chat or Outside, in the order
// in which they are asked: its own or the default, and then the backups. The first has no Provider when
// none is chosen. Nobody else is ever asked: what is said to an agent goes to these
// providers, and only the user decides on that.
func (s *Service) Line(ctx context.Context, agent uuid.UUID, usage string) ([]llm.Target, error) {
	main, err := s.talks(ctx, agent, usage)
	if err != nil {
		return nil, err
	}
	rows, err := dbq.New(s.pool).BackupsOf(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the backups of agent %s: %w", agent, err)
	}
	line := []llm.Target{main}
	for _, r := range rows {
		if !(llm.Target{Provider: r.Provider, Model: r.Model}).Same(main) {
			line = append(line, llm.Target{Provider: r.Provider, Model: r.Model, Context: Length{Listed: int(r.Listed), Said: int(r.Said)}.context()})
		}
	}
	return line, nil
}

// SetBackups replaces the list of all agents, or with agent that one's own. A model
// that was not in it is tried first where its provider is a compatible one.
func (s *Service) SetBackups(ctx context.Context, agent *uuid.UUID, list []llm.Target) error {
	if len(list) > MaxBackups {
		return ErrBackups
	}
	for i, t := range list {
		if t.Provider == "" || t.Model == "" {
			return ErrUnknown
		}
		if slices.ContainsFunc(list[:i], t.Same) {
			return ErrBackups
		}
	}
	all, err := s.Backups(ctx)
	if err != nil {
		return err
	}
	had := all.Common
	if agent != nil {
		had = append(had, all.Own[*agent]...) // it may begin with those of all
	}
	for _, t := range list {
		if !slices.ContainsFunc(had, t.Same) {
			if err := s.Try(ctx, t); err != nil {
				return err
			}
		}
	}
	return s.putBackups(ctx, agent, true, list)
}

// ShareBackups gives an agent the list of all again.
func (s *Service) ShareBackups(ctx context.Context, agent uuid.UUID) error {
	return s.putBackups(ctx, &agent, false, nil)
}

func (s *Service) putBackups(ctx context.Context, agent *uuid.UUID, own bool, list []llm.Target) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Two pages may set a list at once, and one of them is the last.
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if agent != nil {
			if n, err := q.SetOwnBackups(ctx, dbq.SetOwnBackupsParams{PersonID: *agent, Own: own}); err != nil {
				return err
			} else if n == 0 {
				return ErrUnknown
			}
		}
		if err := q.ClearBackups(ctx, agent); err != nil {
			return err
		}
		for i, t := range list {
			err := q.AddBackup(ctx, dbq.AddBackupParams{AgentID: agent, Place: int32(i), Provider: t.Provider, Model: t.Model}) //nolint:gosec // at most MaxBackups
			if err := chosen(t.Provider, err); err != nil {
				return err
			}
		}
		return nil
	})
	if _, refused := errors.AsType[*llm.Error](err); err != nil && !refused && !errors.Is(err, ErrUnknown) {
		return fmt.Errorf("set the backups: %w", err)
	}
	return err
}
