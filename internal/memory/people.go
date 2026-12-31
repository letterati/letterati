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
// no reading of the private memory and the notes ever comes upon it, nor this upon those.

// Person is what an agent keeps about one person after one change.
type Person struct {
	Person uuid.UUID
	// Chat is their private chat. Name and Handle are what they are called there, and
	// Platform is where that is. Only People tells these.
	Chat                   uuid.UUID
	Name, Handle, Platform string

	Version int
	Text    string
	// Step is as in Version.
	Step int64
	At   time.Time
}

// OnPerson is what an agent keeps about somebody; empty when that is nothing.
func OnPerson(ctx context.Context, q dbq.DBTX, agent, person uuid.UUID) (string, error) {
	n, err := latestOnPerson(ctx, q, agent, person)
	return n.Text, err
}

func latestOnPerson(ctx context.Context, q dbq.DBTX, agent, person uuid.UUID) (dbq.PersonMemory, error) {
	n, err := dbq.New(q).LatestPersonMemory(ctx, dbq.LatestPersonMemoryParams{AgentID: agent, PersonID: person})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return n, fmt.Errorf("read what is kept about %s: %w", person, err)
	}
	return n, nil
}

// EditPerson changes what an agent keeps about somebody, as Edit does with a note.
// Name in the change is what they are called.
func EditPerson(ctx context.Context, tx pgx.Tx, person uuid.UUID, c Change) (Result, error) {
	was, err := latestOnPerson(ctx, tx, c.Agent, person)
	if err != nil {
		return Result{}, err
	}
	text, res := replace(was.Text, scrub(c.Old), scrub(c.New), Result{About: c.Name, Max: MaxNote})
	if res.Refused {
		return res, nil
	}
	if err := dbq.New(tx).InsertPersonMemory(ctx, dbq.InsertPersonMemoryParams{
		AgentID: c.Agent, PersonID: person, Version: was.Version + 1, Text: text, Step: c.Step, Now: c.At,
	}); err != nil {
		return Result{}, fmt.Errorf("write what is kept about %s: %w", person, err)
	}
	return res, nil
}

// ReadPerson shows what an agent keeps about somebody, from a line on.
func ReadPerson(ctx context.Context, q dbq.DBTX, agent, person uuid.UUID, name string, start int) (Result, error) {
	n, err := latestOnPerson(ctx, q, agent, person)
	if err != nil {
		return Result{}, err
	}
	if n.Text == "" {
		return Result{Say: "person_none", About: name}, nil
	}
	res := read(n.Text, "", max(start, 1))
	res.About = name
	return res, nil
}

// People are what an agent keeps about each person now, also where that is nothing
// any more: what it changed last comes first.
func People(ctx context.Context, q dbq.DBTX, agent uuid.UUID) ([]Person, error) {
	rows, err := dbq.New(q).CurrentPersonMemories(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read what agent %s keeps about people: %w", agent, err)
	}
	out := make([]Person, len(rows))
	for i, r := range rows {
		out[i] = Person{Person: r.PersonID, Chat: r.ConversationID, Name: r.Topic, Handle: r.Handle, Platform: r.PlatformName, Version: int(r.Version), Text: r.Text, Step: r.Step, At: r.CreatedAt}
	}
	return out, nil
}

// PersonVersions are all there were on somebody, the newest first.
func PersonVersions(ctx context.Context, q dbq.DBTX, agent, person uuid.UUID) ([]Person, error) {
	rows, err := dbq.New(q).PersonMemoryVersions(ctx, dbq.PersonMemoryVersionsParams{AgentID: agent, PersonID: person})
	if err != nil {
		return nil, fmt.Errorf("read the versions of what is kept about %s: %w", person, err)
	}
	out := make([]Person, len(rows))
	for i, r := range rows {
		out[i] = Person{Person: r.PersonID, Version: int(r.Version), Text: r.Text, Step: r.Step, At: r.CreatedAt}
	}
	return out, nil
}
