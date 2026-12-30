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
	// Draw is drawing pictures for an agent. Without any model of its own nobody does.
	Draw = "draw"
	// Outside is talking with people who are not the user, in private chats. Without any
	// model of its own that is done as Chat is.
	Outside = "outside"
	// Background is what Letterati does by itself with a model (internal/jobs). Without any
	// model of its own that is done as Chat is.
	Background = "background"
	// Hearing is turning the user's recordings into words. It is one for the whole
	// installation, and no agent has a list of its own for it.
	Hearing = "hearing"
)

// Uses are all of them, in the order in which the user is shown them.
var Uses = []string{Chat, Outside, Background, Search, Draw, Hearing}

// MaxModels is how many models a list may have.
const MaxModels = 6

var (
	// ErrList means that a list is too long, has a model twice, or lacks one where
	// there has to be one.
	ErrList = fmt.Errorf("a list has up to %d models, each of them once, and at least one to talk with", MaxModels)
	// ErrNoSearch means that a model cannot search the web.
	ErrNoSearch = errors.New("this model cannot search the web")
	// ErrNoDrawing means that no pictures are drawn with a model's provider.
	ErrNoDrawing = errors.New("this model does not draw")
	// ErrDeaf means that a model turns no recordings into words.
	ErrDeaf = errors.New("this model does not transcribe")
	// ErrEffort means that there is no such effort, or that there is none for a use.
	ErrEffort = errors.New("no such effort, or none for this use")
)

// Lists are the models of each use, in the order in which they are taken, connected or
// not. A use that is missing has no list, and one with an empty list has one.
type Lists struct {
	Default map[string][]llm.Target
	// Own are those of the agents that have any of their own.
	Own map[uuid.UUID]map[string][]llm.Target
}

// Lists returns all of them.
func (s *Service) Lists(ctx context.Context) (Lists, error) { return readLists(ctx, s.pool) }

func readLists(ctx context.Context, db dbq.DBTX) (Lists, error) {
	rows, err := dbq.New(db).ListModels(ctx)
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
			of[r.Usage] = append(of[r.Usage], llm.Target{Provider: *r.Provider, Model: *r.Model, Effort: r.Effort})
		}
	}
	return out, nil
}

// before is what an agent's list for a use, or with nil the default one, is changed from:
// one of its own begins with the default.
func (l Lists) before(agent *uuid.UUID, usage string) []llm.Target {
	if agent != nil {
		if own, has := l.Own[*agent][usage]; has {
			return own
		}
	}
	return l.Default[usage]
}

// Line is every model that is asked for an agent, for Chat, Outside or Background, in the
// order in which that is done; with uuid.Nil the default ones. It is empty when none is
// chosen. Nobody else is ever asked: what is said to an agent goes to these providers, and
// only the user decides on that.
//
// Those that are not connected are left out, as if they were not there, since the user
// has disconnected them. When none is connected these are all, and whoever asks one is
// told what is missing.
func (s *Service) Line(ctx context.Context, agent uuid.UUID, usage string) ([]llm.Target, error) {
	l, err := s.list(ctx, agent, usage)
	if err == nil && len(l.all) == 0 && usage != Chat {
		l, err = s.list(ctx, agent, Chat)
	}
	if len(l.connected) == 0 {
		return l.all, err
	}
	return l.connected, err
}

// Searchers are the models that an agent may have search the web, the one that does it
// by default first. Where its list is empty it is the first one that the agent talks
// with, if that can. chosen tells the two apart: when none of those that were chosen is
// connected, nobody searches.
func (s *Service) Searchers(ctx context.Context, agent uuid.UUID) (list []llm.Target, chosen bool, err error) {
	l, err := s.list(ctx, agent, Search)
	if err != nil || len(l.all) > 0 {
		return l.connected, true, err
	}
	line, err := s.Line(ctx, agent, Chat)
	if err != nil || len(line) == 0 || !line[0].Searches() {
		return nil, false, err
	}
	return line[:1], false, nil
}

// Painters are the models that an agent may have draw, the one that does it by default
// first. There are none where none was chosen, or none of those is connected: each picture
// costs money, so nobody draws whom the user did not choose for it.
func (s *Service) Painters(ctx context.Context, agent uuid.UUID) ([]llm.Target, error) {
	l, err := s.list(ctx, agent, Draw)
	return l.connected, err
}

