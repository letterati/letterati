package rooms

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// ErrPlaced means that a room works elsewhere, for good.
var ErrPlaced = errors.New("the room has a place already, and it does not change")

// Place is where a room works: a directory, by its absolute path, in a Space.
type Place struct {
	// Space is Nil where none was chosen, or, of a room that has a place, where it was
	// deleted since.
	Space uuid.UUID
	// Name is what the Space is called. Only List says so.
	Name      string
	Directory string
}

// Coming is a coding agent that comes into a room. Whoever brings one has found out
// before that it can work there.
type Coming struct {
	ID uuid.UUID
	// Place becomes the room's when it has none, and has to be the same when it does.
	Place Place
	// Make writes it down under that id, in the transaction that brings it.
	Make func(pgx.Tx) error
}

// put says where the room works from now on, unless nothing is said. It is
// ErrPlaced when that is somewhere else already, and ErrNobody when the Space is gone.
func (p *place) put(ctx context.Context, tx pgx.Tx, at Place) error {
	if at.Space == uuid.Nil {
		return nil
	}
	if p.SpaceID != nil {
		if *p.SpaceID == at.Space && p.Directory == at.Directory {
			return nil
		}
		return ErrPlaced
	}
	n, err := dbq.New(tx).PlaceRoom(ctx, dbq.PlaceRoomParams{ID: p.ID, SpaceID: at.Space, Directory: at.Directory})
	if err != nil {
		return fmt.Errorf("where room %s works: %w", p.ID, err)
	}
	if n == 0 {
		return ErrNobody
	}
	p.SpaceID, p.Directory = &at.Space, at.Directory
	return nil
}

// SetPlace says where a room works, once. The same again changes nothing. Where the
// Space was deleted since, a coding agent that is still there goes in the same step: it
// can work nowhere else.
func (s *Store) SetPlace(ctx context.Context, room uuid.UUID, at Place) error {
	if at.Space == uuid.Nil || at.Directory == "" {
		return ErrInvalid
	}
	return s.change(ctx, room, func(tx pgx.Tx, p place, now time.Time) error {
		return p.settleIn(ctx, tx, at, p.user(), now)
	})
}

func (p *place) settleIn(ctx context.Context, tx pgx.Tx, at Place, by uuid.UUID, now time.Time) error {
	if c := p.coding(); c != nil && p.SpaceID == nil {
		if err := p.remove(ctx, tx, *c, by, now); err != nil {
			return err
		}
	}
	return p.put(ctx, tx, at)
}

// PlaceOf is where a room works; empty where nobody has said it yet.
func PlaceOf(ctx context.Context, q dbq.DBTX, room uuid.UUID) (Place, error) {
	all, err := placesOf(ctx, q, room)
	return all[room], err
}

func placesOf(ctx context.Context, q dbq.DBTX, in ...uuid.UUID) (map[uuid.UUID]Place, error) {
	rows, err := dbq.New(q).PlacesOfRooms(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("where some rooms work: %w", err)
	}
	out := make(map[uuid.UUID]Place, len(rows))
	for _, r := range rows {
		at := Place{Name: r.SpaceName, Directory: r.Directory}
		if r.SpaceID != nil {
			at.Space = *r.SpaceID
		}
		out[r.ID] = at
	}
	return out, nil
}

// join brings in whom the user names in what they are about to say and who is not
// there, all of them or none. They are told that they came, which wakes nobody: what
// is said does. ErrNobody means that one of them cannot come, or that these may not
// be together.
func (p *place) join(ctx context.Context, tx pgx.Tx, agents []uuid.UUID, coding *Coming, now time.Time) error {
	var there, coming []Person
	for _, m := range p.members {
		if m.Present {
			there = append(there, Person{User: m.Kind == kindUser, Coding: m.Kind == kindCoding})
		}
	}
	var all []Person
	if len(agents) > 0 {
		var err error
		if all, err = People(ctx, tx, "", ""); err != nil {
			return err
		}
	}
	for _, id := range agents {
		if p.of(id) != uuid.Nil || slices.ContainsFunc(coming, func(o Person) bool { return o.ID == id }) {
			continue
		}
		one := slices.IndexFunc(all, func(o Person) bool { return o.ID == id && !o.User && !o.Dormant })
		if one < 0 {
			return ErrNobody
		}
		coming = append(coming, all[one])
	}
	if coding != nil && p.of(coding.ID) != uuid.Nil {
		coding = nil
	}
	if coding != nil {
		coming = append(coming, Person{ID: coding.ID, Coding: true})
	}
	if len(coming) == 0 {
		return nil
	}
	if p.main || p.private || !mayMeet(slices.Concat(there, coming)) {
		return ErrNobody
	}
	for _, one := range coming {
		if one.Coding {
			if err := p.inviteCoding(ctx, tx, *coding, p.user(), now); err != nil {
				return err
			}
			continue
		}
		member, err := p.bring(ctx, tx, one, now)
		if err != nil {
			return err
		}
		if _, err := p.spread(ctx, tx, events.KindJoined, events.Member{Member: member}, p.user(), now); err != nil {
			return err
		}
	}
	return nil
}

