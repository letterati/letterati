package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
	"github.com/letterati/letterati/internal/spacetools"
)

// Rooms is what Room needs.
type Rooms struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Bell  *bell.Bell
	Host  *codingagent.Host
}

// Room answers `letterati room place`: the room that it was called from works in a
// directory of the Space that it was called from, from then on and for good. There the
// commands of its agents begin, and a coding agent works.
func Room(r Rooms) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		var call daemon.RoomCall
		if json.Unmarshal(arguments, &call) != nil || call.Action != daemon.RoomPlace || !path.IsAbs(call.Path) {
			return space.Answer{Text: prompt.Command.Asked("asked_what", "room "+call.Action), Failed: true}, nil
		}
		say, at, err := r.place(ctx, by, call.Path)
		if err != nil {
			return space.Answer{}, fmt.Errorf("letterati room place: %w", err)
		}
		return space.Answer{Text: prompt.Command.Asked(say, at), Failed: say != "place_set"}, nil
	}
}

// place returns the text for what was done, and the directory that it speaks of.
func (r Rooms) place(ctx context.Context, by Caller, directory string) (say, at string, err error) {
	if !by.within {
		return "place_outside", "", nil
	}
	all, err := r.Host.Spaces.As(by.Agent).Spaces(ctx)
	if err != nil {
		return "", "", err
	}
	i := slices.IndexFunc(all, func(s space.Granted) bool { return s.ID == by.Space })
	if i < 0 {
		return "place_no_space", "", nil
	}
	in := all[i]
	found, err := r.Host.Find(ctx, codingagent.Place{Agent: by.Agent, Space: by.Space, Own: in.Mode == space.Exclusive, Directory: directory})
	_, bad := errors.AsType[*space.InvalidError](err)
	switch {
	case errors.Is(err, codingagent.ErrNoDirectory), bad:
		return "place_none", directory, nil
	case errors.Is(err, space.ErrNotFound), errors.Is(err, space.ErrExclusive):
		return "place_no_space", "", nil
	case errors.Is(err, space.ErrNotConnected), errors.Is(err, space.ErrUncertain), errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
		return "place_away", "", nil
	case err != nil:
		return "", "", err
	}
	err = pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		// The Space may have been taken back since.
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if _, err := q.HoldGrant(ctx, dbq.HoldGrantParams{SpaceID: by.Space, AgentID: by.Agent}); errors.Is(err, pgx.ErrNoRows) {
			say = "place_no_space"
			return nil
		} else if err != nil {
			return err
		}
		agent := rooms.Call{Agent: by.Agent, Member: by.Member, Conversation: by.Conversation, ID: uuid.NewString(), Now: r.Clock.Now()}
		res, err := agent.SetPlace(ctx, tx, rooms.Place{Space: by.Space, Name: spacetools.Called(in), Directory: found})
		say, at = "place_outside", res.Directory // which is what it is in its main conversation, too
		switch res.Say {
		case "room_works_in":
			say = "place_set"
		case "room_placed":
			say = "place_already"
		}
		return err
	})
	r.Bell.Ring()
	return say, at, err
}
