package rooms

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// ReplyTo is the message that something said is a reply to, as whoever takes it in
// knows it: by its event, which is looked up, and otherwise by what a platform sent
// along of it.
type ReplyTo struct {
	Event int64
	// Text is how the message begins, or, with Part, what was picked out of it.
	Text string
	Part bool
	// Own says that whoever replies had said that too, and System that Letterati said
	// it on a platform. With neither it is the agent's.
	Own, System   bool
	ForwardedFrom *events.Origin
	// From is who said it in a group, on Platform, where that is known; nil otherwise.
	From     *Speaker
	Platform string
}

// message is one of a conversation, by its event, for a reply to it; nil when there is
// none with that number, or it is nothing that somebody said to others there.
func message(ctx context.Context, q dbq.DBTX, conversation uuid.UUID, event int64) (*events.Reply, error) {
	e, by, err := messageIn(ctx, q, conversation, event)
	if err != nil || e == nil {
		return nil, err
	}
	return events.ReplyTo(*e, by)
}

// messageIn is a message of a conversation as it is now, and the member who said it; nil when
// there is none with that number.
func messageIn(ctx context.Context, q dbq.DBTX, conversation uuid.UUID, event int64) (*events.Event, uuid.UUID, error) {
	row, err := dbq.New(q).MessageIn(ctx, dbq.MessageInParams{ConversationID: conversation, ID: event})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, uuid.Nil, nil
	}
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("read message %d: %w", event, err)
	}
	by := uuid.Nil
	if row.AuthorID != nil {
		by = *row.AuthorID
	}
	now := []events.Event{events.FromRow(row, nil)}
	_, err = events.Now(ctx, q, now)
	return &now[0], by, err
}

// replied is what a member says that something is a reply to. A message that is not
// found does not keep the words from being said: what is known of it is kept.
func (p place) replied(ctx context.Context, q dbq.DBTX, to *ReplyTo, by uuid.UUID) (*events.Reply, error) {
	if to == nil {
		return nil, nil
	}
	var found *events.Reply
	var err error
	if to.Event != 0 {
		if found, err = message(ctx, q, p.ID, to.Event); err != nil {
			return nil, err
		}
	}
	if found == nil {
		found = &events.Reply{System: to.System, Text: to.Text, Part: to.Part, ForwardedFrom: to.ForwardedFrom}
		switch agents := p.agents(); {
		case to.System || to.Text == "":
		case to.Own:
			found.By = by
		case p.group:
			// There are others there: that the platform does not say who it was does not make
			// it the agent, also where it is the only one.
			if found.By, err = p.whose(ctx, q, to.Platform, to.From); err != nil {
				return nil, err
			}
		case len(agents) == 1:
			found.By = agents[0]
		}
	} else if to.Part {
		found.Text, found.Part = to.Text, true
	}
	found.Clean()
	return found, nil
}

// answers is whom a reply is for where several are: whoever said what it is a reply to,
// if they are still there and can be spoken to; Nil otherwise.
func (p place) answers(r *events.Reply, by uuid.UUID) uuid.UUID {
	if r == nil || r.By == uuid.Nil || r.By == by {
		return uuid.Nil
	}
	for _, m := range p.others() {
		if m.ID == r.By {
			return m.ID
		}
	}
	return uuid.Nil
}

// with adds to those that something is for whoever said what it is a reply to: they are
// spoken to, as if named.
func (p place) with(named []uuid.UUID, quoted []*events.Reply, by uuid.UUID) []uuid.UUID {
	for _, r := range quoted {
		if one := p.answers(r, by); one != uuid.Nil && !slices.Contains(named, one) {
			named = append(named, one)
		}
	}
	return named
}

// Replied is the message with a number in the conversation the agent is in, for a reply
// to it, or what to answer when there is none. What was whispered is not to be replied to
// aloud: whoever hears that does not see the whisper.
func (c Call) Replied(ctx context.Context, q dbq.DBTX, number int64, whisper bool) (*events.Reply, *Result, error) {
	r, err := message(ctx, q, c.Conversation, number)
	if err != nil {
		return nil, nil, err
	}
	if r != nil && r.Whisper {
		// In a group there are whispers that the agent knows nothing of, and is told nothing.
		found, err := dbq.New(q).MayFind(ctx, dbq.MayFindParams{EventID: number, AgentID: c.Agent})
		if err != nil {
			return nil, nil, fmt.Errorf("who may see message %d: %w", number, err)
		}
		if !found {
			r = nil
		}
	}
	switch {
	case r == nil:
		return nil, &Result{Say: "reply_unknown", Refused: true, Number: number}, nil
	case r.Whisper && !whisper:
		return nil, &Result{Say: "reply_whispered", Refused: true, Number: number}, nil
	}
	return r, nil, nil
}
