package im

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/rooms"
)

// edited takes in that somebody changed a message. As with a reaction, nobody is answered,
// and what is about a message that is not known here is dropped.
func (s *Service) edited(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, m taken) error {
	if r.PeerID == nil {
		return nil
	}
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil || a.GoodbyeAt != nil {
		return err
	}
	message, err := knownBy(ctx, q, r, m.In, m.Edited)
	if err != nil || message == 0 {
		return err
	}
	now := s.Clock.Now()
	if !m.From.Bot && *r.PeerID == m.From.ID {
		at := now
		if m.At.Before(now) {
			at = m.At
		}
		s.Presence.Elsewhere(at) // as with a reaction
	}
	return rooms.EditedThere(ctx, tx, rooms.Edited{
		Via: s.via(r), Message: message, Text: m.Text, Files: m.files, Named: m.named, Emoji: m.emoji, Apart: m.In != nil && m.In.Apart,
		Request: keyOf(r, m.ID), Account: keyOf(r, ""), At: m.At,
	}, now)
}

// editedWith has what a message has now with its files and the pictures of its custom emoji.
// The files are fetched again, since no platform says whether they are others; those of
// somebody who may not talk here are not, as when they came. Neither is a voice message, which
// cannot be changed.
func (s *Service) editedWith(ctx context.Context, log *slog.Logger, from source, m Incoming) (taken, error) {
	out, r := taken{Incoming: m}, from.r
	if r.PeerID == nil || len(m.Files) == 1 && m.Files[0].Voice {
		return out, nil
	}
	on, err := knownBy(ctx, dbq.New(s.Pool), r, m.In, m.Edited)
	if err != nil || on == 0 {
		return out, err
	}
	open := true
	if m.In != nil {
		open, _, err = rooms.GroupOpen(ctx, s.Pool, r.Platform, m.In.ID)
	} else if *r.PeerID != m.From.ID {
		open, _, err = rooms.OpenTo(ctx, s.Pool, r.AgentID, r.Platform, keyOfPerson(m.From))
	}
	if err != nil {
		return out, err
	}
	out, _, err = s.fetchFor(ctx, log, from, out, open, uuid.Nil)
	return out, err
}
