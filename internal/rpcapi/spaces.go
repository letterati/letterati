package rpcapi

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type spaceService struct{ Options }

func (s *spaceService) ListSpaces(ctx context.Context, _ *connect.Request[letterativ1.ListSpacesRequest]) (*connect.Response[letterativ1.ListSpacesResponse], error) {
	all, err := s.Spaces.Spaces(ctx)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListSpacesResponse{Containers: s.Spaces.MakesContainers()}
	for _, one := range all {
		res.Spaces = append(res.Spaces, spaceOut(one))
	}
	return connect.NewResponse(res), nil
}

func (s *spaceService) CreateSpace(ctx context.Context, req *connect.Request[letterativ1.CreateSpaceRequest]) (*connect.Response[letterativ1.CreateSpaceResponse], error) {
	id, err := s.Spaces.Create(ctx, place(req.Msg.GetPlace()))
	return answer(&letterativ1.CreateSpaceResponse{SpaceId: id.String()}, err)
}

func (s *spaceService) CreateContainer(ctx context.Context, req *connect.Request[letterativ1.CreateContainerRequest]) (*connect.Response[letterativ1.CreateContainerResponse], error) {
	id, err := s.Spaces.CreateContainer(ctx, req.Msg.GetName())
	return answer(&letterativ1.CreateContainerResponse{SpaceId: id.String()}, err)
}

func (s *spaceService) RebuildSpace(ctx context.Context, req *connect.Request[letterativ1.RebuildSpaceRequest]) (*connect.Response[letterativ1.RebuildSpaceResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.RebuildSpaceResponse{}, s.Spaces.Rebuild(ctx, ids[0]))
}

func (s *spaceService) UpdateSpace(ctx context.Context, req *connect.Request[letterativ1.UpdateSpaceRequest]) (*connect.Response[letterativ1.UpdateSpaceResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.UpdateSpaceResponse{}, s.Spaces.Update(ctx, ids[0], place(req.Msg.GetPlace())))
}

func (s *spaceService) ConfirmHostKey(ctx context.Context, req *connect.Request[letterativ1.ConfirmHostKeyRequest]) (*connect.Response[letterativ1.ConfirmHostKeyResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.ConfirmHostKeyResponse{}, s.Spaces.ConfirmHostKey(ctx, ids[0], req.Msg.GetFingerprint()))
}

func (s *spaceService) SetSpaceEnabled(ctx context.Context, req *connect.Request[letterativ1.SetSpaceEnabledRequest]) (*connect.Response[letterativ1.SetSpaceEnabledResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.SetSpaceEnabledResponse{}, s.Spaces.SetEnabled(ctx, ids[0], req.Msg.GetEnabled()))
}

func (s *spaceService) RetrySpace(ctx context.Context, req *connect.Request[letterativ1.RetrySpaceRequest]) (*connect.Response[letterativ1.RetrySpaceResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.RetrySpaceResponse{}, s.Spaces.Retry(ctx, ids[0]))
}

