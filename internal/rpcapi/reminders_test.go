package rpcapi_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestTheOwnerSeesWhatAnAgentIsRemindedOf(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewReminderServiceClient(h, c.URL+rpcapi.Prefix)
	ferney, voltaire, room := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for name, id := range map[string]string{"Ferney": ferney, "Voltaire": voltaire} {
		if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
			WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
	}
	now := c.clock.Now()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := c.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, 'Paint', now())", room)
	exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES (gen_random_uuid(), $1, $2, now())", room, ferney)
	const add = `INSERT INTO reminders (agent_id, number, member_id, preset, text, repeat, first_at, until, time_zone, due_at, state, set_at, ended_at)
		SELECT $1::uuid, $2, m.id, $3::text = '', $3, $4, $5::timestamptz, $6::date, $7, $5, $8, $5, CASE WHEN $8 <> 'pending' THEN $5::timestamptz END
		FROM members m JOIN conversations c ON c.id = m.conversation_id WHERE m.person_id = $1 AND c.topic = $9`
	exec(add, ferney, 1, "", "daily", now.Add(time.Hour), nil, "", "pending", "")
	exec(add, ferney, 2, "Paint the wall.", "weekly", now.Add(time.Minute), "2027-03-31", "Asia/Tokyo", "pending", "Paint")
	exec(add, ferney, 3, "Late.", "", now.Add(-3*time.Minute), nil, "", "pending", "")
	exec(add, ferney, 4, "Now.", "", now.Add(-time.Minute), nil, "", "pending", "")
	exec(add, ferney, 5, "Over.", "", now.Add(-48*time.Hour), nil, "", "done", "")
	exec(add, ferney, 6, "Never mind.", "monthly", now.Add(-24*time.Hour), nil, "", "cancelled", "")

	got, err := api.ListReminders(ctx, connect.NewRequest(&letterativ1.ListRemindersRequest{AgentId: ferney}))
	if err != nil {
		t.Fatal(err)
	}
	var pending, ended []int32
	for _, r := range got.Msg.GetPending() {
		pending = append(pending, r.GetNumber())
		if r.GetOverdue() != (r.GetNumber() == 3) || r.GetEndedAt() != nil {
			t.Errorf("%v", r)
		}
	}
	for _, r := range got.Msg.GetEnded() {
		ended = append(ended, r.GetNumber())
		if r.GetCancelled() != (r.GetNumber() == 6) || r.GetEndedAt() == nil || r.GetOverdue() {
			t.Errorf("%v", r)
		}
	}
	if len(pending) != 4 || [4]int32(pending) != [4]int32{3, 4, 2, 1} || len(ended) != 2 || [2]int32(ended) != [2]int32{6, 5} {
		t.Fatalf("pending %v, ended %v", pending, ended)
	}
	paint, daily := got.Msg.GetPending()[2], got.Msg.GetPending()[3]
	if paint.GetText() != "Paint the wall." || paint.GetRepeat() != letterativ1.Repeat_REPEAT_WEEKLY || paint.GetUntil() != "2027-03-31" || paint.GetTimeZone() != "Asia/Tokyo" ||
		paint.GetRoomId() != room || paint.GetRoomTopic() != "Paint" || !paint.GetDueAt().AsTime().Equal(now.Add(time.Minute)) || paint.GetPreset() {
		t.Errorf("in the room %v", paint)
	}
	if !daily.GetPreset() || daily.GetText() != "" || daily.GetRepeat() != letterativ1.Repeat_REPEAT_DAILY || daily.GetRoomId() != "" {
		t.Errorf("from the start %v", daily)
	}
	other, err := api.ListReminders(ctx, connect.NewRequest(&letterativ1.ListRemindersRequest{AgentId: voltaire}))
	if err != nil || len(other.Msg.GetPending())+len(other.Msg.GetEnded()) != 0 {
		t.Errorf("the other has %v %v", other, err)
	}
	if _, err := api.ListReminders(ctx, connect.NewRequest(&letterativ1.ListRemindersRequest{AgentId: "x"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("nobody: %v", err)
	}
}
