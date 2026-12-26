package rpcapi

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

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
	for {
		ring := s.Bell.Next()
		found, err := events.After(ctx, s.Pool, last, pageSize)
		if err == nil {
			sound := s.Presence.Sound()
			err = s.tell(ctx, stream, found, &last, sound != sounded && sound.Page == page)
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

func (s *system) tell(ctx context.Context, stream *connect.ServerStream[letterativ1.WatchResponse], found []events.Event, last *int64, sound bool) error {
	list, err := s.Agents.List(ctx)
	if err != nil {
		return err
	}
	if len(found) > 0 {
		*last = found[len(found)-1].ID
	}
	res := &letterativ1.WatchResponse{Version: s.Version, Migration: s.Migration, StartedAt: timestamppb.New(s.StartedAt), LastEvent: *last, Spaces: s.Spaces.Revision(), Im: s.IM.Revision(), Sound: sound, MaxFileSize: s.Files.Max}
	backups, err := s.Models.Backups(ctx)
	if err != nil {
		return err
	}
	for _, a := range list {
		res.Agents = append(res.Agents, s.agent(a, backups.Own[a.ID]))
	}
	if res.Rooms, err = s.rooms(ctx, false); err != nil {
		return err
	}
	if res.Events, err = s.told(ctx, found, list); err != nil {
		return err
	}
	return stream.Send(res)
}

func (s *system) ReportPage(_ context.Context, req *connect.Request[letterativ1.ReportPageRequest]) (*connect.Response[letterativ1.ReportPageResponse], error) {
	r := presence.Report{
		Number: req.Msg.GetNumber(), Visible: req.Msg.GetVisible(), Uses: req.Msg.GetUses(), Sounds: req.Msg.GetSounds(),
		// Longer than a day is as good as a day, and does not overflow.
		Idle: time.Duration(min(req.Msg.GetIdleMs(), (24*time.Hour).Milliseconds())) * time.Millisecond,
	}
	ids, err := parse(req.Msg.GetPageId())
	if err != nil {
		return nil, err
	}
	r.Page = ids[0]
	if reading := req.Msg.GetReadingId(); reading != "" {
		if ids, err = parse(reading); err != nil {
			return nil, err
		}
		r.Reading = ids[0]
	}
	if open := req.Msg.GetOpenId(); open != "" {
		if ids, err = parse(open); err != nil {
			return nil, err
		}
		r.Open = ids[0]
	}
	s.Presence.Report(r)
	return connect.NewResponse(&letterativ1.ReportPageResponse{}), nil
}
