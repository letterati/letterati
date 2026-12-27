// Package notices keeps what went wrong and the user has to know of, and who may log in,
// for the administration to show. No agent is told of any of it. What is said of it on a
// messaging platform is for internal/im to decide and to say: here it is only written
// down that something was sent.
//
// To write one must never be in the way of what it tells of: it asks nobody but the
// database, and when that fails, only the log has it.
package notices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
)

const (
	// Window is for how long the same thing is one notice, from when it was first.
	Window = 6 * time.Hour
	// shown is how many the page has.
	shown = 100
	// Passing that is noted again within pause has not stopped in between, and the user is
	// reminded of one that has gone on for tooLong.
	pause   = 10 * time.Minute
	tooLong = 30 * time.Minute
)

// The kinds there are, as the table has them.
const (
	Unanswered = "unanswered"
	Defect     = "defect"
	File       = "file"
	Machine    = "machine"
	Passing    = "passing"
	Passkey    = "passkey"
)

// What Details.What says, by the kind.
const (
	// Of a defect: a wake failed, or it did while a tool was at work, or what the model
	// wrote was cut off again and again.
	Wake = "wake"
	Tool = "tool"
	Cut  = "cut"
	// Of a file: the platform does not give out one of its size, or Letterati does not
	// take it, or it could not be fetched.
	PlatformLimit = "platform_limit"
	OwnLimit      = "own_limit"
	NotFetched    = "not_fetched"
	// Of a machine: what did not work.
	Stopping = "stopping"
	Deleting = "deleting"
	// Of a passkey, which Details.Name names.
	Added   = "added"
	Deleted = "deleted"
)

// Notice is one to be written down. What does not apply is empty.
type Notice struct {
	Kind         string
	Agent, Space uuid.UUID
	// Between are the two conversations of Passing.
	Between [2]uuid.UUID
	// Passkey is that of the kind of the same name. Each is something else: that a second
	// one was added must not look as the first again.
	Passkey uuid.UUID
	Details Details
	Sent    Sent
	// Remind sends the user a word of Passing that does not stop. It is asked again each
	// time, with when that began, and is to do it once for each.
	Remind func(ctx context.Context, tx pgx.Tx, since time.Time) (Sent, error)
}

// subject is the same for what counts as the same thing.
func (n Notice) subject() string {
	if n.Kind == Passkey {
		return fmt.Sprint(n.Kind, n.Passkey, n.Details.What)
	}
	return fmt.Sprint(n.Kind, n.Agent, n.Space, n.Between, n.Details.What, n.Details.Tool, n.Details.Platform)
}

// Sent is something that was sent to the user on a messaging platform, or is about to
// be: its id in im_outgoing, and what the platform is called.
type Sent struct {
	ID       int64
	Platform string
}

// Details are what there is to know besides. They are shown, and so they have none of an
// error's own words: see Of.
type Details struct {
	What string `json:"what,omitempty"`
	// Platform is where a file came from.
	Platform string `json:"platform,omitempty"`
	Passes   int    `json:"passes,omitempty"`
	// Error is what kind of error it was.
	Error string `json:"error,omitempty"`
	// ErrorID is what the log has all of it by.
	ErrorID string `json:"error_id,omitempty"`
	// Provider is that of a model, and Name what the user calls it, or a passkey.
	Provider  string   `json:"provider,omitempty"`
	Name      string   `json:"name,omitempty"`
	Status    int      `json:"status,omitempty"`
	Code      string   `json:"code,omitempty"`
	Request   string   `json:"request,omitempty"`
	Tool      string   `json:"tool,omitempty"`
	Workspace string   `json:"workspace,omitempty"`
	Trace     []string `json:"trace,omitempty"`
}

// Box keeps the notices.
type Box struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	log   *slog.Logger
	bell  *bell.Bell
}