func (s *spaceService) RenewSpaceKey(ctx context.Context, req *connect.Request[letterativ1.RenewSpaceKeyRequest]) (*connect.Response[letterativ1.RenewSpaceKeyResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	public, err := s.Spaces.RenewKey(ctx, ids[0])
	return answer(&letterativ1.RenewSpaceKeyResponse{PublicKey: public}, err)
}

func (s *spaceService) DeleteSpace(ctx context.Context, req *connect.Request[letterativ1.DeleteSpaceRequest]) (*connect.Response[letterativ1.DeleteSpaceResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	cleaned, err := s.Spaces.Delete(ctx, ids[0])
	return answer(&letterativ1.DeleteSpaceResponse{Cleaned: cleaned}, err)
}

func (s *spaceService) GrantSpace(ctx context.Context, req *connect.Request[letterativ1.GrantSpaceRequest]) (*connect.Response[letterativ1.GrantSpaceResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId(), req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	mode, err := grantMode(req.Msg.GetMode())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.GrantSpaceResponse{}, s.Spaces.Grant(ctx, ids[0], ids[1], mode, req.Msg.GetNote()))
}

func (s *spaceService) ChangeGrant(ctx context.Context, req *connect.Request[letterativ1.ChangeGrantRequest]) (*connect.Response[letterativ1.ChangeGrantResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId(), req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	mode, err := grantMode(req.Msg.GetMode())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.ChangeGrantResponse{}, s.Spaces.ChangeGrant(ctx, ids[0], ids[1], mode, req.Msg.GetNote()))
}

func (s *spaceService) RevokeSpace(ctx context.Context, req *connect.Request[letterativ1.RevokeSpaceRequest]) (*connect.Response[letterativ1.RevokeSpaceResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId(), req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.RevokeSpaceResponse{}, s.Spaces.Revoke(ctx, ids[0], ids[1]))
}

func (s *spaceService) SetMainSpace(ctx context.Context, req *connect.Request[letterativ1.SetMainSpaceRequest]) (*connect.Response[letterativ1.SetMainSpaceResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId(), req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	return answer(&letterativ1.SetMainSpaceResponse{}, s.Spaces.SetMain(ctx, ids[0], ids[1]))
}

func (s *spaceService) ListSpaceActions(ctx context.Context, req *connect.Request[letterativ1.ListSpaceActionsRequest]) (*connect.Response[letterativ1.ListSpaceActionsResponse], error) {
	ids, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	var agent *uuid.UUID
	if raw := req.Msg.GetAgentId(); raw != "" {
		one, err := parse(raw)
		if err != nil {
			return nil, err
		}
		agent = &one[0]
	}
	log, err := spacetools.ReadLog(ctx, s.Pool, ids[0], agent, req.Msg.GetBefore())
	res := &letterativ1.ListSpaceActionsResponse{More: log.More}
	for _, e := range log.Entries {
		res.Actions = append(res.Actions, action(e))
	}
	for _, id := range log.Agents {
		res.AgentIds = append(res.AgentIds, id.String())
	}
	return answer(res, err)
}

func (s *spaceService) GetSpaceAction(ctx context.Context, req *connect.Request[letterativ1.GetSpaceActionRequest]) (*connect.Response[letterativ1.GetSpaceActionResponse], error) {
	e, err := spacetools.ReadEntry(ctx, s.Pool, req.Msg.GetId())
	if errors.Is(err, spacetools.ErrNoEntry) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	res := &letterativ1.GetSpaceActionResponse{
		Action: action(e), TextCut: e.Cut, Directory: e.Directory, Input: e.Input, Reason: e.Reason, Output: e.Output, OutputCut: e.OutputCut, RoomTopic: e.Topic,
	}
	if e.Room != nil {
		res.RoomId = e.Room.String()
	}
	return connect.NewResponse(res), nil
}

var actionKinds = map[string]letterativ1.SpaceAction_Kind{
	spacetools.KindCommand: letterativ1.SpaceAction_KIND_COMMAND,
	spacetools.KindCreate:  letterativ1.SpaceAction_KIND_CREATE,
	spacetools.KindChange:  letterativ1.SpaceAction_KIND_CHANGE,
}

var actionStates = map[string]letterativ1.SpaceAction_State{
	string(space.ProcessRunning):  letterativ1.SpaceAction_STATE_RUNNING,
	spacetools.StateDone:          letterativ1.SpaceAction_STATE_DONE,
	string(space.ProcessExited):   letterativ1.SpaceAction_STATE_EXITED,
	string(space.ProcessStopped):  letterativ1.SpaceAction_STATE_STOPPED,
	string(space.ProcessTimedOut): letterativ1.SpaceAction_STATE_TIMED_OUT,
	string(space.ProcessFailed):   letterativ1.SpaceAction_STATE_FAILED,
	spacetools.StateUnknown:       letterativ1.SpaceAction_STATE_UNKNOWN,
}

func action(e spacetools.Entry) *letterativ1.SpaceAction {
	out := &letterativ1.SpaceAction{
		Id: e.ID, AgentId: e.Agent.String(), Kind: actionKinds[e.Kind], Text: e.What, State: actionStates[e.State],
		ExitCode: int32(e.ExitCode), StartedAt: timestamppb.New(e.StartedAt), //nolint:gosec // stored in 32 bits
	}
	if e.EndedAt != nil {
		out.EndedAt = timestamppb.New(*e.EndedAt)
	}
	return out
}

// answer is the response, or why there is none.
func answer[T any](res *T, err error) (*connect.Response[T], error) {
	if err != nil {
		return nil, spaceError(err)
	}
	return connect.NewResponse(res), nil
}

func parse(raw ...string) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, len(raw))
	for i, r := range raw {
		var err error
		if ids[i], err = uuid.Parse(r); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	return ids, nil
}

func place(p *letterativ1.SpacePlace) space.Place {
	return space.Place{Name: p.GetName(), Host: p.GetHost(), Port: int(p.GetPort()), User: p.GetUser()}
}

func grantMode(m letterativ1.GrantMode) (space.Mode, error) {
	for mode, out := range grantModes {
		if out == m {
			return mode, nil
		}
	}
	return "", connect.NewError(connect.CodeInvalidArgument, errors.New("no such way of having a Space"))
}

var grantModes = map[space.Mode]letterativ1.GrantMode{
	space.Exclusive:  letterativ1.GrantMode_GRANT_MODE_EXCLUSIVE,
	space.Authorized: letterativ1.GrantMode_GRANT_MODE_AUTHORIZED,
}

var spaceStates = map[space.State]letterativ1.SpaceState{
	space.StateDisabled:       letterativ1.SpaceState_SPACE_STATE_DISABLED,
	space.StatePreparing:      letterativ1.SpaceState_SPACE_STATE_PREPARING,
	space.StateConnecting:     letterativ1.SpaceState_SPACE_STATE_CONNECTING,
	space.StateConfirmHostKey: letterativ1.SpaceState_SPACE_STATE_CONFIRM_HOST_KEY,
	space.StateTaken:          letterativ1.SpaceState_SPACE_STATE_TAKEN,
	space.StateKeyLost:        letterativ1.SpaceState_SPACE_STATE_KEY_LOST,
	space.StateConnected:      letterativ1.SpaceState_SPACE_STATE_CONNECTED,
	space.StateFailed:         letterativ1.SpaceState_SPACE_STATE_FAILED,
}

var problems = map[space.ProblemKind]letterativ1.ConnectionProblem_Kind{
	space.ProblemOther:       letterativ1.ConnectionProblem_KIND_UNSPECIFIED,
	space.ProblemUnreachable: letterativ1.ConnectionProblem_KIND_UNREACHABLE,
	space.ProblemHandshake:   letterativ1.ConnectionProblem_KIND_HANDSHAKE,
	space.ProblemKeyRefused:  letterativ1.ConnectionProblem_KIND_KEY_REFUSED,
	space.ProblemUnsupported: letterativ1.ConnectionProblem_KIND_UNSUPPORTED,
	space.ProblemInstall:     letterativ1.ConnectionProblem_KIND_INSTALL,
	space.ProblemForwarding:  letterativ1.ConnectionProblem_KIND_FORWARDING,
	space.ProblemDaemon:      letterativ1.ConnectionProblem_KIND_DAEMON,
	space.ProblemNoDaemon:    letterativ1.ConnectionProblem_KIND_NO_DAEMON,
	space.ProblemLost:        letterativ1.ConnectionProblem_KIND_LOST,
	space.ProblemKeeper:      letterativ1.ConnectionProblem_KIND_KEEPER,
	space.ProblemImage:       letterativ1.ConnectionProblem_KIND_IMAGE,
	space.ProblemRoom:        letterativ1.ConnectionProblem_KIND_ROOM,
	space.ProblemDocker:      letterativ1.ConnectionProblem_KIND_DOCKER,
}

func spaceOut(s space.Space) *letterativ1.Space {
	out := &letterativ1.Space{
		Id:      s.ID.String(),
		Place:   &letterativ1.SpacePlace{Name: s.Name, Host: s.Host, Port: int32(s.Port), User: s.User}, //nolint:gosec // at most 65535
		Enabled: s.Enabled, State: spaceStates[s.State], RetryAt: at(s.RetryAt), PublicKey: s.PublicKey,
		HostKeyFingerprint: s.HostKeyFingerprint, HostKeyChanged: s.HostKeyChanged, ConnectedAt: at(s.ConnectedAt),
		Ending: int32(s.Ending), //nolint:gosec // counted in 32 bits
	}
	if c := s.Container; c != nil {
		out.Container = &letterativ1.Container{Name: c.Name, PreparingSince: at(c.PreparingSince)}
	}
	if s.Problem != nil {
		out.Problem = &letterativ1.ConnectionProblem{Kind: problems[s.Problem.Kind], Detail: s.Problem.Detail}
	}
	if i := s.Info; i != nil {
		out.Machine = &letterativ1.Machine{
			Os: i.OS, Arch: i.Arch, Hostname: i.Hostname, User: i.User, Home: i.Home,
			Administrator: i.Administrator, DiskFreeBytes: i.DiskFree, DiskTotalBytes: i.DiskTotal,
		}
	}
	for _, g := range s.Grants {
		out.Grants = append(out.Grants, &letterativ1.SpaceGrant{
			AgentId: g.Agent.String(), Mode: grantModes[g.Mode], Note: g.Note, Main: g.Main, CreatedAt: timestamppb.New(g.CreatedAt),
		})
	}
	return out
}

// at leaves out a time that is none.
func at(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// spaceErrors are the failures the page has words for, with the code each
// goes out with.
var spaceErrors = []struct {
	err  error
	kind letterativ1.SpaceError_Kind
	code connect.Code
}{
	{space.ErrName, letterativ1.SpaceError_KIND_NAME, connect.CodeInvalidArgument},
	{space.ErrHost, letterativ1.SpaceError_KIND_HOST, connect.CodeInvalidArgument},
	{space.ErrPort, letterativ1.SpaceError_KIND_PORT, connect.CodeInvalidArgument},
	{space.ErrUser, letterativ1.SpaceError_KIND_USER, connect.CodeInvalidArgument},
	{space.ErrNote, letterativ1.SpaceError_KIND_NOTE, connect.CodeInvalidArgument},
	{space.ErrNameTaken, letterativ1.SpaceError_KIND_NAME_TAKEN, connect.CodeAlreadyExists},
	{space.ErrFingerprint, letterativ1.SpaceError_KIND_FINGERPRINT, connect.CodeFailedPrecondition},
	{space.ErrNotAlone, letterativ1.SpaceError_KIND_NOT_ALONE, connect.CodeFailedPrecondition},
	{space.ErrExclusive, letterativ1.SpaceError_KIND_EXCLUSIVE, connect.CodeFailedPrecondition},
	{space.ErrGranted, letterativ1.SpaceError_KIND_GRANTED_ALREADY, connect.CodeFailedPrecondition},
	{space.ErrNotGranted, letterativ1.SpaceError_KIND_NOT_GRANTED, connect.CodeFailedPrecondition},
	{space.ErrNotExclusive, letterativ1.SpaceError_KIND_NOT_EXCLUSIVE, connect.CodeFailedPrecondition},
	{space.ErrStillRunning, letterativ1.SpaceError_KIND_STILL_RUNNING, connect.CodeFailedPrecondition},
	{space.ErrNoAgent, letterativ1.SpaceError_KIND_NO_AGENT, connect.CodeNotFound},
}

func spaceError(err error) error {
	if errors.Is(err, space.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, err)
	}
	// No page asks for such a thing.
	if errors.Is(err, space.ErrKind) || errors.Is(err, space.ErrNoContainers) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	for _, e := range spaceErrors {
		if !errors.Is(err, e.err) {
			continue
		}
		out := connect.NewError(e.code, err)
		if detail, err := connect.NewErrorDetail(&letterativ1.SpaceError{Kind: e.kind}); err == nil {
			out.AddDetail(detail)
		}
		return out
	}
	return err
}
