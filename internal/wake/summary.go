package wake

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/timeline"
)

// maxSummaries is how many of its latest summaries an agent sees.
const maxSummaries = 10

// limits are how long a context may be before the agent sums it up, and how much
// of the latest it then still sees in full, both in tokens. Where the user said
// how much a model takes, a quarter of that is left: one half of it for the reply
// (llm.Target.Reply), and the other for what comes before the next summary, since
// lengths are only estimated.
func (w *wake) limits() (most, keep int) {
	if whole := w.model.Context; whole > 0 {
		return whole / 4 * 3, whole / 8
	}
	return w.r.MaxContext, w.r.Keep
}

// fit keeps the context within its limits. When it is longer, the agent sums
// it up, and another context takes over: it shows the summaries, and the
// latest of what was said as it was. A core that stops before that is written
// has changed nothing, and asks again.
func (w *wake) fit() error {
	size, err := w.size()
	most, latest := w.limits()
	if err != nil || w.tried || size <= most {
		return err
	}
	items, err := lasting(w.items)
	if err != nil {
		return err
	}
	kept := keep(items, w.recent(items, latest))
	if len(kept) == len(items) {
		return nil // all of it is recent; the model gets it as it is
	}

	ask := w.voice.Say("sum_up")
	note, err := json.Marshal(timeline.Note{Text: ask})
	if err != nil {
		return err
	}
	res, err := w.ask(append(slices.Clone(w.items), timeline.Entry{Kind: timeline.KindNote, Body: note}), true)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(res.Text)
	if text == "" {
		// There is still room beyond the limit, and forgetting without a
		// word would be worse. The next wake asks again.
		w.tried = true
		w.r.Log.Warn("the agent wrote no summary; its context goes on", "agent", w.agent.ID, "model", res.target.String(), "tokens", size)
		return nil
	}
	s := timeline.Summary{Text: text, TZ: w.zone, Provider: res.target.Provider, Model: res.target.Model, Effort: res.target.Effort, For: w.insteadOf(), Ask: ask, Now: res.note, Sent: res.sent, Usage: res.Usage, TookMS: res.took.Milliseconds()}
	return w.write(func(tx pgx.Tx, t *timeline.Writer) error {
		if err := w.replace(tx, t, s, kept); err != nil {
			return err
		}
		if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.Say("go_on"), Once: true}); err != nil {
			return err
		}
		if w.outside() {
			if err := w.tellWatched(t); err != nil {
				return err
			}
		}
		w.items, err = timeline.Items(w.ctx, tx, w.now.ID)
		return err
	})
}

// replace writes a summary down and begins the next context. That shows the
// latest summaries, what is kept of this one, and the new summary. It comes
// after what is kept, as it did: in front of it, the agent takes what is kept
// for something that happened again.
func (w *wake) replace(tx pgx.Tx, t *timeline.Writer, s timeline.Summary, kept []timeline.Entry) error {
	seq, err := t.Append(w.ctx, w.now.ID, timeline.KindSummary, 0, s)
	if err != nil {
		return err
	}
	// They take no more room than half of what is kept in full, which only
	// matters where a model takes little.
	var show []int64
	_, room := w.limits()
	room /= 2
	for i, it := range slices.Backward(w.items) {
		if it.Kind != timeline.KindSummary {
			continue
		}
		if room -= w.voice.Tokens(w.items[i : i+1]); room < 0 || len(show) == maxSummaries-1 {
			break
		}
		show = append(show, it.Seq)
	}
	slices.Reverse(show)
	for _, it := range kept {
		show = append(show, it.Seq)
	}
	return w.begin(tx, t, w.now.System, w.now.Tools, append(show, seq))
}

// lasting is what the next context may go on showing: all but the summaries,
// which have their own place, and the notes that were of use only once.
func lasting(all []timeline.Entry) ([]timeline.Entry, error) {
	var items []timeline.Entry
	for _, it := range all {
		if it.Kind == timeline.KindSummary {
			continue
		}
		if it.Kind == timeline.KindNote {
			var n timeline.Note
			if err := it.Decode(&n); err != nil {
				return nil, err
			}
			if n.Once {
				continue
			}
		}
		items = append(items, it)
	}
	return items, nil
}

// size estimates how long the next request is: what the provider counted for
// the last step in this context, and an estimate of what came after it, or of all
// where it does not count. With too many pictures it is too long in any case.
func (w *wake) size() (int, error) {
	if n, bytes := w.voice.Pictures(w.items); n > manyPictures || bytes > manyPictureBytes {
		most, _ := w.limits()
		return most + 1, nil
	}
	for i, it := range slices.Backward(w.items) {
		if it.Kind != timeline.KindStep || it.Context != w.now.ID {
			continue
		}
		var s timeline.Step
		if err := it.Decode(&s); err != nil {
			return 0, err
		}
		if s.Usage.Input > 0 {
			return int(s.Usage.Input+s.Usage.Output) + w.voice.Tokens(w.items[i+1:]), nil
		}
	}
	if w.model.Context == 0 {
		return w.voice.Tokens(w.items), nil // the rest is a small part of the limit
	}
	return w.voice.Fixed(w.now) + w.voice.Tokens(w.items), nil
}

// recent is the index of the first entry to keep as it is: the latest that
// fit in room, in tokens, with no more than half as many pictures as make a
// context too long, and whatever the model has not seen yet.
func (w *wake) recent(items []timeline.Entry, room int) int {
	from := len(items)
	pictures, bytes := 0, 0
	for from > 0 {
		room -= w.voice.Tokens(items[from-1 : from])
		n, size := w.voice.Pictures(items[from-1 : from])
		pictures, bytes = pictures+n, bytes+size
		if room < 0 || pictures > manyPictures/2 || bytes > manyPictureBytes/2 {
			break
		}
		from--
	}
	last := lastOf(items, timeline.KindStep)
	return min(from, max(last, 0))
}

// keep is what the next context goes on showing: the entries from recent on,
// and the last thing that was heard. It begins with that, since not every
// provider takes a conversation that begins with the agent's own step, and no
// step is parted from its results.
func keep(items []timeline.Entry, recent int) []timeline.Entry {
	for recent > 0 && items[recent].Kind == timeline.KindResult {
		recent--
	}
	heard := lastOf(items, timeline.KindHeard)
	if heard >= 0 && heard < recent {
		return append([]timeline.Entry{items[heard]}, items[recent:]...)
	}
	for recent < heard && items[recent].Kind != timeline.KindHeard {
		recent++
	}
	return items[recent:]
}

func lastOf(items []timeline.Entry, kind string) int {
	for i, it := range slices.Backward(items) {
		if it.Kind == kind {
			return i
		}
	}
	return -1
}
