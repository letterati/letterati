package spacetools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/space"
)

// The user can look up what agents did in a Space. The entry comes before the
// deed, and says "running" until its end is known. Who closes it:
//
//   - A change to a file: the call that makes it, for it knows at once. When
//     the core was killed in between, the next one, as unknown.
//   - A command that the machine refused to start: the call.
//   - Every other command: Run, which waits for the end of each, however it
//     comes about and whatever becomes of the agent, its call or its grant. It
//     asks the machine, which knows for a week, also after the core was away.
//     A machine that knows nothing of the command makes it unknown.
//   - A deleted Space takes its entries along.
//
// While a Space is not connected its commands stay open, since nobody knows.

// Kinds of what is done, and its states beside those a process has.
const (
	KindCommand = "command"
	KindCreate  = "create"
	KindChange  = "change"

	StateDone    = "done"
	StateUnknown = "unknown"
)

const (
	// maxWhat is how much is kept of a command, in characters.
	maxWhat = 4_000
	// refusals is how often a machine may fail to say how a command stands
	// before that counts as unknown: an agent can break what is kept there.
	refusals = 3
	// writeWithin is how long there is to write down an end when the call
	// itself has been stopped.
	writeWithin = 10 * time.Second
)

// begins keeps Run away from what a call is about to begin: a command that has
// not reached the machine yet looks like one it has forgotten.
func (t *Tools) begins(id string) (begun func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.starting[id] = true
	return func() {
		t.mu.Lock()
		delete(t.starting, id)
		t.mu.Unlock()
		t.Spaces.Notify()
	}
}

func (h here) entry(c Call, kind, what string) dbq.LogActionParams {
	p := dbq.LogActionParams{SpaceID: h.id, AgentID: c.Agent, MemberID: c.Member, CallID: ProcessID(c.ID), Kind: kind, Now: h.t.Clock.Now()}
	p.What, p.Cut = beginning(what)
	return p
}

// beginning is as much as is kept of a text, and whether there is more.
func beginning(s string) (string, bool) {
	r := []rune(space.Clean(s))
	return string(r[:min(len(r), maxWhat)]), len(r) > maxWhat
}

// start starts a command, with its entry.
func (h here) start(ctx context.Context, c Call, a args, cmd space.Command) error {
	defer h.t.begins(cmd.ID)()
	entry := h.entry(c, KindCommand, a.Command)
	entry.Directory, _ = beginning(a.Directory)
	entry.Input = a.Input != ""
	var id int64
	cmd.Record = func(ctx context.Context, tx pgx.Tx) (err error) {
		id, err = dbq.New(tx).LogAction(ctx, entry)
		return err
	}
	_, err := h.Start(ctx, h.id, cmd)
	bad, ok := errors.AsType[*space.InvalidError](err)
	if !ok || id == 0 {
		return err
	}
	// The machine said no. That it did not start is certain only when it
	// knows nothing of the command.
	if _, look := h.Process(ctx, h.id, cmd.ID); errors.Is(look, space.ErrMissing) {
		if e := h.t.end(ctx, dbq.EndActionParams{ID: id, State: string(space.ProcessFailed), Reason: bad.Reason}, h.t.Clock.Now()); e != nil {
			return e
		}
	}
	return err
}

// write writes a file, with its entry.
func (h here) write(ctx context.Context, c Call, path string, data io.Reader, create bool) (space.File, error) {
	kind := KindChange
	if create {
		kind = KindCreate
	}
	entry := h.entry(c, kind, path)
	defer h.t.begins(entry.CallID)()
	id, err := dbq.New(h.t.Pool).LogAction(ctx, entry)
	if errors.Is(err, pgx.ErrNoRows) {
		return space.File{}, space.ErrNotFound
	}
	if err != nil {
		return space.File{}, fmt.Errorf("write down a change to a file: %w", err)
	}
	f, err := h.WriteFile(ctx, h.id, path, data, 0, create)
	end := dbq.EndActionParams{ID: id, State: StateUnknown}
	bad, refused := errors.AsType[*space.InvalidError](err)
	_, unread := errors.AsType[*readingError](err)
	switch {
	case err == nil:
		whole, _ := beginning(f.Path)
		end.State, end.What = StateDone, &whole
	case ctx.Err() != nil:
	case unread: // what was to be in it
		end.State = string(space.ProcessFailed)
	case refused:
		end.State, end.Reason = string(space.ProcessFailed), bad.Reason
	case errors.Is(err, space.ErrNotFound), errors.Is(err, files.ErrStorage): // nothing was sent, or not all of it
		end.State = string(space.ProcessFailed)
	}
	// The file may be written though the call was stopped.
	saving, saved := context.WithTimeout(context.WithoutCancel(ctx), writeWithin)
	defer saved()
	if e := h.t.end(saving, end, h.t.Clock.Now()); e != nil && err == nil {
		err = e
	}
	return f, err
}

// end closes an entry, unless it is closed. at is when it ended, where that is
// known.
func (t *Tools) end(ctx context.Context, p dbq.EndActionParams, at time.Time) error {
	if p.State != StateUnknown {
		p.EndedAt = &at
	}
	n, err := dbq.New(t.Pool).EndAction(ctx, p)
	if err != nil {
		return fmt.Errorf("write down how something in a Space ended: %w", err)
	}
	if n > 0 {
		t.Spaces.Notify()
	}
	return nil
}

