package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/space"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type terminalService struct{ Options }

// Bounds on what a page sends. maxTyped is more than it does at once.
const (
	maxPageName = 100
	maxTyped    = 64 << 10
)

// terminalError keeps apart what a page does something about.
func terminalError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, space.ErrTerminalTaken):
		return connect.NewError(connect.CodeAborted, space.ErrTerminalTaken)
	case errors.Is(err, space.ErrTerminalStuck):
		return connect.NewError(connect.CodeResourceExhausted, space.ErrTerminalStuck)
	case errors.Is(err, space.ErrNotConnected):
		return connect.NewError(connect.CodeUnavailable, space.ErrNotConnected)
	case errors.Is(err, space.ErrArchived):
		return connect.NewError(connect.CodeFailedPrecondition, space.ErrArchived)
	case errors.Is(err, codingagent.ErrNone):
		return connect.NewError(connect.CodeNotFound, err)
	}
	return codingError(err)
}

// where tells a room from a Space: one of them is uuid.Nil.
func where(p *letterativ1.TerminalPlace) (room, in uuid.UUID, err error) {
	if p.GetSpaceId() == "" {
		ids, err := parse(p.GetRoomId())
		if err != nil {
			return uuid.Nil, uuid.Nil, err
		}
		return ids[0], uuid.Nil, nil
	}
	if p.GetRoomId() != "" {
		return uuid.Nil, uuid.Nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a terminal is in a room or in a Space"))
	}
	ids, err := parse(p.GetSpaceId())
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return uuid.Nil, ids[0], nil
}

// ofSpace is the terminal that a Space has of its own, or that to install a program or to
// sign in with it.
func (s *terminalService) ofSpace(p *letterativ1.TerminalPlace, in uuid.UUID) (space.Terminals, error) {
	const none = letterativ1.CodingVendor_CODING_VENDOR_UNSPECIFIED
	task, vendor := codingagent.SigningIn, p.GetSignsIn()
	switch installs := p.GetInstalls(); {
	case installs != none && vendor != none:
		return space.Terminals{}, connect.NewError(connect.CodeInvalidArgument, errors.New("a terminal is there to install or to sign in"))
	case installs != none:
		task, vendor = codingagent.Installing, installs
	case vendor == none:
		return s.Spaces.OwnTerminal(in), nil
	}
	t, err := s.Coding.Terminal(in, task, vendorOf(vendor))
	return t, terminalError(err)
}

func (s *terminalService) of(ctx context.Context, p *letterativ1.TerminalPlace) (space.Terminals, error) {
	room, in, err := where(p)
	switch {
	case err != nil:
		return space.Terminals{}, err
	case in != uuid.Nil:
		return s.ofSpace(p, in)
	}
	t, err := s.Coding.Terminals(ctx, room)
	return t, terminalError(err)
}

// one is what a call about one terminal names.
func (s *terminalService) one(ctx context.Context, p *letterativ1.TerminalPlace, id string) (space.Terminals, uuid.UUID, error) {
	ids, err := parse(id)
	if err != nil {
		return space.Terminals{}, uuid.Nil, err
	}
	t, err := s.of(ctx, p)
	return t, ids[0], err
}

func terminalPage(page, stream string) (space.TerminalPage, error) {
	if page == "" || stream == "" || len(page) > maxPageName || len(stream) > maxPageName {
		return space.TerminalPage{}, connect.NewError(connect.CodeInvalidArgument, errors.New("the page and its stream are not named"))
	}
	return space.TerminalPage{Page: page, Stream: stream}, nil
}

var terminalStates = map[space.TerminalState]letterativ1.TerminalState{
	space.TerminalRunning:   letterativ1.TerminalState_TERMINAL_STATE_RUNNING,
	space.TerminalExited:    letterativ1.TerminalState_TERMINAL_STATE_EXITED,
	space.TerminalRestarted: letterativ1.TerminalState_TERMINAL_STATE_RESTARTED,
	space.TerminalLost:      letterativ1.TerminalState_TERMINAL_STATE_LOST,
	space.TerminalStopped:   letterativ1.TerminalState_TERMINAL_STATE_STOPPED,
	space.TerminalAway:      letterativ1.TerminalState_TERMINAL_STATE_AWAY,
}

