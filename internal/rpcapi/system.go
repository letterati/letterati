package rpcapi

import (
	"context"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/secrets"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

// heartbeat is shorter than the idle timeouts of common reverse proxies,
// which cut a line that carries nothing for long.
const heartbeat = 15 * time.Second

// liveInterval bounds how often pure text deltas are sent on one Watch stream.
// Adding or clearing an item still goes out immediately.
const liveInterval = 120 * time.Millisecond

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
	var (
		ring          <-chan struct{}
		liveRev       uint64
		lastLive      time.Time
		nextHeartbeat time.Time
		liveSent      = map[live.ID]string{}
		full          = true
	)
	for {
		if full {
			ring = s.Bell.Next()
			var liveItems []live.Item
			if s.Live != nil {
				liveItems, liveRev = s.Live.Snapshot()
			}
			found, err := events.After(ctx, s.Pool, last, pageSize)
			if err == nil {
				sound := s.Presence.Sound()
				var coding []presence.CodingSound
				coding, codingSounded = s.Presence.CodingSounds(codingSounded)
				err = s.tell(ctx, stream, found, &last, sound != sounded && sound.Page == page, coding, liveItems, liveSent)
				sounded = sound
			}
			if ctx.Err() != nil {
				return nil // the page left, or the core is stopping
			}
			if err != nil {
				return err
			}
			now := s.Clock.Now()
			nextHeartbeat = now.Add(heartbeat)
			if s.Live != nil {
				lastLive = now
			}
			if len(found) == pageSize {
				continue // there may be more
			}
			full = false
		}
		var (
			liveRing <-chan struct{}
			liveWait <-chan time.Time
		)
		if s.Live != nil {
			liveRing = s.Live.Next()
			if cur, rev := s.Live.Snapshot(); rev != liveRev {
				elapsed := s.Clock.Now().Sub(lastLive)
				if liveChangedSet(cur, liveSent) || elapsed >= liveInterval {
					liveRev = rev
					if err := s.tellLive(stream, cur, liveSent); err != nil {
						if ctx.Err() != nil {
							return nil
						}
						return err
					}
					lastLive = s.Clock.Now()
					continue
				}
				// Coalesce rapid text deltas until liveInterval elapses.
				liveRing = nil
				liveWait = s.Clock.After(liveInterval - elapsed)
			}
		}
		wait := max(0, nextHeartbeat.Sub(s.Clock.Now()))
		select {
		case <-ctx.Done():
			return nil
		case <-ring:
			full = true
		case <-liveRing:
		case <-liveWait:
		case <-s.Clock.After(wait):
			full = true
		}
	}
}

func (s *system) tell(ctx context.Context, stream *connect.ServerStream[letterativ1.WatchResponse], found []events.Event, last *int64, sound bool, coding []presence.CodingSound, liveItems []live.Item, liveSent map[live.ID]string) error {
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
		res.Agents = append(res.Agents, s.agent(a, lists, speak[a.ID]))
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
	asked, err := secrets.Waiting(ctx, s.Pool)
	if err != nil {
		return err
	}
	for _, r := range asked {
		res.Secrets = append(res.Secrets, s.secret(r))
	}
	clear(liveSent)
	for _, it := range liveItems {
		res.Live = append(res.Live, liveProto(it))
		liveSent[it.ID] = it.Text
	}
	return stream.Send(res)
}

func (s *system) tellLive(stream *connect.ServerStream[letterativ1.WatchResponse], cur []live.Item, sent map[live.ID]string) error {
	diff := liveDiff(cur, sent)
	if len(diff) == 0 {
		return nil
	}
	return stream.Send(&letterativ1.WatchResponse{LiveOnly: true, Live: diff})
}

var liveKinds = map[live.Kind]letterativ1.LiveItem_Kind{
	live.Thought: letterativ1.LiveItem_KIND_THOUGHT,
	live.Words:   letterativ1.LiveItem_KIND_WORDS,
	live.Reply:   letterativ1.LiveItem_KIND_REPLY,
	live.Output:  letterativ1.LiveItem_KIND_OUTPUT,
}

func uuidString(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

func liveProto(it live.Item) *letterativ1.LiveItem {
	return &letterativ1.LiveItem{
		ConversationId: uuidString(it.Conversation),
		AuthorId:       uuidString(it.Author),
		TurnId:         uuidString(it.Turn),
		Key:            it.Key,
		Parent:         it.Parent,
		Kind:           liveKinds[it.Kind],
		StartedAt:      timestamppb.New(it.StartedAt),
		Text:           it.Text,
	}
}

func liveChangedSet(cur []live.Item, sent map[live.ID]string) bool {
	if len(cur) != len(sent) {
		return true
	}
	for _, it := range cur {
		if _, ok := sent[it.ID]; !ok {
			return true
		}
	}
	return false
}

func liveDiff(cur []live.Item, sent map[live.ID]string) []*letterativ1.LiveItem {
	seen := make(map[live.ID]bool, len(cur))
	var out []*letterativ1.LiveItem
	for _, it := range cur {
		seen[it.ID] = true
		prev, ok := sent[it.ID]
		if ok && prev == it.Text {
			continue
		}
		pb := liveProto(it)
		if ok && strings.HasPrefix(it.Text, prev) {
			pb.Text = it.Text[len(prev):]
			pb.Delta = true
		}
		out = append(out, pb)
		sent[it.ID] = it.Text
	}
	for id := range sent {
		if !seen[id] {
			out = append(out, &letterativ1.LiveItem{
				ConversationId: uuidString(id.Conversation),
				TurnId:         uuidString(id.Turn),
				Key:            id.Key,
				Ended:          true,
			})
			delete(sent, id)
		}
	}
	return out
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
