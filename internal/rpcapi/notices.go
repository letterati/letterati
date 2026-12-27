package rpcapi

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/notices"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type noticeService struct{ Options }

func (s *noticeService) ListNotices(ctx context.Context, _ *connect.Request[letterativ1.ListNoticesRequest]) (*connect.Response[letterativ1.ListNoticesResponse], error) {
	list, err := s.Notices.List(ctx)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListNoticesResponse{}
	for _, n := range list {
		res.Notices = append(res.Notices, notice(n))
	}
	return connect.NewResponse(res), nil
}

func (s *noticeService) SeeNotices(ctx context.Context, req *connect.Request[letterativ1.SeeNoticesRequest]) (*connect.Response[letterativ1.SeeNoticesResponse], error) {
	ids, err := parse(req.Msg.GetNoticeIds()...)
	if err != nil {
		return nil, err
	}
	if err := s.Notices.See(ctx, ids); err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.SeeNoticesResponse{}), nil
}

var defects = map[string]letterativ1.Defect_Kind{
	notices.Wake: letterativ1.Defect_KIND_WAKE, notices.Tool: letterativ1.Defect_KIND_TOOL, notices.Cut: letterativ1.Defect_KIND_CUT,
}

var unsaved = map[string]letterativ1.UnsavedFile_Why{
	notices.PlatformLimit: letterativ1.UnsavedFile_WHY_PLATFORM_LIMIT, notices.OwnLimit: letterativ1.UnsavedFile_WHY_OWN_LIMIT, notices.NotFetched: letterativ1.UnsavedFile_WHY_NOT_FETCHED,
}

// sendings are the states of im_outgoing. What was not sent has none.
var sendings = map[string]letterativ1.NoticeSending_State{
	"waiting": letterativ1.NoticeSending_STATE_WAITING, "sending": letterativ1.NoticeSending_STATE_WAITING,
	"sent": letterativ1.NoticeSending_STATE_SENT, "failed": letterativ1.NoticeSending_STATE_FAILED,
}

func notice(l notices.Listed) *letterativ1.Notice {
	n, d := l.Notice, l.Details
	out := &letterativ1.Notice{
		Id: n.ID.String(), FirstAt: timestamppb.New(n.FirstAt), LastAt: timestamppb.New(n.LastAt), Count: n.Count,
		Details: &letterativ1.NoticeDetails{
			Error: d.Error, Provider: d.Provider, HttpStatus: int32(d.Status), Code: d.Code, RequestId: d.Request, Tool: d.Tool, WorkspaceId: d.Workspace, Trace: d.Trace, ErrorId: d.ErrorID, //nolint:gosec // a status has three digits
		},
	}
	if n.AgentID != nil {
		out.AgentId = n.AgentID.String()
	}
	if l.Sending != "" {
		out.Sending = &letterativ1.NoticeSending{State: sendings[l.Sending], Platform: n.PlatformName}
	}
	switch n.Kind {
	case notices.Unanswered:
		out.About = &letterativ1.Notice_Unanswered{Unanswered: modelProblem(&llm.Error{Kind: llm.ErrorKind(d.Error), Provider: d.Provider, Name: d.Name})}
	case notices.Defect:
		out.About = &letterativ1.Notice_Defect{Defect: &letterativ1.Defect{Kind: defects[d.What]}}
	case notices.File:
		out.About = &letterativ1.Notice_UnsavedFile{UnsavedFile: &letterativ1.UnsavedFile{Why: unsaved[d.What], Platform: d.Platform}}
	case notices.Machine:
		left := &letterativ1.LeftMachine{Deleting: d.What == notices.Deleting}
		if l.SpaceName != "" {
			left.SpaceId, left.SpaceName = n.SpaceID.String(), l.SpaceName
		}
		out.About = &letterativ1.Notice_LeftMachine{LeftMachine: left}
	case notices.Passkey:
		out.About = &letterativ1.Notice_PasskeyChange{PasskeyChange: &letterativ1.PasskeyChange{Deleted: d.What == notices.Deleted, Name: d.Name}}
	case notices.Passing:
		out.About = &letterativ1.Notice_Passing{Passing: &letterativ1.Passing{
			Passes: int32(d.Passes), //nolint:gosec // within ten minutes
			One:    noticePlace(n.ConversationID, l.Topic, l.Main, l.Outside), Other: noticePlace(n.OtherConversationID, l.OtherTopic, l.OtherMain, l.OtherOutside),
		}}
	}
	return out
}

// noticePlace is nil for a conversation that is gone.
func noticePlace(id *uuid.UUID, topic string, main bool, outside string) *letterativ1.NoticePlace {
	switch {
	case id == nil:
		return nil
	case main:
		return &letterativ1.NoticePlace{}
	}
	return &letterativ1.NoticePlace{RoomId: id.String(), Topic: topic, Private: outside == events.OutsidePrivate, Group: outside == events.OutsideGroup}
}