func terminal(t space.Terminal) *letterativ1.Terminal {
	return &letterativ1.Terminal{Id: t.ID.String(), State: terminalStates[t.State], Directory: []byte(t.Directory), Now: []byte(t.Now), OpenedAt: timestamppb.New(t.OpenedAt)}
}

func (s *terminalService) ListTerminals(ctx context.Context, req *connect.Request[letterativ1.ListTerminalsRequest]) (*connect.Response[letterativ1.ListTerminalsResponse], error) {
	t, err := s.of(ctx, req.Msg.GetPlace())
	if err != nil {
		return nil, err
	}
	all, err := t.List(ctx)
	if err != nil {
		return nil, terminalError(err)
	}
	res := &letterativ1.ListTerminalsResponse{}
	if req.Msg.GetPlace().GetSpaceId() != "" {
		if res.Space, err = t.Space(ctx); err != nil {
			return nil, terminalError(err)
		}
		res.Stopped = t.Stopped()
	}
	for _, one := range all {
		res.Terminals = append(res.Terminals, terminal(one))
	}
	return connect.NewResponse(res), nil
}

func (s *terminalService) OpenTerminal(ctx context.Context, req *connect.Request[letterativ1.OpenTerminalRequest]) (*connect.Response[letterativ1.OpenTerminalResponse], error) {
	room, in, err := where(req.Msg.GetPlace())
	if err != nil {
		return nil, err
	}
	var t space.Terminal
	if in != uuid.Nil {
		own, err := s.ofSpace(req.Msg.GetPlace(), in)
		if err != nil {
			return nil, err
		}
		t, err = own.Open(ctx, []string{string(req.Msg.GetDirectory())}, req.Msg.GetColumns(), req.Msg.GetRows())
		if err != nil {
			return nil, terminalError(err)
		}
	} else {
		t, err = s.Coding.OpenTerminal(ctx, room, string(req.Msg.GetDirectory()), req.Msg.GetColumns(), req.Msg.GetRows())
	}
	if err != nil {
		return nil, terminalError(err)
	}
	return connect.NewResponse(&letterativ1.OpenTerminalResponse{Terminal: terminal(t)}), nil
}

func (s *terminalService) RestartTerminal(ctx context.Context, req *connect.Request[letterativ1.RestartTerminalRequest]) (*connect.Response[letterativ1.RestartTerminalResponse], error) {
	room, in, err := where(req.Msg.GetPlace())
	if err != nil {
		return nil, err
	}
	id, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if in != uuid.Nil {
		var own space.Terminals
		if own, err = s.ofSpace(req.Msg.GetPlace(), in); err != nil {
			return nil, err
		}
		err = own.Restart(ctx, id[0], nil, req.Msg.GetColumns(), req.Msg.GetRows())
	} else {
		err = s.Coding.RestartTerminal(ctx, room, id[0], req.Msg.GetColumns(), req.Msg.GetRows())
	}
	if err != nil {
		return nil, terminalError(err)
	}
	return connect.NewResponse(&letterativ1.RestartTerminalResponse{}), nil
}

