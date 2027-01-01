package wake

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// What the user sends as a text stands before the agent together with their message, so that
// long words which the page made a file of are read like any others. That is so for the user
// alone, wherever they say it: of a file from anybody else the agent is told only that it is
// there, and it opens that itself when it wants to.
//
// No transaction waits for the storage, so the texts are read before the one in which the
// agent hears of the message, and written down in it.

const (
	// maxTexts is how many characters the texts of one message may have together to be there
	// in full: pages of notes or a short log, and no more than half of what read_attachment
	// shows at once.
	maxTexts = 10_000
	// readWithin is how long the storage has for them. An agent waits for its answer rather
	// than the user.
	readWithin = 10 * time.Second
)

// readTexts reads the texts that the user sent with what waits in the inbox.
func (w *wake) readTexts() error {
	q := dbq.New(w.r.Pool)
	inbox, err := q.Inbox(w.ctx, dbq.InboxParams{MemberID: w.agent.Member, Now: w.r.Clock.Now()})
	if err != nil {
		return err
	}
	unread, err := w.unread(q, inbox)
	if err != nil || len(unread) == 0 {
		return err
	}
	ctx, over := context.WithTimeout(w.ctx, readWithin)
	defer over()
	if w.texts == nil {
		w.texts = map[int64]map[int64]timeline.FileText{}
	}
	for event, some := range unread {
		left, read := maxTexts, map[int64]timeline.FileText{}
		for _, f := range some {
			text, err := spacetools.Begin(ctx, w.r.Files, f, left)
			if w.ctx.Err() != nil {
				return w.ctx.Err()
			}
			if err != nil {
				// The agent is told of the file as of any other, and can still open it.
				w.r.Log.Error("a text that the user sent cannot be had", "file", f.ID, "err", err)
				continue
			}
			if text == nil {
				continue
			}
			if text.Shown == 0 {
				left = max(left-utf8.RuneCountInString(text.Text), 0)
			}
			read[f.Number] = *text
		}
		w.texts[event] = read
	}
	return nil
}

// unread are the files of the user's messages that nobody has looked into yet, by the event.
func (w *wake) unread(q *dbq.Queries, inbox []dbq.InboxRow) (map[int64][]events.File, error) {
	var out map[int64][]events.File
	var user uuid.UUID
	for _, d := range inbox {
		if _, read := w.texts[d.Event.ID]; read || d.Author == nil {
			continue
		}
		var some []events.File
		switch e := events.FromRow(d.Event, nil); e.Kind {
		case events.KindMessage:
			var m events.Message
			if err := e.Decode(&m); err != nil {
				return nil, err
			}
			some = m.Files
		case events.KindEdited:
			var m events.Edited
			if err := e.Decode(&m); err != nil {
				return nil, err
			}
			if !m.SameFiles { // the agent was shown those with the message
				some = m.Files
			}
		}
		var texts []events.File
		for _, f := range some {
			if f.Width == 0 && f.Voice == "" && f.Sticker == nil {
				texts = append(texts, f)
			}
		}
		if len(texts) == 0 {
			continue
		}
		if user == uuid.Nil {
			var err error
			if user, err = q.UserID(w.ctx); err != nil {
				return nil, err
			}
		}
		if *d.Author != user {
			continue
		}
		if out == nil {
			out = map[int64][]events.File{}
		}
		out[d.Event.ID] = texts
	}
	return out, nil
}

// untilUnread leaves out what came in since readTexts, from the first message on that has
// a text: as with whatever comes a moment later, the agent hears of it the next time it looks.
func (w *wake) untilUnread(tx pgx.Tx, inbox []dbq.InboxRow) ([]dbq.InboxRow, error) {
	unread, err := w.unread(dbq.New(tx), inbox)
	if err != nil {
		return nil, err
	}
	for i, d := range inbox {
		if _, is := unread[d.Event.ID]; is {
			return inbox[:i], nil
		}
	}
	return inbox, nil
}
