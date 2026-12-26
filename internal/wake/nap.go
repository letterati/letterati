package wake

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/timeline"
)

const (
	// napAfter is how long nobody has said anything when an agent may take a
	// nap.
	napAfter = 2 * time.Hour
	// keepNap is how many tokens of the latest it sees in full after one. A
	// new day needs less of what was said than the middle of a conversation.
	keepNap = 6_000
)

// callNaps tells the agents that have had quiet for long enough that they may
// take a nap, once until the user says something again. It returns when to
// look again.
func (r *Runner) callNaps(ctx context.Context) (time.Duration, error) {
	quiet, err := dbq.New(r.Pool).ListQuiet(ctx)
	if err != nil {
		return longestSleep, fmt.Errorf("look for agents that may take a nap: %w", err)
	}
	now, sleep := r.Clock.Now(), longestSleep
	for _, q := range quiet {
		if wait := q.Since.Add(napAfter).Sub(now); wait > 0 {
			sleep = min(sleep, wait)
		} else if e := r.callNap(ctx, q); e != nil {
			err = errors.Join(err, fmt.Errorf("call a nap for member %s: %w", q.MemberID, e))
		}
	}
	return sleep, err
}

func (r *Runner) callNap(ctx context.Context, was dbq.ListQuietRow) error {
	a, err := r.Agents.OfMember(ctx, was.MemberID)
	if err != nil {
		return err
	}
	v := voice(a)
	if r.Spaces != nil {
		if v.Spaces, err = r.Spaces.Places(ctx, a.ID); err != nil {
			return err
		}
	}
	return pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		// Whatever is said now waits until this is over; what was said
		// before may have ended the quiet.
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		quiet, err := q.ListQuiet(ctx)
		if err != nil || !slices.ContainsFunc(quiet, func(q dbq.ListQuietRow) bool { return q.MemberID == was.MemberID && q.HeardID == was.HeardID }) {
			return err
		}
		list, err := memory.List(ctx, tx, a.ID)
		if err != nil {
			return err
		}
		now := r.Clock.Now()
		id, fresh, err := events.Record(ctx, tx, events.New{
			RequestID: fmt.Sprintf("nap:%s:%d", was.MemberID, was.HeardID), Kind: events.KindNap,
			Payload: events.Nap{Text: v.Nap(utf8.RuneCountInString(list))}, At: now,
		})
		if err != nil || !fresh {
			return err
		}
		return events.Wake(ctx, tx, id, was.MemberID, now, now)
	})
}

// nap is where in the context the nap is that the agent takes: the last thing
// it heard. It is -1 when something else was, though that came during one.
func (w *wake) nap() int {
	i := lastOf(w.items, timeline.KindHeard)
	if i < 0 || w.items[i].Event == nil || w.items[i].Event.Kind != events.KindNap {
		return -1
	}
	return i
}

// rest ends the wake. A nap ends with a summary, if the agent wrote one, and
// with it another context takes over. All of that is one transaction: a core
// that stops before it reads the same from the timeline and does it then.
func (w *wake) rest() error {
	s, err := w.lastWords()
	if err != nil {
		return err
	}
	if s.Text == "" {
		if err := w.introduce(); err != nil {
			return err
		}
		return dbq.New(w.r.Pool).MarkHandled(w.ctx, w.agent.Member)
	}
	before, err := lasting(w.items[:w.nap()])
	if err != nil {
		return err
	}
	_, latest := w.limits()
	latest = min(latest, keepNap)
	return w.write(func(tx pgx.Tx, t *timeline.Writer) error {
		if err := w.replace(tx, t, s, keep(before, w.recent(before, latest))); err != nil {
			return err
		}
		return dbq.New(tx).MarkHandled(w.ctx, w.agent.Member)
	})
}

// lastWords are what the agent wrote at the end of a nap: its summary. It has
// no text when the agent takes none, or wanted to keep the words in sight.
func (w *wake) lastWords() (timeline.Summary, error) {
	nap, last := w.nap(), lastOf(w.items, timeline.KindStep)
	if nap < 0 || last < nap {
		return timeline.Summary{}, nil
	}
	var s timeline.Step
	if err := w.items[last].Decode(&s); err != nil || s.Cut || len(s.Calls) > 0 {
		return timeline.Summary{}, err
	}
	return timeline.Summary{Text: strings.TrimSpace(s.Text), Nap: true, TZ: w.zone, Provider: s.Provider, Model: s.Model, Effort: s.Effort, For: s.For}, nil
}
