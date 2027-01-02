package rpcapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/timeline"
	"github.com/letterati/letterati/internal/voices"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type statusService struct{ Options }

// GetStatus reads all of it from the database and from what this process knows already.
// Whatever is added here must do so too: the page asks again every few seconds.
func (s *statusService) GetStatus(ctx context.Context, _ *connect.Request[letterativ1.GetStatusRequest]) (*connect.Response[letterativ1.GetStatusResponse], error) {
	all, err := s.Agents.List(ctx)
	if err != nil {
		return nil, err
	}
	here := slices.DeleteFunc(all, func(a agents.Agent) bool { return !a.GoodbyeAt.IsZero() })
	chosen, err := s.chosen(ctx)
	if err != nil {
		return nil, err
	}
	spaces, err := s.Spaces.Spaces(ctx)
	if err != nil {
		return nil, err
	}

	res := &letterativ1.GetStatusResponse{Checks: chosen.checks(here)}
	for _, o := range s.Models.Outages.List() {
		// That none is connected is told of the uses.
		if !o.Err.Kind.NeedsUser() || o.Err.Kind == llm.KindNotConnected {
			continue
		}
		if in, agent := chosen.has(o, here); in {
			res.Checks = append(res.Checks, &letterativ1.Check{AgentId: agent, About: &letterativ1.Check_Outage{Outage: s.outage(o)}})
		}
	}
	for _, a := range here {
		platforms, err := s.IM.Of(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		for _, p := range platforms {
			if p.Account != nil {
				res.Checks = append(res.Checks, &letterativ1.Check{
					Ok: p.Account.Problem == "" && p.Account.Peer != nil, AgentId: a.ID.String(), About: &letterativ1.Check_Platform{Platform: platform(p)},
				})
			}
		}
	}
	for _, one := range spaces {
		res.Checks = append(res.Checks, spaceCheck(one))
	}
	for _, a := range here {
		check, err := s.skillsCheck(ctx, a.ID, spaces)
		if err != nil {
			return nil, err
		}
		if check != nil {
			res.Checks = append(res.Checks, check)
		}
		used, err := s.modelInUse(ctx, a.ID, chosen)
		if err != nil {
			return nil, err
		}
		res.Models = append(res.Models, used)
	}
	slices.SortStableFunc(res.Checks, func(a, b *letterativ1.Check) int {
		switch {
		case a.GetOk() == b.GetOk():
			return 0
		case a.GetOk():
			return 1
		}
		return -1
	})
	return connect.NewResponse(res), nil
}

// chosenModels are all lists, and which of their models can be asked.
type chosenModels struct {
	models.Lists
	voices    map[uuid.UUID][]voices.Voice
	connected map[string]bool
}

func (s *statusService) chosen(ctx context.Context) (c chosenModels, err error) {
	if c.Lists, err = s.Models.Lists(ctx); err != nil {
		return c, err
	}
	if c.voices, err = s.Voices.All(ctx); err != nil {
		return c, err
	}
	connected, err := s.Models.Providers(ctx)
	if err != nil {
		return c, err
	}
	c.connected = map[string]bool{}
	for _, p := range connected {
		c.connected[p.ID] = !p.Lost
	}
	// Where the user never chose any for this, one of them is taken all the same.
	if _, made := c.Default[models.Hearing]; !made {
		if c.Default[models.Hearing], err = s.Models.Transcribers(ctx); err != nil {
			return c, err
		}
	}
	return c, nil
}

// first is the model of a list that is asked first, and whether it can be. With none
// that can it is the first of all, and nil in an empty list.
func (c chosenModels) first(list []llm.Target) (*llm.Target, bool) {
	for _, t := range list {
		if c.connected[t.Provider] {
			return &t, true
		}
	}
	if len(list) == 0 {
		return nil, false
	}
	return &list[0], false
}

// checks are one for each use by default, and those of the agents' own lists of which no
// model can be asked. An empty one of an agent's own is meant to be so, and so is one by
// default: nobody can do without a model to talk with, but without all others.
func (c chosenModels) checks(here []agents.Agent) []*letterativ1.Check {
	var out []*letterativ1.Check
	add := func(agent, use string, t *llm.Target, ok, asChat bool) {
		one := &letterativ1.UseCheck{Usage: use, AsChat: asChat}
		if t != nil {
			one.Model = chosenModel(*t)
		}
		out = append(out, &letterativ1.Check{Ok: ok, AgentId: agent, About: &letterativ1.Check_Use{Use: one}})
	}
	for _, use := range models.Uses {
		t, ok := c.first(c.Default[use])
		asChat := false
		if t == nil && (use == models.Outside || use == models.Background || use == models.Search) {
			list := c.Default[models.Chat]
			if use == models.Search {
				// The first that can, of those that are asked at all.
				_, some := c.first(list)
				list = slices.DeleteFunc(slices.Clone(list), func(t llm.Target) bool { return !t.Searches() || some && !c.connected[t.Provider] })
			}
			t, ok = c.first(list)
			asChat = t != nil
		}
		add("", use, t, ok || t == nil && use != models.Chat, asChat)
	}
	for _, a := range here {
		for _, use := range models.Uses {
			if t, ok := c.first(c.Own[a.ID][use]); t != nil && !ok {
				add(a.ID.String(), use, t, false, false)
			}
		}
	}
	return out
}

// has reports whether a model in trouble is in any list, and whose, when it is in none of
// the default ones. A provider may also be in use for nothing but the voices of an agent; of
// a single voice in trouble the agent's own page tells.
func (c chosenModels) has(o models.Outage, here []agents.Agent) (in bool, agent string) {
	among := func(lists map[string][]llm.Target) bool {
		for _, list := range lists {
			if slices.ContainsFunc(list, func(t llm.Target) bool {
				return t.Provider == o.Provider && (o.Model == "" || t.Model == o.Model) && (o.Effort == "" || t.Effort == o.Effort)
			}) {
				return true
			}
		}
		return false
	}
	if among(c.Default) {
		return true, ""
	}
	for _, a := range here {
		if among(c.Own[a.ID]) || o.Model == "" && slices.ContainsFunc(c.voices[a.ID], func(v voices.Voice) bool { return v.Provider == o.Provider }) {
			return true, a.ID.String()
		}
	}
	return false, ""
}

// spaceCheck finds nothing wrong with a Space that the user has switched off, that is
// stopped while nobody needs it, or that is being connected and has not failed before.
func spaceCheck(one space.Space) *letterativ1.Check {
	if one.Failing != nil {
		one.State, one.Problem = space.StateFailed, one.Failing
	}
	ok := true
	switch one.State {
	case space.StateFailed, space.StateConfirmHostKey, space.StateTaken, space.StateKeyLost:
		ok = false
	case space.StateConnected, space.StateDisabled, space.StateStopped, space.StateStarting, space.StatePreparing, space.StateConnecting:
	}
	return &letterativ1.Check{Ok: ok, About: &letterativ1.Check_Space{Space: spaceOut(one)}}
}

// skillsCheck is nil where there is nothing to check: the agent has no main Space of its
// own, where its Skills would be, or it has no Skills.
func (s *statusService) skillsCheck(ctx context.Context, agent uuid.UUID, spaces []space.Space) (*letterativ1.Check, error) {
	if !slices.ContainsFunc(spaces, func(one space.Space) bool {
		return slices.ContainsFunc(one.Grants, func(g space.Grant) bool { return g.Agent == agent && g.Main && g.Mode == space.Exclusive })
	}) {
		return nil, nil
	}
	all, err := s.Skills.All(ctx, agent)
	if err != nil {
		return nil, err
	}
	out := &letterativ1.SkillsCheck{}
	switch all.Problem {
	case skills.ProblemStorage, skills.ProblemMachine, skills.ProblemFailed:
		out.Problem = skillProblems[all.Problem]
	}
	for _, r := range all.Refused {
		if r.Why != skills.WhyNotPutBack { // that one is kept
			out.Refused++
		}
	}
	for _, v := range all.Skills {
		if !v.Deleted {
			out.Kept++
		}
	}
	ok := out.GetProblem() == 0 && out.GetRefused() == 0
	if ok && out.GetKept() == 0 {
		return nil, nil
	}
	return &letterativ1.Check{Ok: ok, AgentId: agent.String(), About: &letterativ1.Check_Skills{Skills: out}}, nil
}

func (s *statusService) modelInUse(ctx context.Context, agent uuid.UUID, c chosenModels) (*letterativ1.ModelInUse, error) {
	out, q := &letterativ1.ModelInUse{AgentId: agent.String()}, dbq.New(s.Pool)
	last, err := q.LatestStep(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the last step of agent %s: %w", agent, err)
	}
	var step timeline.Step
	if err := json.Unmarshal(last.Body, &step); err != nil {
		return nil, fmt.Errorf("step %d of agent %s: %w", last.Seq, agent, err)
	}
	used := llm.Target{Provider: step.Provider, Model: step.Model, Effort: step.Effort}
	out.Model, out.LastAt = chosenModel(used), timestamppb.New(last.KnownAt)
	list := c.Talks(agent)
	out.Place = int32(slices.IndexFunc(list, used.Same)) + 1 //nolint:gosec // nobody has as many
	if out.GetPlace() == 1 || len(list) == 0 {
		return out, nil
	}
	switch first := list[0]; {
	case step.For != nil && first.Provider == step.For.Provider && first.Model == step.For.Model:
		since, err := q.StandInSince(ctx, last.ContextID)
		if err != nil {
			return nil, fmt.Errorf("read since when another model answers for agent %s: %w", agent, err)
		}
		out.InsteadOf = &letterativ1.AbsentModel{Provider: first.Provider, Model: first.Model, Why: kinds[step.For.Kind].kind}
		out.SinceStep, out.Since = since.Seq, timestamppb.New(since.KnownAt)
	case !c.connected[first.Provider]:
		// It is passed over then, and no step tells of it.
		out.InsteadOf = &letterativ1.AbsentModel{Provider: first.Provider, Model: first.Model, Why: letterativ1.ModelProblem_KIND_NOT_CONNECTED}
	}
	return out, nil
}
