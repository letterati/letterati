package wake

import (
	"reflect"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/timeline"
)

// syncSkills looks after what the agent keeps in ~/skills/ of its main Space. It never
// waits for a machine that is away, starts none, and holds nothing up when it fails:
// the agent goes by what is kept. It is not the agent that does this, and so it is not in
// the log of what was done there.
func (w *wake) syncSkills() {
	home, ok := w.voice.Home()
	if !ok || w.r.Skills == nil {
		return
	}
	// Where the machine is there and it fails all the same, once is enough before the
	// agent rests.
	w.looked = !skills.Away(w.r.Skills.Sync(w.ctx, w.agent.ID, home.ID))
}

// standing is how the agent's Skills stand; without a main Space it has none, though
// they are kept.
func (w *wake) standing(tx pgx.Tx) (skills.Standing, error) {
	if _, ok := w.voice.Home(); !ok {
		return skills.Standing{}, nil
	}
	return skills.Current(w.ctx, tx, w.agent.ID)
}

// tellSkills tells the agent, before its next step, what has become of its Skills since
// it was last told in this context. Whether it did that itself does not matter: one line
// more does no harm. What changed in the list is of no use any more in a context that
// begins with another list.
func (w *wake) tellSkills(tx pgx.Tx, t *timeline.Writer) (bool, error) {
	if _, ok := w.voice.Home(); !ok {
		return false, nil
	}
	standing, err := w.standing(tx)
	if err != nil {
		return false, err
	}
	news, known := w.now.Known.News(standing)
	var notes []timeline.Note
	if news.Listed() {
		notes = append(notes, timeline.Note{Text: w.voice.SkillsChanged(news), About: "skills_changed", Once: true})
	}
	if news.Troubled() {
		notes = append(notes, timeline.Note{Text: w.voice.SkillsTrouble(news), About: "skills_trouble"})
	}
	for _, n := range notes {
		if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, n); err != nil {
			return false, err
		}
	}
	if reflect.DeepEqual(known, w.now.Known) {
		return false, nil
	}
	if err := t.Know(w.ctx, w.now.ID, known); err != nil {
		return false, err
	}
	w.now.Known = known
	return len(notes) > 0, nil
}
