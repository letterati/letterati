package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// Which models there are, only the user decides. In which order an agent talks with them and
// how hard each thinks, the agent may set as well, and the user for it. What was set last is
// kept beside the list and laid over it, so that an agent with the default list goes on
// having that: a model that the user adds there is the agent's, too.

// ErrOthers means that somebody put other models in order than there are in the list.
var ErrOthers = errors.New("the models to put in order are not those of the list")

// Arranged is how the models that an agent talks with stand.
type Arranged struct {
	// Models are all of its list, connected or not, in the order in which they are asked.
	Models []llm.Target
	// Connected are those of them whose provider is.
	Connected []llm.Target
	// At is when somebody put them so, and ByAgent that it was the agent and not the user. It
	// is zero while they stand as in the list.
	At      time.Time
	ByAgent bool
	// Told is false when they stood otherwise when the agent last heard of it, which is only
	// kept once somebody has arranged them.
	Told bool
}

// Version tells how they stand from how they stood.
func (a Arranged) Version() string { return version(a.Models) }

func version(list []llm.Target) string {
	all := make([]string, len(list))
	for i, t := range list {
		all[i] = t.String() + " " + t.Effort
	}
	return strings.Join(all, "\n")
}

// placed is a model as an arrangement has it. Without an effort it has that of the list.
type placed struct {
	Provider string  `json:"provider"`
	Model    string  `json:"model"`
	Effort   *string `json:"effort,omitempty"`
}

// arrangement is what was set beside a list.
type arrangement struct {
	dbq.ModelArrangement
	models []placed
}

func (a arrangement) any() bool { return len(a.models) > 0 }

func read(row dbq.ModelArrangement) (arrangement, error) {
	a := arrangement{ModelArrangement: row}
	if err := json.Unmarshal(row.Models, &a.models); err != nil {
		return a, fmt.Errorf("how agent %s has its models: %w", row.AgentID, err)
	}
	return a, nil
}

// arrangementOf is an agent's, which is empty when nobody ever set anything.
func arrangementOf(ctx context.Context, db dbq.DBTX, agent uuid.UUID) (arrangement, error) {
	row, err := dbq.New(db).GetArrangement(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return arrangement{}, nil
	}
	if err != nil {
		return arrangement{}, fmt.Errorf("read how agent %s has its models: %w", agent, err)
	}
	return read(row)
}

// over lays an arrangement over a list. What the list does not have is passed over, and what
// the arrangement does not know stands where it stands in the list.
func (a arrangement) over(list []llm.Target) []llm.Target {
	out, first := slices.Clone(list), []llm.Target{}
	for _, p := range a.models {
		i := slices.IndexFunc(out, llm.Target{Provider: p.Provider, Model: p.Model}.Same)
		if i < 0 {
			continue
		}
		if p.Effort != nil {
			out[i].Effort = *p.Effort
		}
		first = append(first, out[i])
	}
	if !a.Ordered {
		return out
	}
	return joined(first, out)
}

// joined adds to some models those of a list that they lack, each before the one that is
// behind it in the list. So whoever puts a new model in the place of an old one in the
// default list does so for an agent that has the others in another order as well, and it
// does not become the last that is asked.
func joined(some, list []llm.Target) []llm.Target {
	out := slices.Clone(some)
	for i, t := range slices.Backward(list) {
		if slices.ContainsFunc(out, t.Same) {
			continue
		}
		at := len(out)
		if i+1 < len(list) {
			at = slices.IndexFunc(out, list[i+1].Same)
		}
		out = slices.Insert(out, at, t)
	}
	return out
}

// among are those of a list that are in another, too.
func among(list, other []llm.Target) []llm.Target {
	return slices.DeleteFunc(slices.Clone(list), func(t llm.Target) bool { return !slices.ContainsFunc(other, t.Same) })
}

// arrange keeps how the models of a list are wanted: only what is otherwise than in the list,
// so that everything else goes on following it. Nothing is left where nothing is.
func arrange(ctx context.Context, db dbq.DBTX, agent uuid.UUID, list, wanted []llm.Target, byAgent bool, now time.Time) error {
	ordered, all := !slices.EqualFunc(list, wanted, llm.Target.Same), []placed{}
	for _, t := range wanted {
		p := placed{Provider: t.Provider, Model: t.Model}
		if effortOf(t, list) != t.Effort {
			p.Effort = &t.Effort
		}
		if ordered || p.Effort != nil {
			all = append(all, p)
		}
	}
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	err = dbq.New(db).PutArrangement(ctx, dbq.PutArrangementParams{AgentID: agent, ByAgent: byAgent, At: now, Models: raw, Ordered: ordered})
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "23503" { // foreign_key_violation
		return ErrUnknown
	}
	if err != nil {
		return fmt.Errorf("keep how agent %s has its models: %w", agent, err)
	}
	return nil
}

// inList is the list that an agent talks with as the user has it, without what was arranged.
func inList(ctx context.Context, db dbq.DBTX, agent uuid.UUID) (l inUse, err error) {
	return listIn(ctx, db, agent, Chat)
}

// ArrangedFor reads how the models that an agent talks with stand.
func ArrangedFor(ctx context.Context, db dbq.DBTX, agent uuid.UUID) (Arranged, error) {
	l, err := inList(ctx, db, agent)
	if err != nil {
		return Arranged{}, err
	}
	a, err := arrangementOf(ctx, db, agent)
	if err != nil {
		return Arranged{}, err
	}
	return a.of(l), nil
}

