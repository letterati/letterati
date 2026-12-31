package rpcapi

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type reminderService struct{ Options }

func (s *reminderService) ListReminders(ctx context.Context, req *connect.Request[letterativ1.ListRemindersRequest]) (*connect.Response[letterativ1.ListRemindersResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	res := &letterativ1.ListRemindersResponse{}
	for over, out := range map[bool]*[]*letterativ1.Reminder{false: &res.Pending, true: &res.Ended} {
		list, err := reminders.List(ctx, s.Pool, agent, over)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			*out = append(*out, reminder(r, s.Clock.Now()))
		}
	}
	return connect.NewResponse(res), nil
}

func (s *reminderService) GetWakeRules(ctx context.Context, req *connect.Request[letterativ1.GetWakeRulesRequest]) (*connect.Response[letterativ1.GetWakeRulesResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	rules, err := rooms.RulesOf(ctx, s.Pool, agent)
	if errors.Is(err, rooms.ErrNobody) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	res := &letterativ1.GetWakeRulesResponse{NapMinutes: int32(rules.Nap)} //nolint:gosec // rooms.MaxNap at the most
	for _, r := range rules.Own {
		res.Own = append(res.Own, wakeRule(r))
	}
	return connect.NewResponse(res), nil
}

func wakeRule(r rooms.Rule) *letterativ1.WakeRule {
	secs := func(d time.Duration) int32 { return int32(d / time.Second) } //nolint:gosec // rooms.MaxQuiet at the most
	out := &letterativ1.WakeRule{
		Event: wakeEvents[r.On], Speaker: wakeSpeakers[r.Speaker], Place: wakePlaces[r.Place], Topic: r.Topic, Private: r.Private, Group: r.Group,
		Waking: wakings[r.How], QuietSeconds: secs(r.Quiet), GapSeconds: secs(r.Gap), MaxGapSeconds: secs(r.MaxGap),
	}
	if r.Conversation != uuid.Nil {
		out.ConversationId = r.Conversation.String()
	}
	return out
}

var wakeEvents = map[string]letterativ1.WakeEvent{
	events.OnMessage: letterativ1.WakeEvent_WAKE_EVENT_MESSAGE, events.OnEveryone: letterativ1.WakeEvent_WAKE_EVENT_MESSAGE_TO_EVERYONE,
	events.OnCoding: letterativ1.WakeEvent_WAKE_EVENT_CODING_AGENT, events.OnNudge: letterativ1.WakeEvent_WAKE_EVENT_NUDGE,
	events.OnReminder: letterativ1.WakeEvent_WAKE_EVENT_REMINDER, events.OnCommand: letterativ1.WakeEvent_WAKE_EVENT_COMMAND,
	events.OnProgram: letterativ1.WakeEvent_WAKE_EVENT_PROGRAM, events.OnPass: letterativ1.WakeEvent_WAKE_EVENT_PASS_ON,
	events.OnAway: letterativ1.WakeEvent_WAKE_EVENT_AWAY,
}

var wakeSpeakers = map[string]letterativ1.WakeSpeaker{
	events.ByUser: letterativ1.WakeSpeaker_WAKE_SPEAKER_USER, events.ByGuest: letterativ1.WakeSpeaker_WAKE_SPEAKER_GUEST, events.ByAgent: letterativ1.WakeSpeaker_WAKE_SPEAKER_AGENT,
}

var wakePlaces = map[string]letterativ1.WakePlace{
	rooms.InMain: letterativ1.WakePlace_WAKE_PLACE_MAIN, rooms.InRooms: letterativ1.WakePlace_WAKE_PLACE_ROOMS, rooms.InPrivate: letterativ1.WakePlace_WAKE_PLACE_PRIVATE,
	rooms.InGroups: letterativ1.WakePlace_WAKE_PLACE_GROUPS,
}

var wakings = map[string]letterativ1.Waking{
	events.WakeNow: letterativ1.Waking_WAKING_NOW, events.WakeQuiet: letterativ1.Waking_WAKING_QUIET, events.WakeNever: letterativ1.Waking_WAKING_NEVER,
	events.WakeSlow: letterativ1.Waking_WAKING_SLOW,
}

var repeats = map[string]letterativ1.Repeat{
	reminders.Daily: letterativ1.Repeat_REPEAT_DAILY, reminders.Weekdays: letterativ1.Repeat_REPEAT_WEEKDAYS,
	reminders.Weekly: letterativ1.Repeat_REPEAT_WEEKLY, reminders.Monthly: letterativ1.Repeat_REPEAT_MONTHLY,
}

func reminder(r reminders.Reminder, now time.Time) *letterativ1.Reminder {
	out := &letterativ1.Reminder{
		Number: r.Number, Preset: r.Preset, Text: r.Text, DueAt: timestamppb.New(r.Due), Repeat: repeats[r.Repeat], Until: r.Until, TimeZone: r.Zone,
		Overdue: r.State == reminders.Pending && now.Sub(r.Due) > reminders.Grace, Cancelled: r.State == reminders.Cancelled, RoomTopic: r.Room, Private: r.Private, Group: r.Group,
	}
	if every, ok := reminders.Interval(r.Repeat); ok {
		out.Every = durationpb.New(every)
	}
	if last, clock, err := notation.ReadTime(r.Until); err == nil && clock {
		out.Until = last.Format("2006-01-02T15:04")
	}
	if r.Room != "" {
		out.RoomId = r.Conversation.String()
	}
	if !r.Ended.IsZero() {
		out.EndedAt = timestamppb.New(r.Ended)
	}
	return out
}