// unfinished are the entries that are open though no call is about to begin
// what they say.
func (t *Tools) unfinished(ctx context.Context) ([]job, error) {
	rows, err := dbq.New(t.Pool).ListRunningActions(ctx)
	// Looked at after the list: an entry is there only once its call is.
	t.mu.Lock()
	defer t.mu.Unlock()
	var jobs []job
	for _, row := range rows {
		if t.starting[row.CallID] {
			continue
		}
		failures := 0
		jobs = append(jobs, job{row.ID, row.CallID, func(ctx context.Context) error {
			end, at, err := t.became(ctx, row)
			if _, bad := errors.AsType[*space.InvalidError](err); bad {
				if failures++; failures < refusals {
					return err
				}
				end, err = dbq.EndActionParams{State: StateUnknown}, nil
			}
			if errors.Is(err, space.ErrNotFound) {
				return nil // the Space is deleted, and the entry with it
			}
			if err != nil {
				return err
			}
			end.ID = row.ID
			return t.end(ctx, end, at)
		}})
	}
	return jobs, err
}

// became waits for the end of what an open entry says.
func (t *Tools) became(ctx context.Context, row dbq.ListRunningActionsRow) (dbq.EndActionParams, time.Time, error) {
	if row.Kind != KindCommand {
		return dbq.EndActionParams{State: StateUnknown}, time.Time{}, nil
	}
	c, at, err := here{Agent: t.Spaces.AsUser(), t: t, id: row.SpaceID}.outcome(ctx, row.CallID, "", row.StartedAt)
	if err != nil {
		return dbq.EndActionParams{}, at, err
	}
	end := dbq.EndActionParams{
		State: c.State, ExitCode: int32(c.ExitCode), Reason: c.Reason, //nolint:gosec // it came in 32 bits
		Output: c.Output, OutputCut: c.Cut || c.Size > 0 && c.Output == "",
	}
	if c.State == events.CommandUnknown || c.State == string(space.ProcessLost) {
		end.State = StateUnknown
	}
	return end, at, nil
}

// Entry is something an agent did in a Space, as the user sees it.
type Entry struct {
	ID    int64
	Agent uuid.UUID
	Kind  string
	// What is the command or the path; Cut says that it was longer.
	What string
	Cut  bool
	// State is one of internal/space's or of space_log's own.
	State     string
	ExitCode  int
	StartedAt time.Time
	EndedAt   *time.Time

	// The rest is not in a list.
	Directory string
	Input     bool
	Reason    string
	Output    string
	OutputCut bool
	// Room is where it was done from, and Topic what that is called; nil in
	// the agent's own conversation with the user.
	Room  *uuid.UUID
	Topic string
}

// Log is a page of what was done in a Space, the newest first.
type Log struct {
	Entries []Entry
	// More says that there are older ones.
	More bool
	// Agents are all that did something there.
	Agents []uuid.UUID
}

const logPage = 50

// ReadLog returns what agents did in a Space, or what one of them did: what is
// older than the entry before, unless that is 0.
func ReadLog(ctx context.Context, pool *pgxpool.Pool, in uuid.UUID, agent *uuid.UUID, before int64) (Log, error) {
	q := dbq.New(pool)
	if _, err := q.GetSpace(ctx, in); errors.Is(err, pgx.ErrNoRows) {
		return Log{}, space.ErrNotFound
	} else if err != nil {
		return Log{}, fmt.Errorf("look up a Space: %w", err)
	}
	rows, err := q.ListActions(ctx, dbq.ListActionsParams{SpaceID: in, AgentID: agent, Before: before, Most: logPage + 1})
	if err != nil {
		return Log{}, fmt.Errorf("list what was done in a Space: %w", err)
	}
	out := Log{More: len(rows) > logPage}
	for _, r := range rows[:min(len(rows), logPage)] {
		out.Entries = append(out.Entries, Entry{
			ID: r.ID, Agent: r.AgentID, Kind: r.Kind, What: line(r.What, maxCommand), State: r.State, ExitCode: int(r.ExitCode), StartedAt: r.StartedAt, EndedAt: r.EndedAt,
		})
	}
	if out.Agents, err = q.ListActors(ctx, in); err != nil {
		return Log{}, fmt.Errorf("list who did something in a Space: %w", err)
	}
	return out, nil
}

// ErrNoEntry means that there is no such entry, or not any more.
var ErrNoEntry = errors.New("no such entry")

// ReadEntry returns all that is known of one thing that was done.
func ReadEntry(ctx context.Context, pool *pgxpool.Pool, id int64) (Entry, error) {
	r, err := dbq.New(pool).GetAction(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, ErrNoEntry
	}
	if err != nil {
		return Entry{}, fmt.Errorf("read what was done in a Space: %w", err)
	}
	l := r.SpaceLog
	e := Entry{
		ID: l.ID, Agent: l.AgentID, Kind: l.Kind, What: l.What, Cut: l.Cut, State: l.State, ExitCode: int(l.ExitCode), StartedAt: l.StartedAt, EndedAt: l.EndedAt,
		Directory: l.Directory, Input: l.Input, Reason: l.Reason, Output: l.Output, OutputCut: l.OutputCut,
	}
	if !r.Main {
		e.Room, e.Topic = &r.ConversationID, r.Topic
	}
	return e, nil
}
