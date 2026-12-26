package rpcapi

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/reminders"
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

var repeats = map[string]letterativ1.Repeat{
	reminders.Daily: letterativ1.Repeat_REPEAT_DAILY, reminders.Weekdays: letterativ1.Repeat_REPEAT_WEEKDAYS,
	reminders.Weekly: letterativ1.Repeat_REPEAT_WEEKLY, reminders.Monthly: letterativ1.Repeat_REPEAT_MONTHLY,
}

func reminder(r reminders.Reminder, now time.Time) *letterativ1.Reminder {
	out := &letterativ1.Reminder{
		Number: r.Number, Preset: r.Preset, Text: r.Text, DueAt: timestamppb.New(r.Due), Repeat: repeats[r.Repeat], Until: r.Until, TimeZone: r.Zone,
		Overdue: r.State == reminders.Pending && now.Sub(r.Due) > reminders.Grace, Cancelled: r.State == reminders.Cancelled, RoomTopic: r.Room, Private: r.Private,
	}
	if r.Room != "" {
		out.RoomId = r.Conversation.String()
	}
	if !r.Ended.IsZero() {
		out.EndedAt = timestamppb.New(r.Ended)
	}
	return out
}