// New returns a box.
func New(pool *pgxpool.Pool, c clock.Clock, log *slog.Logger, b *bell.Bell) *Box {
	return &Box{pool: pool, clock: c, log: log, bell: b}
}

// Post writes one down by itself. A nil box keeps none.
func (b *Box) Post(ctx context.Context, n Notice) {
	if b != nil {
		b.PostIn(ctx, b.pool, n)
	}
}

// PostIn writes one down together with what else a transaction does. That goes on
// whatever becomes of the notice.
func (b *Box) PostIn(ctx context.Context, db interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}, n Notice) {
	if b == nil {
		return
	}
	if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return b.put(ctx, tx, n) }); err != nil {
		b.log.Error("write down a notice", "kind", n.Kind, "err", err)
		return
	}
	b.bell.Ring()
}

func (b *Box) put(ctx context.Context, tx pgx.Tx, n Notice) error {
	details, err := json.Marshal(n.Details)
	if err != nil {
		return err
	}
	// Whichever of the two something was passed on from.
	if bytes.Compare(n.Between[0][:], n.Between[1][:]) > 0 {
		n.Between[0], n.Between[1] = n.Between[1], n.Between[0]
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	q, now, subject := dbq.New(tx), b.clock.Now(), n.subject()
	var going *time.Time
	if n.Kind == Passing {
		since, err := q.GoingSince(ctx, dbq.GoingSinceParams{Subject: subject, After: now.Add(-pause)})
		if errors.Is(err, pgx.ErrNoRows) {
			since = &now
		} else if err != nil {
			return err
		}
		if going = since; n.Remind != nil && now.Sub(*going) >= tooLong {
			if n.Sent, err = n.Remind(ctx, tx, *going); err != nil {
				return err
			}
		}
	}
	// Whoever does this at the same time waits here or at the next, and then finds the
	// one that was put there first.
	if err := q.CloseNotice(ctx, dbq.CloseNoticeParams{Subject: subject, Before: now.Add(-Window)}); err != nil {
		return err
	}
	p := dbq.PutNoticeParams{
		ID: id, Kind: n.Kind, Subject: subject, Now: now, AgentID: known(n.Agent), SpaceID: known(n.Space),
		ConversationID: known(n.Between[0]), OtherConversationID: known(n.Between[1]), Details: details, GoingSince: going, PlatformName: n.Sent.Platform,
	}
	if n.Sent.ID != 0 {
		p.OutgoingID = &n.Sent.ID
	}
	return q.PutNotice(ctx, p)
}

func known(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// Listed is a notice with what became of what it names.
type Listed struct {
	dbq.ListNoticesRow
	Details Details
}

// List returns the latest, the last one first.
func (b *Box) List(ctx context.Context) ([]Listed, error) {
	rows, err := dbq.New(b.pool).ListNotices(ctx, shown)
	if err != nil {
		return nil, fmt.Errorf("list the notices: %w", err)
	}
	out := make([]Listed, len(rows))
	for i, r := range rows {
		out[i].ListNoticesRow = r
		if err := json.Unmarshal(r.Notice.Details, &out[i].Details); err != nil {
			return nil, fmt.Errorf("read notice %s: %w", r.Notice.ID, err)
		}
	}
	return out, nil
}

// Standing returns a number that is another one after every notice, and whether there is
// one that the user has not seen.
func (b *Box) Standing(ctx context.Context) (revision int64, unseen bool, err error) {
	s, err := dbq.New(b.pool).NoticesStanding(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("how it stands with the notices: %w", err)
	}
	return s.Revision, s.Unseen, nil
}

// See says that the user has these before them, all that the page shows.
func (b *Box) See(ctx context.Context, ids []uuid.UUID) error {
	n, err := dbq.New(b.pool).SeeNotices(ctx, ids)
	if err != nil {
		return fmt.Errorf("see the notices: %w", err)
	}
	if n > 0 {
		b.bell.Ring()
	}
	return nil
}
