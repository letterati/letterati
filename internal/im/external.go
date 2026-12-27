package im

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// Somebody who writes to an account and is not the user with whom it is paired. They
// are not told anything by the core, whatever becomes of what they write: not that it
// was refused, nor that a file did not get through, nor that the agent is paused.

// fetchExternal is fetch for them. Who may talk with the agent is asked before anything
// is: of those who may not, nothing but the names of files is taken in. Of the others it is
// what is taken in of the user, and a file that does not get here is named.
func (s *Service) fetchExternal(ctx context.Context, log *slog.Logger, q *dbq.Queries, from source, m taken) (taken, bool, error) {
	r := from.r
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil || a.GoodbyeAt != nil {
		return m, false, err
	}
	open, chat, err := rooms.OpenTo(ctx, s.Pool, r.AgentID, r.Platform, keyOfPerson(m.From))
	if err != nil {
		return m, false, err
	}
	return s.fetchFor(ctx, log, from, m, open, chat)
}

// fetchFor takes in the files of somebody who is not told what becomes of them, for a
// conversation. Those that do not get here are named, and all of them unless open.
func (s *Service) fetchFor(ctx context.Context, log *slog.Logger, from source, m taken, open bool, conversation uuid.UUID) (taken, bool, error) {
	for _, f := range m.Files[:min(len(m.Files), events.MaxFiles)] {
		if open {
			instead, err := s.add(ctx, log, from, &m, f)
			if err != nil {
				return m, false, err
			}
			if instead == "" {
				continue
			}
		}
		one := events.NamedFile{Voice: f.Voice}
		if f.Sticker != nil {
			m.named = append(m.named, events.NamedFile{Sticker: true, Emoji: f.Sticker.Emoji})
			continue
		}
		if f.Name != "" {
			one.Name = events.FileName(f.Name)
		}
		m.named = append(m.named, one)
	}
	if open {
		m.emoji = s.pictures(ctx, log, from, m.Text)
	}
	if len(m.Files) == 1 && m.Files[0].Voice && len(m.files) == 1 {
		return s.listen(ctx, m, conversation)
	}
	return m, true, nil
}

func keyOfPerson(p Person) string { return cmp.Or(p.Key, p.ID) }

// hearExternal is hear for them. After a goodbye nothing is taken in, as from the user;
// an agent that is paused finds it later.
func (s *Service) hearExternal(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, m taken) error {
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil || a.GoodbyeAt != nil {
		return err
	}
	reply, err := repliedTo(ctx, q, r, m)
	if err != nil {
		return err
	}
	return rooms.Hear(ctx, tx, rooms.Heard{
		Agent: r.AgentID, Via: s.via(r), Key: keyOfPerson(m.From), Peer: m.From.ID, Name: m.From.Name, Handle: m.From.Handle,
		Text: m.Text, Files: m.files, Named: m.named, Stickers: m.stickers, Emoji: m.emoji, Voice: m.voice, Unshown: m.Other, ForwardedFrom: originOf(r, m.Forwarded), ReplyTo: reply, Request: keyOf(r, m.ID), At: m.At,
	}, s.Clock.Now())
}

// RoutePrivate is where something goes that an agent says in a private chat, in the
// transaction that says it. Via is nil when it cannot go there: Why says why.
func (s *Service) RoutePrivate(ctx context.Context, tx pgx.Tx, c rooms.PrivateChat) (Route, error) {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return Route{}, err
	}
	r, err := s.find(ctx, q, c.Agent, c.Platform)
	if errors.Is(err, ErrNone) {
		return Route{Why: WhyDisconnected, Platform: c.PlatformName}, nil
	}
	if err != nil {
		return Route{}, err
	}
	via := s.via(r)
	if r.PeerID == nil {
		return Route{Why: WhyUnpaired, Platform: via.Name}, nil
	}
	return Route{Via: &via, Platform: via.Name, Stuck: r.Problem != "", account: r.ID, agent: c.Agent, peer: &c.Peer}, nil
}

// Watched reports whether the user has a private chat open now. Right after a start of
// the core it waits until that is known.
func (s *Service) Watched(ctx context.Context, chat uuid.UUID) (bool, error) {
	if err := s.Presence.Wait(ctx); err != nil {
		return false, err
	}
	return s.Presence.At(chat), nil
}

// notThere tells an agent that something it said to somebody did not get there, in the
// private chat with them.
func (s *Service) notThere(ctx context.Context, tx pgx.Tx, q *dbq.Queries, event int64, request string, about events.IM) error {
	member, err := q.WhoSaid(ctx, event)
	if err != nil {
		return fmt.Errorf("who said %d: %w", event, err)
	}
	return rooms.NotArrived(ctx, tx, member, request, about, s.Clock.Now())
}
