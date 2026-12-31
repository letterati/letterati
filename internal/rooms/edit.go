package rooms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// Whoever sent a message on a platform can change what it says. That is an event each time
// (events.Edited), for the pages and for what is looked up later. An agent that has read the
// message is told of it with the next thing that wakes it, since what it read stays before it
// as it was. As long as none has, the message itself says what it says now, and nobody has to
// be told.

// Edited is what a message says now, as an agent's account was told of it.
type Edited struct {
	Via events.Via
	// Message is the event of the message. Whoever sent it is the only one who can change it.
	Message int64
	Text    string
	// Files, Named and Emoji are as in Heard.
	Files []uuid.UUID
	Named []events.NamedFile
	Emoji []events.File
	// Apart is that of the group it is in. What another account is given later is known by
	// its words there to be the same message, so these stay.
	Apart bool
	// Request makes it count once for the account, and begins with Account as all that
	// the account is given does.
	Request, Account string
	At               time.Time
}

// EditedThere writes down that somebody changed a message on a platform. Nobody wakes for it.
func EditedThere(ctx context.Context, tx pgx.Tx, m Edited, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	if known, err := q.HasEvent(ctx, m.Request); err != nil || known {
		return err
	}
	where, err := q.WhereSaid(ctx, m.Message)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("where message %d is: %w", m.Message, err)
	}
	p, err := enter(ctx, tx, where)
	if err != nil {
		return err
	}
	row, author, err := messageIn(ctx, tx, p.ID, m.Message)
	if err != nil || row == nil {
		return err
	}
	var was events.Message
	if err := row.Decode(&was); err != nil {
		return err
	}
	if was.Via == nil || was.Whisper || slices.ContainsFunc(p.members, func(o dbq.MembersOfRow) bool { return o.ID == author && o.Kind == kindAgent }) {
		return nil // it was not said there
	}
	if slices.ContainsFunc(was.Files, func(f events.File) bool { return f.Voice != "" }) {
		return nil // what was said aloud cannot be told from what stands below it
	}
	edits, err := q.EditsOf(ctx, m.Message)
	if err != nil {
		return fmt.Errorf("how message %d was edited: %w", m.Message, err)
	}
	if len(edits) > 0 {
		var last events.Edited
		if err := events.FromRow(edits[0].Event, nil).Decode(&last); err != nil {
			return err
		}
		if last.At.After(m.At) || last.At.Equal(m.At) && !strings.HasPrefix(edits[0].Event.RequestID, m.Account) {
			return nil // another account was told of this one, or of a later one, before
		}
	}

	is := events.Edited{Text: clip(m.Text), Emoji: m.Emoji, Via: &m.Via, At: m.At}
	if is.Files, is.Named, is.SameFiles, err = m.files(ctx, tx, was); err != nil {
		return err
	}
	if is.SameFiles && is.Text == was.Text || is.Text == "" && len(is.Files)+len(is.Named) == 0 {
		return nil // platforms also tell of what nobody sees, such as a preview of a link
	}
	of, err := events.ReplyTo(*row, author)
	if err != nil {
		return err
	}
	is.Of = *of
	n := events.New{RequestID: m.Request, Kind: events.KindEdited, Conversation: p.ID, Author: author, Payload: is, At: now}
	if now.Sub(m.At) > late {
		n.At = m.At
	}
	if n.TZ, err = q.UserZone(ctx); err != nil {
		return err
	}
	id, _, err := events.Record(ctx, tx, n)
	if err != nil {
		return err
	}
	told, err := q.ToldOf(ctx, m.Message)
	if err != nil {
		return fmt.Errorf("who was told of message %d: %w", m.Message, err)
	}
	if done, err := m.rewrite(ctx, tx, was, is, edits); err != nil || done {
		return err
	}
	there := p.agents()
	if p.group && len(there) == 0 {
		return q.TrimGroup(ctx, dbq.TrimGroupParams{ConversationID: p.ID, Most: maxUnheard})
	}
	for _, member := range there {
		if p.shut || !slices.Contains(told, member) {
			continue
		}
		if err := events.Deliver(ctx, tx, id, member); err != nil {
			return err
		}
	}
	return nil
}

// files are those that the message has now, and whether it had them before. They were fetched
// again to know that; where that did not work they count as the same.
func (m Edited) files(ctx context.Context, tx pgx.Tx, was events.Message) ([]events.File, []events.NamedFile, bool, error) {
	if len(m.Files) == 0 {
		if len(was.Files) > 0 {
			return was.Files, was.Named, true, nil
		}
		return nil, m.Named, slices.Equal(m.Named, was.Named), nil
	}
	had := make([]uuid.UUID, len(was.Files))
	for i, f := range was.Files {
		had[i] = f.ID
	}
	same, err := dbq.New(tx).AreSameFiles(ctx, dbq.AreSameFilesParams{Was: had, Came: m.Files})
	if err != nil {
		return nil, nil, false, fmt.Errorf("whether message %d has other files: %w", m.Message, err)
	}
	if same {
		return was.Files, was.Named, true, nil // nobody clears away what was sent, but these
	}
	files, err := take(ctx, tx, m.Files, nil, "")
	return files, m.Named, false, err
}

// rewrite has what the agents wait to be told say what the message says now, and reports
// whether that was possible: the message itself or, once any has read that, the edit that
// they were to be told of last. It must not have been read either.
func (m Edited) rewrite(ctx context.Context, tx pgx.Tx, was events.Message, is events.Edited, edits []dbq.EditsOfRow) (bool, error) {
	on, payload := m.Message, any(is.In(was))
	if i := slices.IndexFunc(edits, func(e dbq.EditsOfRow) bool { return e.Told }); i >= 0 {
		var last events.Edited
		if err := events.FromRow(edits[i].Event, nil).Decode(&last); err != nil {
			return false, err
		}
		is.Of, is.SameFiles = last.Of, is.SameFiles && last.SameFiles
		on, payload = edits[i].Event.ID, is
	} else if m.Apart {
		return false, nil
	}
	q := dbq.New(tx)
	if held, err := q.HoldToldOf(ctx, on); err != nil || !held {
		return false, err
	}
	if read, err := q.IsTakenIn(ctx, on); err != nil || read {
		return false, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	return true, q.SetPayload(ctx, dbq.SetPayloadParams{ID: on, Payload: raw})
}