// remove takes an agent or the coding agent out, for whoever does it. A coding agent
// never works again from here on, which coding_shut in the database says to whoever
// asks. Its host ends its process, once its Space is connected, and with that the turn
// that runs, and tells an agent that waits for it (internal/codingagent).
func (p *place) remove(ctx context.Context, tx pgx.Tx, one dbq.MembersOfRow, by uuid.UUID, now time.Time) error {
	if one.Kind == kindCoding {
		q := dbq.New(tx)
		if err := q.LockCodingAgent(ctx, one.Who); err != nil {
			return err
		}
		if err := q.WithdrawRequests(ctx, dbq.WithdrawRequestsParams{CodingAgentID: one.Who, Now: now}); err != nil {
			return fmt.Errorf("withdraw what coding agent %s asked: %w", one.Who, err)
		}
		if err := q.ShowCodingChange(ctx, one.Who); err != nil {
			return err
		}
	}
	if err := p.part(ctx, tx, one.ID, now); err != nil {
		return err
	}
	return p.announce(ctx, tx, events.KindRemoved, events.Member{Member: one.ID}, by, uuid.Nil, now)
}

// mine is a room of the agent's that it changes: the one it is in, or from its main
// conversation the one it names.
func (c Call) mine(ctx context.Context, tx pgx.Tx, room string) (place, *Result, error) {
	in, found, err := c.Where(ctx, tx, room)
	if err != nil {
		return place{}, nil, err
	}
	if found {
		p, err := enter(ctx, tx, in.ID)
		if err != nil || !p.private {
			return p, nil, err
		}
	}
	return place{}, &noRoom, nil
}

// CanPlace is why the agent cannot say where a room of its works, as a Result that is
// Refused, or nil when it can.
func (c Call) CanPlace(ctx context.Context, tx pgx.Tx, room string) (*Result, error) {
	p, no, err := c.mine(ctx, tx, room)
	if err == nil && no == nil && p.SpaceID != nil {
		no = &Result{Say: "room_placed", Refused: true, Directory: Plain(p.Directory, maxPlace)}
	}
	return no, err
}

// SetPlace says where a room of the agent's works, as Store.SetPlace does for the user.
func (c Call) SetPlace(ctx context.Context, tx pgx.Tx, room string, at Place) (Result, error) {
	p, no, err := c.mine(ctx, tx, room)
	if err != nil {
		return Result{}, err
	}
	if no != nil {
		return *no, nil
	}
	err = p.settleIn(ctx, tx, at, p.of(c.Agent), c.Now)
	if errors.Is(err, ErrPlaced) {
		return Result{Say: "room_placed", Refused: true, Directory: Plain(p.Directory, maxPlace)}, nil
	}
	return Result{Say: "room_works_in", Room: listed(p.Conversation), Directory: Plain(at.Directory, maxPlace)}, err
}

// Dismiss takes the coding agent out of a room of the agent's, whoever brought it.
func (c Call) Dismiss(ctx context.Context, tx pgx.Tx, room string) (Result, error) {
	p, no, err := c.mine(ctx, tx, room)
	if err != nil {
		return Result{}, err
	}
	if no != nil {
		return *no, nil
	}
	coding := p.coding()
	if coding == nil {
		return Result{Say: "room_no_coding", Refused: true}, nil
	}
	return Result{Say: "coding_dismissed", Name: CodingNames[coding.Vendor]}, p.remove(ctx, tx, *coding, p.of(c.Agent), c.Now)
}

// Archive archives a room of the agent's, as Store.Archive does for the user, and
// returns which that was. When it is the one the agent is in, its work there is over
// with this.
func (c Call) Archive(ctx context.Context, tx pgx.Tx, room string) (Result, uuid.UUID, error) {
	p, no, err := c.mine(ctx, tx, room)
	if err != nil {
		return Result{}, uuid.Nil, err
	}
	if no != nil {
		return *no, uuid.Nil, nil
	}
	self := p.of(c.Agent)
	if self == c.Member {
		// That it is awake to do this is nothing that is stopped.
		q := dbq.New(tx)
		if err := q.MarkHandled(ctx, self); err != nil {
			return Result{}, uuid.Nil, fmt.Errorf("write down what was dealt with: %w", err)
		}
		if err := q.DropWake(ctx, self); err != nil {
			return Result{}, uuid.Nil, err
		}
	}
	return Result{Say: "room_archived", Room: listed(p.Conversation)}, p.ID, p.archive(ctx, tx, self, c.Now)
}