func (s *terminalService) FollowTerminal(ctx context.Context, req *connect.Request[letterativ1.FollowTerminalRequest], stream *connect.ServerStream[letterativ1.FollowTerminalResponse]) error {
	r := req.Msg
	t, id, err := s.one(ctx, r.GetPlace(), r.GetId())
	if err != nil {
		return err
	}
	page, err := terminalPage(r.GetPage(), r.GetStream())
	if err != nil {
		return err
	}
	// So that the page hears at once that it is connected.
	if err := stream.Send(&letterativ1.FollowTerminalResponse{Event: &letterativ1.FollowTerminalResponse_Heartbeat{Heartbeat: true}}); err != nil {
		return err
	}
	follow := space.TerminalFollow{TerminalPage: page, Count: r.GetCount(), Take: r.GetTake(), Offset: r.GetOffset(), Entered: r.GetEntered()}
	return terminalError(t.Follow(ctx, id, follow, func(e space.TerminalEvent) error {
		res := &letterativ1.FollowTerminalResponse{}
		switch {
		case e.Output != nil:
			o := e.Output
			res.Event = &letterativ1.FollowTerminalResponse_Output{Output: &letterativ1.TerminalOutput{Data: o.Data, Reset_: o.Reset, Columns: o.Columns, Rows: o.Rows, End: o.End}}
		case e.CaughtUp:
			res.Event = &letterativ1.FollowTerminalResponse_CaughtUp{CaughtUp: true}
		case e.InUse:
			res.Event = &letterativ1.FollowTerminalResponse_InUse{InUse: true}
		case e.Over != "":
			res.Event = &letterativ1.FollowTerminalResponse_Over{Over: terminalStates[e.Over]}
		default:
			res.Event = &letterativ1.FollowTerminalResponse_Heartbeat{Heartbeat: true}
		}
		return stream.Send(res)
	}))
}

func (s *terminalService) WriteTerminal(ctx context.Context, req *connect.Request[letterativ1.WriteTerminalRequest]) (*connect.Response[letterativ1.WriteTerminalResponse], error) {
	r := req.Msg
	t, id, err := s.one(ctx, r.GetPlace(), r.GetId())
	if err != nil {
		return nil, err
	}
	page, err := terminalPage(r.GetPage(), r.GetStream())
	if err != nil {
		return nil, err
	}
	if len(r.GetData()) > maxTyped {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("too much at once"))
	}
	if err := t.Write(ctx, id, page, r.GetNumber(), r.GetData()); err != nil {
		return nil, terminalError(err)
	}
	return connect.NewResponse(&letterativ1.WriteTerminalResponse{}), nil
}

func (s *terminalService) ResizeTerminal(ctx context.Context, req *connect.Request[letterativ1.ResizeTerminalRequest]) (*connect.Response[letterativ1.ResizeTerminalResponse], error) {
	r := req.Msg
	t, id, err := s.one(ctx, r.GetPlace(), r.GetId())
	if err != nil {
		return nil, err
	}
	page, err := terminalPage(r.GetPage(), r.GetStream())
	if err != nil {
		return nil, err
	}
	if err := t.Resize(ctx, id, page, r.GetColumns(), r.GetRows(), r.GetRedraw()); err != nil {
		return nil, terminalError(err)
	}
	return connect.NewResponse(&letterativ1.ResizeTerminalResponse{}), nil
}

func (s *terminalService) SetTerminalPresence(ctx context.Context, req *connect.Request[letterativ1.SetTerminalPresenceRequest]) (*connect.Response[letterativ1.SetTerminalPresenceResponse], error) {
	r := req.Msg
	t, id, err := s.one(ctx, r.GetPlace(), r.GetId())
	if err != nil {
		return nil, err
	}
	page, err := terminalPage(r.GetPage(), r.GetStream())
	if err != nil {
		return nil, err
	}
	if err := t.Present(ctx, id, page, r.GetPresent()); err != nil {
		return nil, terminalError(err)
	}
	return connect.NewResponse(&letterativ1.SetTerminalPresenceResponse{}), nil
}

func (s *terminalService) EndTerminal(ctx context.Context, req *connect.Request[letterativ1.EndTerminalRequest]) (*connect.Response[letterativ1.EndTerminalResponse], error) {
	t, id, err := s.one(ctx, req.Msg.GetPlace(), req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := t.End(ctx, id); err != nil {
		return nil, terminalError(err)
	}
	return connect.NewResponse(&letterativ1.EndTerminalResponse{}), nil
}
