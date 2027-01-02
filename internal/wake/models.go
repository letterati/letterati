package wake

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/timeline"
)

const (
	toolArrangeModels = "arrange_models"
	// seenModels is what stands for the agent's models among what it saw in a context, and
	// aboutModels what a note is about that tells how they stand now.
	seenModels  = "models"
	aboutModels = "models_changed"
	// defaultEffort is what an agent calls the effort that a model has by itself.
	defaultEffort = "default"
)

// wanted is a model that a call names, with the effort it is to have; empty for the one it has.
type wanted struct{ Model, Effort string }

// UnmarshalJSON takes the name alone as well.
func (w *wanted) UnmarshalJSON(raw []byte) error {
	var m struct {
		Model  string `json:"model"`
		Effort string `json:"effort"`
	}
	if json.Unmarshal(raw, &m.Model) != nil {
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
	}
	w.Model, w.Effort = events.Clean(m.Model), events.Clean(m.Effort)
	return nil
}

// modelNames are what an agent is told of models, and calls them. A compatible provider goes
// by what the user calls it: its id says nothing to anybody, unless two are called the same.
type modelNames []models.Provider

func (n modelNames) of(t llm.Target) string {
	if i := slices.IndexFunc(n, func(p models.Provider) bool { return p.ID == t.Provider }); i >= 0 && llm.IsCompatible(t.Provider) {
		same := func(p models.Provider) bool { return p.Name == n[i].Name && p.ID != t.Provider }
		if name := events.Clean(n[i].Name); name != "" && !slices.ContainsFunc(n, same) {
			return name + ":" + t.Model
		}
	}
	return t.String()
}

// find is the place of the model that the agent names in a list, or -1. The name of the model
// alone will do where only one is called so.
func (n modelNames) find(name string, list []llm.Target) int {
	if i := slices.IndexFunc(list, func(t llm.Target) bool { return n.of(t) == name }); i >= 0 {
		return i
	}
	bare := func(t llm.Target) bool { return t.Model == name }
	i := slices.IndexFunc(list, bare)
	if i >= 0 && slices.ContainsFunc(list[i+1:], bare) {
		return -1
	}
	return i
}

// arrangeModels puts the models that the agent thinks with in another order, or has them
// think more or less. Which efforts a model takes its provider may have to be asked for, so
// that comes first, without a transaction.
func (w *wake) arrangeModels(step int64, c llm.ToolCall) error {
	var args struct {
		Models []wanted `json:"models"`
	}
	if json.Unmarshal(c.Args, &args) != nil {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say("bad_arguments"), false, nil })
	}
	names, err := w.modelNames(w.r.Pool)
	if err != nil {
		return err
	}
	now, err := models.ArrangedFor(w.ctx, w.r.Pool, w.agent.ID)
	if err != nil {
		return err
	}
	efforts := map[string][]string{}
	for _, t := range now.Connected {
		efforts[t.String()] = w.r.Models.Efforts(w.ctx, t)
	}
	return w.answer(c, func(tx pgx.Tx, t *timeline.Writer) (string, bool, error) {
		was, err := models.ArrangedFor(w.ctx, tx, w.agent.ID)
		if err != nil {
			return "", false, err
		}
		is, told := was, prompt.Arranged{InUse: names.of(w.model)}
		if len(args.Models) > 0 {
			list, refused := rearranged(was, args.Models, names, efforts)
			if refused.Problem != "" {
				return w.voice.Arranged(refused), false, nil
			}
			if err := models.Arrange(w.ctx, tx, w.agent.ID, list, true, w.r.Clock.Now()); err != nil {
				return "", false, err
			}
			if is, err = models.ArrangedFor(w.ctx, tx, w.agent.ID); err != nil {
				return "", false, err
			}
			told.Effort = slices.ContainsFunc(is.Models, func(t llm.Target) bool { return !slices.Contains(was.Models, t) })
			told.Order = len(is.Connected) > 0 && !is.Connected[0].Same(was.Connected[0])
		}
		told.Models = names.standing(is, efforts)
		return w.voice.Arranged(told), true, w.sawModels(tx, t, step, is)
	})
}

// rearranged is how the models stand once those that the agent names come first, with the
// efforts it gives them; or what is wrong with that.
func rearranged(was models.Arranged, first []wanted, names modelNames, efforts map[string][]string) ([]llm.Target, prompt.Arranged) {
	var list []llm.Target
	for _, one := range first {
		i := names.find(one.Model, was.Connected)
		if i < 0 {
			given, _ := cut(one.Model, maxTitle)
			refused := prompt.Arranged{Problem: "unknown_model", Given: given}
			for _, t := range was.Connected {
				refused.Allowed = append(refused.Allowed, names.of(t))
			}
			return nil, refused
		}
		t := was.Connected[i]
		if one.Effort != "" && one.Effort != shownEffort(t) {
			if takes := offered(t, efforts); !slices.Contains(takes, one.Effort) {
				given, _ := cut(one.Effort, maxTitle)
				return nil, prompt.Arranged{Problem: "unknown_effort", Model: names.of(t), Given: given, Allowed: takes}
			}
			if t.Effort = one.Effort; t.Effort == defaultEffort {
				t.Effort = ""
			}
		}
		if at := slices.IndexFunc(list, t.Same); at >= 0 {
			list[at] = t
			continue
		}
		list = append(list, t)
	}
	for _, t := range was.Models {
		if !slices.ContainsFunc(list, t.Same) {
			list = append(list, t)
		}
	}
	return list, prompt.Arranged{}
}

