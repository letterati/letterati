package codingagent

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/space"
)

const (
	// printsEvery is how often a file is looked into that a command prints to, and
	// printsAtLeast how often while nothing new comes.
	printsEvery   = time.Second
	printsAtLeast = 5 * time.Second
	// maxFinds is how often the file is looked for. Where it is not found, the program
	// keeps it elsewhere by now.
	maxFinds = 3
	// maxPrinted is how much of its end is shown while it runs, as much as live text has.
	maxPrinted = 64 << 10
	// printsWithin is how long one look into such a file may take, and what a command
	// printed waits to be written down.
	printsWithin = 20 * time.Second
)

// prints is a command whose file is being followed.
type prints struct {
	driver.Printing
	turn uuid.UUID
	stop context.CancelFunc

	mu   sync.Mutex
	over bool
}

// follow has what the session's commands print shown while they run, where the program
// tells of it only at their end: it follows the files of those that run now, and of no
// others. What they printed in the end is the program's to say.
func (w *worker) follow(ctx context.Context, in uuid.UUID) {
	var now []driver.Printing
	if w.session != nil && w.Live != nil {
		now = w.session.Printing()
		now = now[:min(len(now), maxTasks)]
	}
	w.printing = slices.DeleteFunc(w.printing, func(p *prints) bool {
		if slices.Contains(now, p.Printing) {
			return false
		}
		w.unfollow(p)
		return true
	})
	for _, one := range now {
		if slices.ContainsFunc(w.printing, func(p *prints) bool { return p.Printing == one }) {
			continue
		}
		following, stop := context.WithCancel(ctx)
		p := &prints{Printing: one, turn: w.uid(one.Turn), stop: stop}
		w.printing = append(w.printing, p)
		go w.shows(following, in, w.row.CodingAgent.Directory, live.Update{
			Conversation: w.row.ConversationID, Author: w.id, Turn: p.turn, Parent: stepKey(one.Parent), Key: stepKey(one.Key), Kind: live.Output, Replace: true,
		}, p)
	}
}

// unfollow ends that. Nothing is shown of it after this.
func (w *worker) unfollow(p *prints) {
	p.stop()
	p.mu.Lock()
	p.over = true
	p.mu.Unlock()
	w.Live.Apply(live.Update{Conversation: w.row.ConversationID, Author: w.id, Turn: p.turn, Key: stepKey(p.Key), Clear: true})
}

// shows follows one file. That it cannot be read is no fault worth telling of: the command
// may just have ended, and the program says what it printed.
func (w *worker) shows(ctx context.Context, in uuid.UUID, directory string, as live.Update, p *prints) {
	at, tail, offset, wait := "", []byte(nil), int64(0), printsEvery
	for finds := 0; at != "" || finds < maxFinds; finds++ {
		if at == "" {
			looking, done := context.WithTimeout(ctx, printsWithin)
			out, _, _ := run(looking, w.as, in, p.Find, "")
			done()
			at, _, _ = strings.Cut(out, "\n")
		}
		if at != "" {
			looking, done := context.WithTimeout(ctx, printsWithin)
			more, next, err := w.printed(looking, in, directory, at, offset, maxPrinted)
			done()
			if wait = min(wait+printsEvery, printsAtLeast); len(more) > 0 {
				wait = printsEvery
			}
			if err == nil {
				if next-int64(len(more)) != offset {
					tail = nil // what lies between is not read
				}
				tail, offset = append(tail, more...), next
				tail = tail[max(0, len(tail)-maxPrinted):]
			}
			p.mu.Lock()
			if !p.over {
				// Again each time: the end of the turn clears what is live of it, and a
				// command in the background outlasts that.
				as.Text = string(tail)
				w.Live.Apply(as)
			}
			p.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-w.Clock.After(wait):
		}
	}
}

// printed reads what a file has from offset on, and of more than most bytes the last. It
// returns where the file ends. Like everything that a coding agent's word leads to, it has to
// lie where the coding agent may send files from.
func (w *worker) printed(ctx context.Context, in uuid.UUID, directory, path string, offset, most int64) ([]byte, int64, error) {
	for {
		f, body, err := w.as.Quietly().OpenInProject(ctx, in, directory, path, offset, most)
		if err != nil {
			return nil, offset, err
		}
		if f.Size-offset > most {
			_ = body.Close()
			offset = f.Size - most
			continue
		}
		out, err := io.ReadAll(io.LimitReader(body, most))
		return out, offset + int64(len(out)), errors.Join(err, body.Close())
	}
}

// fill puts into the steps what commands printed of which the program only says in which
// file it is, before they are written down: that file is gone with the conversation there,
// or sooner.
func (w *worker) fill(ctx context.Context, ch change) {
	in := w.row.CodingAgent.SpaceID
	if in == nil {
		return
	}
	within, cancel := context.WithTimeout(ctx, printsWithin)
	defer cancel()
	for i, one := range ch.what {
		did, ok := one.Happening.(driver.Did)
		s := &did.Step
		if !ok || s.Kind != driver.Command || s.State == driver.Running || s.More == "" || s.Output != "" {
			continue
		}
		out, end, err := w.printed(within, *in, w.row.CodingAgent.Directory, s.More, 0, maxKept)
		if err != nil {
			w.Log.Warn("read what a command of a coding agent printed", "coding_agent", w.id, "err", err)
			continue
		}
		s.Output, s.Cut = space.Clean(string(out)), end > int64(len(out))
		ch.what[i].Happening = did
	}
}
