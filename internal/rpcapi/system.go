package rpcapi

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/presence"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

// heartbeat is shorter than the idle timeouts of common reverse proxies,
// which cut a line that carries nothing for long.
const heartbeat = 15 * time.Second

type system struct{ Options }

func (s *system) Watch(ctx context.Context, req *connect.Request[letterativ1.WatchRequest], stream *connect.ServerStream[letterativ1.WatchResponse]) error {
	last := req.Msg.GetAfter()
	if req.Msg.After == nil {
		var err error
		if last, err = dbq.New(s.Pool).LastEvent(ctx); err != nil {
			return err
		}
	}
	page, _ := uuid.Parse(req.Msg.GetPageId()) // one without an id is asked for no sound
	sounded := s.Presence.Sound()
	_, codingSounded := s.Presence.CodingSounds(0)
	for {
		ring := s.Bell.Next()
		found, err := events.After(ctx, s.Pool, last, pageSize)
		if err == nil {
			sound := s.Presence.Sound()
			var coding []presence.CodingSound
			coding, codingSounded = s.Presence.CodingSounds(codingSounded)
			err = s.tell(ctx, stream, found, &last, sound != sounded && sound.Page == page, coding)
			sounded = sound
		}
		if ctx.Err() != nil {
			return nil // the page left, or the core is stopping
		}
		if err != nil {
			return err
		}
		if len(found) == pageSize {
			continue // there may be more
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ring:
		case <-s.Clock.After(heartbeat):
		}
	}
}

func (s *system) tell(ctx context.Context, stream *connect.ServerStream[letterativ1.WatchResponse], found []events.Event, last *int64, sound bool, coding []presence.CodingSound) error {
	list, err := s.Agents.List(ctx)
	if err != nil {
		return err
	}
	if len(found) > 0 {
		*last = found[len(found)-1].ID
	}
	away := int32(s.Presence.AwayAfter() / time.Minute) //nolint:gosec // 10 or 15
	res := &letterativ1.WatchResponse{Version: s.Version, Migration: s.Migration, StartedAt: timestamppb.New(s.StartedAt), LastEvent: *last, Spaces: s.Spaces.Revision(), Im: s.IM.Revision(), MessageSound: sound, MaxFileSize: s.Files.Max, AwayMinutes: away}
	for _, c := range coding {
		res.CodingSounds = append(res.CodingSounds, &letterativ1.CodingSound{Id: c.ID.String(), NeedsUser: c.NeedsUser})
	}
	lists, err := s.Models.Lists(ctx)
	if err != nil {
		return err
	}
	speak, err := s.Voices.All(ctx)
	if err != nil {
		return err
	}
	you, err := s.Agents.Profile(ctx)
	if err != nil {
		return err
	}
	res.Profile = &letterativ1.Profile{Name: you.Name, HomeTimeZone: you.TimeZone, Bio: you.Bio}
	for _, a := range list {
		res.Agents = append(res.Agents, s.agent(a, lists.Own[a.ID], speak[a.ID]))
	}
	if res.Rooms, err = s.rooms(ctx, false); err != nil {
		return err
	}
	archived, err := s.Rooms.Archived(ctx)
	if err != nil {
		return err
	}
	res.Archived = &letterativ1.ArchivedStanding{Unread: archived.Unread, Working: archived.Working, Waiting: archived.Waiting}
	revision, unseen, err := s.Notices.Standing(ctx)
	if err != nil {
		return err
	}
	res.Notices = &letterativ1.NoticesStanding{Revision: revision, Unseen: unseen}
	if res.Events, err = s.told(ctx, found, list); err != nil {
		return err
	}
	return stream.Send(res)
}

func (s *system) ReportPage(_ context.Context, req *connect.Request[letterativ1.ReportPageRequest]) (*connect.Response[letterativ1.ReportPageResponse], error) {
	r := presence.Report{
		Session: string(auth.SessionKey(s.token(req.Header()))),
		Number:  req.Msg.GetNumber(), Visible: req.Msg.GetVisible(), Uses: req.Msg.GetUses(), Idle: idle(req.Msg.GetIdleMs()),
		Focused: req.Msg.GetFocused(), InAdministration: req.Msg.GetInAdministration(), MessageSounds: req.Msg.GetMessageSounds(),
	}
	ids, err := parse(req.Msg.GetPageId())
	if err != nil {
		return nil, err
	}
	r.Page = ids[0]
	if open := req.Msg.GetOpenId(); open != "" {
		if ids, err = parse(open); err != nil {
			return nil, err
		}
		r.Open = ids[0]
	}
	s.Presence.Report(r)
	return connect.NewResponse(&letterativ1.ReportPageResponse{}), nil
}

// idle is how long ago a page was used. Longer than a day is as good as a day, and does
// not overflow.
func idle(ms int64) time.Duration {
	return time.Duration(max(0, min(ms, (24*time.Hour).Milliseconds()))) * time.Millisecond
}

func (s *system) ClaimCodingSound(ctx context.Context, req *connect.Request[letterativ1.ClaimCodingSoundRequest]) (*connect.Response[letterativ1.ClaimCodingSoundResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	granted := s.Presence.ClaimCodingSound(ctx, ids[0], idle(req.Msg.GetIdleMs()))
	return connect.NewResponse(&letterativ1.ClaimCodingSoundResponse{Granted: granted}), nil
}
