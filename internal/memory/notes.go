package memory

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
)

// What an agent keeps about somebody it has a private chat with is one text for each
// of them. It stands before the agent in that chat and in no other, where it can be
// read only on purpose, from the main conversation. It has a table of its own, so that
// no reading of the list and the documents ever comes upon it, nor this upon those.

// Notes is what an agent keeps about one person after one change.
type Notes struct {
	Person uuid.UUID
	// Chat is their private chat. Name and Handle are what they are called there, and
	// Platform is where that is. Only AllNotes tells these.
	Chat                   uuid.UUID
	Name, Handle, Platform string

	Version int
	Text    string
	At      time.Time
}

// NotesOn is what an agent keeps about somebody; empty when that is nothing.
func NotesOn(ctx context.Context, q dbq.DBTX, agent, person uuid.UUID) (string, error) {
	n, err := latestNotes(ctx, q, agent, person)
	return n.Text, err
}

func latestNotes(ctx context.Context, q dbq.DBTX, agent, person uuid.UUID) (dbq.PersonMemory, error) {
	n, err := dbq.New(q).LatestNotes(ctx, dbq.LatestNotesParams{AgentID: agent, PersonID: person})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return n, fmt.Errorf("read the notes on %s: %w", person, err)
	}
	return n, nil
}

// EditNotes changes what an agent keeps about somebody, as Edit does with a document.
// Name in the change is what they are called.
func EditNotes(ctx context.Context, tx pgx.Tx, person uuid.UUID, c Change) (Result, error) {
	was, err := latestNotes(ctx, tx, c.Agent, person)
	if err != nil {
		return Result{}, err
	}
	text, res := replace(was.Text, scrub(c.Old), scrub(c.New), Result{About: c.Name, Max: MaxDocument})
	if res.Refused {
		return res, nil
	}
	if err := dbq.New(tx).InsertNotes(ctx, dbq.InsertNotesParams{
		AgentID: c.Agent, PersonID: person, Version: was.Version + 1, Text: text, Step: c.Step, Now: c.At,
	}); err != nil {
		return Result{}, fmt.Errorf("write the notes on %s: %w", person, err)
	}
	return res, nil
}

// ReadNotes shows what an agent keeps about somebody, from a line on.
func ReadNotes(ctx context.Context, q dbq.DBTX, agent, person uuid.UUID, name string, start int) (Result, error) {
	n, err := latestNotes(ctx, q, agent, person)
	if err != nil {
		return Result{}, err
	}
	if n.Text == "" {
		return Result{Say: "notes_none", About: name}, nil
	}
	res := read(n.Text, "", max(start, 1))
	res.About = name
	return res, nil
}

// AllNotes are what an agent keeps about each person now, also where that is nothing
// any more: what it changed last comes first.
func AllNotes(ctx context.Context, q dbq.DBTX, agent uuid.UUID) ([]Notes, error) {
	rows, err := dbq.New(q).CurrentNotes(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the notes of agent %s: %w", agent, err)
	}
	out := make([]Notes, len(rows))
	for i, r := range rows {
		out[i] = Notes{Person: r.PersonID, Chat: r.ConversationID, Name: r.Topic, Handle: r.Handle, Platform: r.PlatformName, Version: int(r.Version), Text: r.Text, At: r.CreatedAt}
	}
	return out, nil
}

// NotesVersions are all there were on somebody, the newest first.
func NotesVersions(ctx context.Context, q dbq.DBTX, agent, person uuid.UUID) ([]Notes, error) {
	rows, err := dbq.New(q).NotesVersions(ctx, dbq.NotesVersionsParams{AgentID: agent, PersonID: person})
	if err != nil {
		return nil, fmt.Errorf("read the versions of the notes on %s: %w", person, err)
	}
	out := make([]Notes, len(rows))
	for i, r := range rows {
		out[i] = Notes{Person: r.PersonID, Version: int(r.Version), Text: r.Text, At: r.CreatedAt}
	}
	return out, nil
}