// shownEffort is the effort of a model as the agent is told it, and offered are those that it
// can have.
func shownEffort(t llm.Target) string { return cmp.Or(t.Effort, defaultEffort) }

func offered(t llm.Target, efforts map[string][]string) []string {
	takes, known := efforts[t.String()]
	if !known { // it came into the list just now
		takes = llm.Efforts(t.Provider)
	}
	return append([]string{defaultEffort}, takes...)
}

// standing are the models as the agent is told of them, in their order. What is not connected
// is not there for it. Without efforts it is not told which there are.
func (n modelNames) standing(a models.Arranged, efforts map[string][]string) []prompt.ArrangedModel {
	var out []prompt.ArrangedModel
	for _, t := range a.Connected {
		one := prompt.ArrangedModel{Name: n.of(t), Effort: shownEffort(t)}
		if efforts != nil {
			one.Efforts = offered(t, efforts)
		}
		out = append(out, one)
	}
	return out
}

func (w *wake) modelNames(db dbq.DBTX) (modelNames, error) {
	all, err := models.Named(w.ctx, db)
	return all, err
}

// sawModels writes down how the agent's models stood when an entry of this context told it,
// and in its main conversation that it knows.
func (w *wake) sawModels(tx pgx.Tx, t *timeline.Writer, seq int64, a models.Arranged) error {
	seen, err := t.Seen(w.ctx, w.now.ID)
	if err != nil {
		return err
	}
	seen[seenModels] = timeline.Sight{Version: a.Version(), Step: seq}
	if err := t.Saw(w.ctx, w.now.ID, seen); err != nil {
		return err
	}
	if w.agent.Room {
		return nil
	}
	return models.Knows(w.ctx, tx, w.agent.ID, a)
}

// tellModels tells the agent how its models stand, where that is otherwise than it knows: in
// its main conversation once somebody had put them in order, and elsewhere once it had looked.
func (w *wake) tellModels(tx pgx.Tx, t *timeline.Writer) (bool, error) {
	if w.r.Models == nil || w.outside() {
		return false, nil
	}
	now, err := models.ArrangedFor(w.ctx, tx, w.agent.ID)
	if err != nil {
		return false, err
	}
	seen, err := t.Seen(w.ctx, w.now.ID)
	if err != nil {
		return false, err
	}
	was, looked := seen[seenModels]
	if (!looked || was.Version == now.Version()) && (w.agent.Room || now.Told) {
		return false, nil
	}
	names, err := w.modelNames(tx)
	if err != nil {
		return false, err
	}
	told := prompt.Arranged{Models: names.standing(now, nil), ByUser: !now.At.IsZero() && !now.ByAgent}
	seq, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.ModelsChanged(told), About: aboutModels})
	if err != nil {
		return false, err
	}
	return true, w.sawModels(tx, t, seq, now)
}

// unfit has a model think as hard as the user has it again, where the agent wanted it
// otherwise and the model will not. That is the agent's own doing, so it is told, and neither
// does another model take over nor is the user asked to do something about it. It is false
// when the effort is not the agent's.
func (w *wake) unfit(t llm.Target) (is bool, err error) {
	if w.r.Models == nil {
		return false, nil
	}
	err = w.write(func(tx pgx.Tx, tl *timeline.Writer) error {
		if err := dbq.New(tx).LockInstallation(w.ctx); err != nil {
			return err
		}
		var err error
		if is, err = models.Unfit(w.ctx, tx, w.agent.ID, t, w.r.Clock.Now()); err != nil || !is || w.outside() {
			return err // its main conversation is told
		}
		now, err := models.ArrangedFor(w.ctx, tx, w.agent.ID)
		if err != nil {
			return err
		}
		names, err := w.modelNames(tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(now.Models, t.Same)
		told := prompt.Arranged{Model: names.of(t), Given: t.Effort, Has: shownEffort(now.Models[i])}
		seq, err := tl.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.EffortRefused(told), About: "effort_refused"})
		if err != nil {
			return err
		}
		if err := w.sawModels(tx, tl, seq, now); err != nil {
			return err
		}
		w.items, err = timeline.Items(w.ctx, tx, w.now.ID)
		return err
	})
	return is, err
}