// Transcribers are the models that turn recordings into words, in the order in which
// they are asked: those the user chose and that are connected, which may be none, or, if
// they never chose, the first of llm.Transcribers that is connected. A recording goes to
// nobody else.
func (s *Service) Transcribers(ctx context.Context) ([]llm.Target, error) {
	l, err := s.list(ctx, uuid.Nil, Hearing)
	if err != nil || l.made {
		return l.connected, err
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

// inUse is the list that counts for somebody and a use.
type inUse struct {
	all       []llm.Target
	connected []llm.Target // those whose provider is
	made      bool         // there is a list, which may be empty
}

// list is an agent's own for a use, or else the default.
func (s *Service) list(ctx context.Context, agent uuid.UUID, usage string) (l inUse, err error) {
	rows, err := dbq.New(s.pool).ModelsOf(ctx, dbq.ModelsOfParams{Usage: usage, AgentID: &agent})
	if err != nil {
		return l, fmt.Errorf("read the models for %s of agent %s: %w", usage, agent, err)
	}
	for _, r := range rows {
		if r.Provider == nil {
			continue
		}
		t := llm.Target{Provider: *r.Provider, Model: *r.Model, Effort: r.Effort, Context: Length{Listed: int(r.ListedContextLength), Said: int(r.CustomContextLength)}.context()}
		if l.all = append(l.all, t); r.Connected {
			l.connected = append(l.connected, t)
		}
	}
	l.made = len(rows) > 0
	return l, nil
}

// SetList replaces the default list for a use, or with agent that one's own. What was in
// it stays there, connected or not, and what is new to it has to be connected. That is
// tried first where its provider is a compatible one.
//
// Those that are in keeps as well have the effort they had there, whatever list says:
// whoever only adds or moves one need not know of the others' efforts.
func (s *Service) SetList(ctx context.Context, agent *uuid.UUID, usage string, list []llm.Target, keeps ...llm.Target) error {
	if !slices.Contains(Uses, usage) || usage == Hearing && agent != nil {
		return ErrUnknown
	}
	if len(list) > MaxModels || usage == Chat && len(list) == 0 {
		return ErrList
	}
	for i, t := range list {
		switch {
		case t.Provider == "" || t.Model == "" || llm.OnlySpeaks(t.Provider):
			return ErrUnknown
		case slices.ContainsFunc(list[:i], t.Same):
			return ErrList
		case usage == Search && !t.Searches():
			return ErrNoSearch
		case usage == Draw && !t.Draws():
			return ErrNoDrawing
		case usage == Hearing && !t.Transcribes():
			return ErrDeaf
		case t.Effort != "" && (usage == Hearing || usage == Draw || !llm.IsEffort(t.Effort)):
			return ErrEffort
		}
	}
	all, err := s.Lists(ctx)
	if err != nil {
		return err
	}
	had := all.before(agent, usage)
	for _, t := range list {
		if slices.ContainsFunc(had, t.Same) {
			continue
		}
		switch usage {
		case Hearing:
			err = s.tryHearing(ctx, t)
		case Draw:
			err = s.findPainter(ctx, t)
		default:
			err = s.Try(ctx, t)
		}
		if err != nil {
			return err
		}
	}
	return s.change(ctx, func(tx pgx.Tx) error {
		// To try one may have taken minutes, in which an effort was changed.
		now, err := readLists(ctx, tx)
		if err != nil {
			return err
		}
		list := slices.Clone(list)
		for i, t := range list {
			if slices.ContainsFunc(keeps, t.Same) {
				list[i].Effort = effortOf(t, now.before(agent, usage))
			}
		}
		for _, t := range list {
			// A provider may have been disconnected since the page was drawn. A compatible one
			// does not come back, and nor would the model go away again.
			if !slices.ContainsFunc(had, t.Same) || llm.IsCompatible(t.Provider) {
				if err := connected(ctx, tx, t.Provider); err != nil {
					return err
				}
			}
		}
		return put(ctx, tx, agent, usage, list)
	})
}

// effortOf is the effort that a model has in a list.
func effortOf(t llm.Target, in []llm.Target) string {
	if i := slices.IndexFunc(in, t.Same); i >= 0 {
		return in[i].Effort
	}
	return ""
}

func connected(ctx context.Context, db dbq.DBTX, provider string) error {
	_, err := dbq.New(db).GetProvider(ctx, provider)
	if errors.Is(err, pgx.ErrNoRows) {
		return &llm.Error{Kind: llm.KindNotConnected, Provider: provider}
	}
	return err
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
// (Tried). The agent gets a list of its own for that: this model, and then the default
// ones but for the one it comes in place of, which is the first that is connected. Without
// an effort of its own the model has the one it has by default. With nil the agent has the default list.
func PutFirst(ctx context.Context, db dbq.DBTX, agent uuid.UUID, first *llm.Target) error {
	q := dbq.New(db)
	if err := q.ClearModels(ctx, dbq.ClearModelsParams{AgentID: &agent, Usage: Chat}); err != nil {
		return fmt.Errorf("go back to the default models: %w", err)
	}
	if first == nil {
		return nil
	}
	if first.Model == "" || llm.OnlySpeaks(first.Provider) || first.Effort != "" && !llm.IsEffort(first.Effort) {
		return ErrUnknown
	}
	if err := connected(ctx, db, first.Provider); err != nil {
		return err
	}
	rows, err := q.ModelsOf(ctx, dbq.ModelsOfParams{Usage: Chat, AgentID: &agent})
	if err != nil {
		return fmt.Errorf("read the default models: %w", err)
	}
	list, replaced := []llm.Target{*first}, false
	for _, r := range rows {
		t := llm.Target{Provider: *r.Provider, Model: *r.Model, Effort: r.Effort}
		if first.Effort == "" && t.Same(*first) {
			list[0].Effort = t.Effort
		}
		if !replaced && r.Connected {
			replaced = true
			continue
		}
		if !t.Same(*first) && len(list) < MaxModels {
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
		err := q.AddModel(ctx, dbq.AddModelParams{AgentID: agent, Usage: usage, Place: int32(i) + 1, Provider: &t.Provider, Model: &t.Model, Effort: t.Effort}) //nolint:gosec // at most MaxModels
		if err := chosen(t.Provider, err); err != nil {
			return err
		}
	}
	return nil
}

// chosen says what became of writing down something about a provider's model.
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

// findPainter makes sure that a model is among those that draw. To try it would cost
// money, and its provider's list says it for nothing.
func (s *Service) findPainter(ctx context.Context, t llm.Target) error {
	list, err := s.ModelsThatDraw(ctx, t.Provider)
	if err == nil && !slices.ContainsFunc(list, func(m llm.Model) bool { return m.ID == t.Model }) {
		err = ErrNoDrawing
	}
	return err
}

// ModelsThatDraw lists what a connected provider offers for that.
func (s *Service) ModelsThatDraw(ctx context.Context, provider string) ([]llm.Model, error) {
	access, err := s.Access(ctx, provider)
	if err != nil {
		return nil, err
	}
	return llm.Painters(ctx, provider, access)
}