func (a arrangement) of(l inUse) Arranged {
	out := Arranged{Models: a.over(l.all), ByAgent: a.ByAgent, Told: true}
	out.Connected = among(out.Models, l.connected)
	if a.any() {
		out.At = a.At
	}
	if a.AgentID != uuid.Nil {
		out.Told = a.Known == version(out.Models)
	}
	return out
}

// Arrange puts the models that an agent talks with in another order, or gives them another
// effort, within a transaction that has the installation locked. They have to be those of its
// list, all of them.
func Arrange(ctx context.Context, db dbq.DBTX, agent uuid.UUID, wanted []llm.Target, byAgent bool, now time.Time) error {
	l, err := inList(ctx, db, agent)
	if err != nil {
		return err
	}
	if len(wanted) != len(l.all) || len(among(l.all, wanted)) != len(l.all) {
		return ErrOthers
	}
	if slices.ContainsFunc(wanted, func(t llm.Target) bool { return t.Effort != "" && !llm.IsEffort(t.Effort) }) {
		return ErrEffort
	}
	return arrange(ctx, db, agent, l.all, wanted, byAgent, now)
}

// Knows keeps that an agent has heard how its models stand now.
func Knows(ctx context.Context, db dbq.DBTX, agent uuid.UUID, a Arranged) error {
	q := dbq.New(db)
	if err := errors.Join(q.ForgetArrangement(ctx, agent), q.KnowsModels(ctx, dbq.KnowsModelsParams{AgentID: agent, Known: a.Version()})); err != nil {
		return fmt.Errorf("keep what agent %s knows of its models: %w", agent, err)
	}
	return nil
}

// Unfit takes back an effort that the agent has set and that the model does not take, so that
// it has the one of the list again. It is false when the agent has set none there, or has
// another one by now.
func Unfit(ctx context.Context, db dbq.DBTX, agent uuid.UUID, t llm.Target, now time.Time) (bool, error) {
	a, err := arrangementOf(ctx, db, agent)
	if err != nil || !a.ByAgent {
		return false, err
	}
	l, err := inList(ctx, db, agent)
	if err != nil {
		return false, err
	}
	wanted := a.over(l.all)
	i := slices.Index(wanted, t)
	if i < 0 || effortOf(t, l.all) == t.Effort {
		return false, nil
	}
	wanted[i].Effort = effortOf(t, l.all)
	return true, arrange(ctx, db, agent, l.all, wanted, true, now)
}

// Arrange has the user put the models that an agent talks with in order for it, as it may
// itself. With nil they stand as in its list again. Where it has a list of its own, that list
// is changed.
func (s *Service) Arrange(ctx context.Context, agent uuid.UUID, wanted []llm.Target, keeps ...llm.Target) error {
	return s.change(ctx, func(tx pgx.Tx) error {
		all, err := readLists(ctx, tx)
		if err != nil {
			return err
		}
		list, own := all.Own[agent][Chat]
		if !own {
			list = all.Default[Chat]
		}
		if wanted == nil {
			return arrange(ctx, tx, agent, list, list, false, s.clock.Now())
		}
		wanted := slices.Clone(wanted)
		keep(wanted, keeps, all.Talks(agent))
		if err := Arrange(ctx, tx, agent, wanted, false, s.clock.Now()); err != nil || !own {
			return err
		}
		// What the user wants of its own list is that list, and nothing beside it.
		if err := put(ctx, tx, &agent, Chat, wanted); err != nil {
			return err
		}
		return arrange(ctx, tx, agent, wanted, wanted, false, s.clock.Now())
	})
}

// keep gives those of a list that are in keeps the effort that they had.
func keep(list, keeps, had []llm.Target) {
	for i, t := range list {
		if slices.ContainsFunc(keeps, t.Same) {
			list[i].Effort = effortOf(t, had)
		}
	}
}

// Efforts are the levels that a model of a list may be given, the least first, by its
// provider's list as far as that is to be had. It may ask the provider, so it is not for
// within a transaction.
func (s *Service) Efforts(ctx context.Context, t llm.Target) []string {
	s.offering.Lock()
	defer s.offering.Unlock()
	known, is := s.efforts[t.Provider]
	if !is || s.clock.Now().Sub(known.at) > keepList {
		known = offered{at: s.clock.Now(), takes: map[string][]string{}}
		list, err := s.Models(ctx, t.Provider)
		if err != nil {
			s.log.Warn("no list of the efforts that models take", "provider", t.Provider, "err", err)
			return s.UsualEfforts(t)
		}
		for _, m := range list {
			if !m.Unsaid { // or what Known says later would not count until the list is asked for again
				known.takes[m.ID] = m.Efforts
			}
		}
		if s.efforts == nil {
			s.efforts = map[string]offered{}
		}
		s.efforts[t.Provider] = known
	}
	if takes, listed := known.takes[t.Model]; listed {
		return takes
	}
	return s.UsualEfforts(t)
}

// UsualEfforts are the levels to offer for a model of which its provider's list does not say
// which it takes, or which is not in that.
func (s *Service) UsualEfforts(t llm.Target) []string {
	if s.Known != nil {
		if has, known := s.Known(t.Model); known {
			return llm.EffortsFrom(t.Provider, has)
		}
	}
	return llm.Efforts(t.Provider)
}

// offered are the efforts that a provider's models take, as far as its list said at that time.
type offered struct {
	at    time.Time
	takes map[string][]string
}
