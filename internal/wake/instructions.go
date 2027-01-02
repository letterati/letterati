package wake

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/timeline"
)

// aboutInstructions is what a note is about that tells of another system prompt or other tools.
const aboutInstructions = "instructions_changed"

// tellInstructions tells the agent, before its first step in a context, how the system prompt
// and the tools differ from those of the context before, whatever changed them: another version
// of Letterati, or something that the user set up. It is no reason to wake.
//
// What it said and did before stays in sight. Untold, gpt-6.1-sol and gpt-6.3-astra used new
// tools rightly, but took back what had been true: asked again for a picture that it could not
// draw two days before, the agent drew it and said that it had been wrong then, and sometimes
// wrote that into its memory. They did so in 87 of 90 trials of this kind, and in 2 of 132 when
// they were told.
func (w *wake) tellInstructions(tx pgx.Tx, t *timeline.Writer) (bool, error) {
	for _, it := range w.items {
		if it.Context != w.now.ID {
			continue
		}
		if it.Kind == timeline.KindStep {
			return false, nil
		}
		if it.Kind == timeline.KindNote {
			var n timeline.Note
			if err := it.Decode(&n); err != nil {
				return false, err
			}
			if n.About == aboutInstructions {
				return false, nil
			}
		}
	}
	system, tools, found, err := timeline.Followed(w.ctx, tx, w.now.ID)
	if err != nil || !found {
		return false, err
	}
	changed, err := instructed(tools, w.now.Tools)
	if err != nil {
		return false, err
	}
	changed.System = system != w.now.System
	if !changed.System && !changed.Tools {
		return false, nil
	}
	_, err = t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.InstructionsChanged(changed), About: aboutInstructions})
	return err == nil, err
}

// instructed compares the tools of two contexts.
func instructed(was, now []llm.Tool) (prompt.Instructed, error) {
	var out prompt.Instructed
	before := make(map[string]llm.Tool, len(was))
	for _, t := range was {
		before[t.Name] = t
	}
	for _, t := range now {
		old, had := before[t.Name]
		delete(before, t.Name)
		if !had {
			out.Tools, out.New = true, append(out.New, t.Name)
			continue
		}
		if sameTools([]llm.Tool{old}, []llm.Tool{t}) {
			continue
		}
		out.Tools = true
		a, err := parameters(old)
		if err != nil {
			return out, err
		}
		b, err := parameters(t)
		if err != nil {
			return out, err
		}
		for _, p := range b {
			if !slices.Contains(a, p) {
				out.NewParameters = append(out.NewParameters, t.Name+"."+p)
			}
		}
		for _, p := range a {
			if !slices.Contains(b, p) {
				out.GoneParameters = append(out.GoneParameters, t.Name+"."+p)
			}
		}
	}
	if len(before) > 0 {
		out.Tools, out.Gone = true, slices.Sorted(maps.Keys(before))
	}
	return out, nil
}

// parameters are the names of what a tool takes.
func parameters(t llm.Tool) ([]string, error) {
	var of struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(t.Parameters, &of); err != nil {
		return nil, fmt.Errorf("the parameters of %s: %w", t.Name, err)
	}
	return slices.Sorted(maps.Keys(of.Properties)), nil
}
