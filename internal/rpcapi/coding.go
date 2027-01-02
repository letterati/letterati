package rpcapi

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type codingAgentService struct{ Options }

func codingError(err error) error {
	bad, refused := errors.AsType[*space.InvalidError](err)
	switch {
	case errors.Is(err, rooms.ErrFiles):
		return connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, codingagent.ErrNone), errors.Is(err, codingagent.ErrNoDirectory), errors.Is(err, space.ErrMissing):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, codingagent.ErrDecided), errors.Is(err, codingagent.ErrNothing), errors.Is(err, space.ErrNotConnected), errors.Is(err, rooms.ErrNobody):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, rooms.ErrPlaced):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, codingagent.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, codingagent.ErrNotMade):
		return connect.NewError(connect.CodePermissionDenied, err)
	case refused:
		return connect.NewError(connect.CodeInvalidArgument, bad)
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeUnavailable, errors.New("the machine did not answer in time"))
	}
	return spaceError(err)
}

// vendors are the programs by their names in the database.
var vendors = map[string]letterativ1.CodingVendor{
	"codex":       letterativ1.CodingVendor_CODING_VENDOR_CODEX,
	"claude":      letterativ1.CodingVendor_CODING_VENDOR_CLAUDE,
	"antigravity": letterativ1.CodingVendor_CODING_VENDOR_ANTIGRAVITY,
	"pi":          letterativ1.CodingVendor_CODING_VENDOR_PI,
}

func codingSettings(s driver.Settings) *letterativ1.CodingSettings {
	return &letterativ1.CodingSettings{Model: s.Model, Effort: s.Effort, Free: s.Free}
}

func settingsOf(s *letterativ1.CodingSettings) driver.Settings {
	return driver.Settings{Model: s.GetModel(), Effort: s.GetEffort(), Free: s.GetFree()}
}

func (s *codingAgentService) LookAround(ctx context.Context, req *connect.Request[letterativ1.LookAroundRequest]) (*connect.Response[letterativ1.LookAroundResponse], error) {
	in := req.Msg.GetSpaceId()
	if req.Msg.GetRoomId() != "" {
		in = req.Msg.GetRoomId()
	}
	id, err := parse(in)
	if err != nil {
		return nil, err
	}
	found := make([]codingagent.Standing, 1)
	if req.Msg.GetRoomId() != "" {
		found[0], err = s.Coding.Found(ctx, id[0])
	} else {
		found, err = s.Coding.LookAround(ctx, id[0], req.Msg.GetAgain())
	}
	if err != nil {
		return nil, codingError(err)
	}
	res := &letterativ1.LookAroundResponse{}
	for _, f := range found {
		res.Standings = append(res.Standings, standing(f))
	}
	return connect.NewResponse(res), nil
}

func standing(f codingagent.Standing) *letterativ1.CodingStanding {
	one := &letterativ1.CodingStanding{
		Vendor: vendors[f.Vendor], Installed: f.Installed, Version: space.Clean(f.Version), SignedIn: f.SignedIn, Model: space.Clean(f.Model), Effort: space.Clean(f.Effort),
		NotFree: space.Clean(f.NotFree), Failure: f.Failure,
	}
	for _, m := range f.Models {
		model := &letterativ1.CodingModel{Id: space.Clean(m.ID), Name: space.Clean(m.Name), Provider: space.Clean(m.Provider)}
		for _, e := range m.Efforts {
			model.Efforts = append(model.Efforts, space.Clean(e))
		}
		one.Models = append(one.Models, model)
		if m.Default && one.Model == "" {
			one.Model = model.Id
		}
	}
	return one
}

func (s *codingAgentService) ListCodingPrograms(ctx context.Context, req *connect.Request[letterativ1.ListCodingProgramsRequest]) (*connect.Response[letterativ1.ListCodingProgramsResponse], error) {
	id, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	found, err := s.Coding.Programs(ctx, id[0], req.Msg.GetAgain())
	if err != nil {
		return nil, codingError(err)
	}
	res := &letterativ1.ListCodingProgramsResponse{}
	for _, f := range found {
		one := &letterativ1.CodingProgram{Standing: standing(f.Standing), ByCode: f.ByCode}
		if f.Code != nil {
			one.SignIn = codingSignIn(*f.Code)
		}
		res.Programs = append(res.Programs, one)
	}
	return connect.NewResponse(res), nil
}

func codingSignIn(c driver.Code) *letterativ1.CodingSignIn {
	return &letterativ1.CodingSignIn{Url: c.URL, Code: c.Code, Failed: c.Failed != ""}
}

func (s *codingAgentService) BeginCodingSignIn(ctx context.Context, req *connect.Request[letterativ1.BeginCodingSignInRequest]) (*connect.Response[letterativ1.BeginCodingSignInResponse], error) {
	id, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	c, err := s.Coding.BeginSignIn(ctx, id[0], vendorOf(req.Msg.GetVendor()))
	if err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.BeginCodingSignInResponse{SignIn: codingSignIn(c)}), nil
}

func (s *codingAgentService) CancelCodingSignIn(ctx context.Context, req *connect.Request[letterativ1.CancelCodingSignInRequest]) (*connect.Response[letterativ1.CancelCodingSignInResponse], error) {
	id, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	if err := s.Coding.CancelSignIn(ctx, id[0], vendorOf(req.Msg.GetVendor())); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.CancelCodingSignInResponse{}), nil
}

var unknowns = map[driver.Reason]letterativ1.CodingUnknown{
	"":                      letterativ1.CodingUnknown_CODING_UNKNOWN_UNSPECIFIED,
	driver.ReasonNoWay:      letterativ1.CodingUnknown_CODING_UNKNOWN_NO_WAY,
	driver.ReasonTooOften:   letterativ1.CodingUnknown_CODING_UNKNOWN_TOO_OFTEN,
	driver.ReasonSignedOut:  letterativ1.CodingUnknown_CODING_UNKNOWN_SIGNED_OUT,
	driver.ReasonNotAllowed: letterativ1.CodingUnknown_CODING_UNKNOWN_NOT_ALLOWED,
	driver.ReasonLate:       letterativ1.CodingUnknown_CODING_UNKNOWN_LATE,
	driver.ReasonNetwork:    letterativ1.CodingUnknown_CODING_UNKNOWN_NETWORK,
	driver.ReasonOther:      letterativ1.CodingUnknown_CODING_UNKNOWN_OTHER,
}

func (s *codingAgentService) GetCodingAccount(ctx context.Context, req *connect.Request[letterativ1.GetCodingAccountRequest]) (*connect.Response[letterativ1.GetCodingAccountResponse], error) {
	r := req.Msg
	var a codingagent.Account
	var why driver.Reason
	if r.GetSpaceId() != "" {
		id, err := parse(r.GetSpaceId())
		if err != nil {
			return nil, err
		}
		a, why, err = s.Coding.AccountAt(ctx, id[0], vendorOf(r.GetVendor()), r.GetAgain())
		if err != nil {
			return nil, codingError(err)
		}
	} else if id, err := parse(r.GetRoomId()); err != nil {
		return nil, err
	} else if a, why, err = s.Coding.AccountIn(ctx, id[0], r.GetAgain()); err != nil {
		return nil, codingError(err)
	}
	out := &letterativ1.CodingAccount{SignedIn: a.SignedIn, ByUse: a.Paid == driver.ByUse, Plan: a.Plan, At: timestamppb.New(a.At)}
	for _, w := range a.Windows {
		one := &letterativ1.CodingQuota{Group: w.Group, Minutes: int32(w.Minutes), Used: w.Used} //nolint:gosec // it is a year at most
		if !w.Resets.IsZero() {
			one.ResetsAt = timestamppb.New(w.Resets)
		}
		out.Quotas = append(out.Quotas, one)
	}
	return connect.NewResponse(&letterativ1.GetCodingAccountResponse{Account: out, Unknown: unknowns[why]}), nil
}

func (s *codingAgentService) ListRecentPlaces(ctx context.Context, _ *connect.Request[letterativ1.ListRecentPlacesRequest]) (*connect.Response[letterativ1.ListRecentPlacesResponse], error) {
	places, err := s.Coding.RecentPlaces(ctx)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListRecentPlacesResponse{}
	for _, p := range places {
		res.Places = append(res.Places, &letterativ1.RecentPlace{SpaceId: p.Space.String(), Directory: p.Directory})
	}
	return connect.NewResponse(res), nil
}

func (s *codingAgentService) ListDirectories(ctx context.Context, req *connect.Request[letterativ1.ListDirectoriesRequest]) (*connect.Response[letterativ1.ListDirectoriesResponse], error) {
	id, err := parse(req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	d, err := s.Coding.Directories(ctx, id[0], req.Msg.GetPath(), req.Msg.GetPrefix())
	if err != nil {
		return nil, codingError(err)
	}
	res := &letterativ1.ListDirectoriesResponse{Path: d.Path, More: d.More}
	for _, one := range d.In {
		res.Directories = append(res.Directories, &letterativ1.Directory{Name: one.Name, Repository: one.Repository})
	}
	return connect.NewResponse(res), nil
}

func (s *codingAgentService) OpenCodingRoom(ctx context.Context, req *connect.Request[letterativ1.OpenCodingRoomRequest]) (*connect.Response[letterativ1.OpenCodingRoomResponse], error) {
	ids, err := parse(req.Msg.GetId(), req.Msg.GetSpaceId())
	if err != nil {
		return nil, err
	}
	files, err := parse(req.Msg.GetFileIds()...)
	if err != nil {
		return nil, err
	}
	o := codingagent.Opening{
		ID: ids[0], Files: files, Space: ids[1], Directory: req.Msg.GetDirectory(), Create: req.Msg.GetCreateDirectory(), Settings: settingsOf(req.Msg.GetSettings()),
		Text: req.Msg.GetText(), TZ: req.Msg.GetTimeZone(), Language: req.Msg.GetLanguage(),
	}
	if id := req.Msg.GetAgentId(); id != "" {
		agent, err := parse(id)
		if err != nil {
			return nil, err
		}
		o.Agent = agent[0]
	}
	o.Vendor = vendorOf(req.Msg.GetVendor())
	if err := s.Coding.Open(ctx, o); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.OpenCodingRoomResponse{}), nil
}

// vendorOf is a program by its name in the database; empty for none.
func vendorOf(one letterativ1.CodingVendor) string {
	for name, v := range vendors {
		if v == one {
			return name
		}
	}
	return ""
}

func (s *codingAgentService) InviteCodingAgent(ctx context.Context, req *connect.Request[letterativ1.InviteCodingAgentRequest]) (*connect.Response[letterativ1.InviteCodingAgentResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	o, err := joining(req.Msg)
	if err != nil {
		return nil, err
	}
	if err := s.Coding.Join(ctx, room[0], o); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.InviteCodingAgentResponse{}), nil
}

// joining is a coding agent that the user brings into a room that is there.
func joining(r *letterativ1.InviteCodingAgentRequest) (codingagent.Opening, error) {
	id, err := parse(r.GetId())
	if err != nil {
		return codingagent.Opening{}, err
	}
	o := codingagent.Opening{ID: id[0], Vendor: vendorOf(r.GetVendor()), Settings: settingsOf(r.GetSettings()), Language: r.GetLanguage(), Create: r.GetCreateDirectory()}
	o.Space, o.Directory, err = placeOf(r)
	return o, err
}

// placeOf is the Space and the directory that a request names; none when it names no
// Space.
func placeOf(r interface {
	GetSpaceId() string
	GetDirectory() string
}) (uuid.UUID, string, error) {
	if r.GetSpaceId() == "" {
		return uuid.Nil, "", nil
	}
	in, err := parse(r.GetSpaceId())
	if err != nil {
		return uuid.Nil, "", err
	}
	return in[0], r.GetDirectory(), nil
}

func (s *codingAgentService) ChangeCodingAgent(ctx context.Context, req *connect.Request[letterativ1.ChangeCodingAgentRequest]) (*connect.Response[letterativ1.ChangeCodingAgentResponse], error) {
	id, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	if err := s.Coding.Change(ctx, id[0], settingsOf(req.Msg.GetSettings())); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.ChangeCodingAgentResponse{}), nil
}

func (s *codingAgentService) ListTurns(ctx context.Context, req *connect.Request[letterativ1.ListTurnsRequest]) (*connect.Response[letterativ1.ListTurnsResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	var before uuid.UUID
	if req.Msg.GetBefore() != "" {
		ids, err := parse(req.Msg.GetBefore())
		if err != nil {
			return nil, err
		}
		before = ids[0]
	}
	found, err := s.Coding.Turns(ctx, room[0], before)
	if err != nil {
		return nil, codingError(err)
	}
	res := &letterativ1.ListTurnsResponse{More: found.More}
	for i := range found.Turns {
		res.Turns = append(res.Turns, codingTurn(&found.Turns[i]))
	}
	for i := range found.Compactions {
		res.Compactions = append(res.Compactions, codingCompaction(&found.Compactions[i]))
	}
	return connect.NewResponse(res), nil
}

func (s *codingAgentService) ListSteps(ctx context.Context, req *connect.Request[letterativ1.ListStepsRequest]) (*connect.Response[letterativ1.ListStepsResponse], error) {
	turn, err := parse(req.Msg.GetTurnId())
	if err != nil {
		return nil, err
	}
	steps, revision, err := s.Coding.Steps(ctx, turn[0], req.Msg.GetAfterRevision())
	if err != nil {
		return nil, codingError(err)
	}
	res := &letterativ1.ListStepsResponse{Revision: revision}
	for i := range steps {
		res.Steps = append(res.Steps, codingStep(&steps[i]))
	}
	return connect.NewResponse(res), nil
}

func (s *codingAgentService) GetStep(ctx context.Context, req *connect.Request[letterativ1.GetStepRequest]) (*connect.Response[letterativ1.GetStepResponse], error) {
	step, err := s.Coding.Step(ctx, req.Msg.GetId())
	if err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.GetStepResponse{Step: codingStep(&step)}), nil
}

func (s *codingAgentService) Answer(ctx context.Context, req *connect.Request[letterativ1.AnswerRequest]) (*connect.Response[letterativ1.AnswerResponse], error) {
	id, err := parse(req.Msg.GetRequestId())
	if err != nil {
		return nil, err
	}
	how := map[letterativ1.AnswerRequest_Verdict]driver.Verdict{
		letterativ1.AnswerRequest_VERDICT_APPROVE:      driver.Approve,
		letterativ1.AnswerRequest_VERDICT_APPROVE_ROOM: driver.ApproveRoom,
		letterativ1.AnswerRequest_VERDICT_DENY:         driver.Deny,
	}[req.Msg.GetVerdict()]
	if err := s.Coding.Answer(ctx, id[0], how, req.Msg.GetReason()); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.AnswerResponse{}), nil
}

func (s *codingAgentService) ListAsks(ctx context.Context, req *connect.Request[letterativ1.ListAsksRequest]) (*connect.Response[letterativ1.ListAsksResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	var before uuid.UUID
	if req.Msg.GetBefore() != "" {
		ids, err := parse(req.Msg.GetBefore())
		if err != nil {
			return nil, err
		}
		before = ids[0]
	}
	asks, all, err := s.Coding.Asks(ctx, room[0], before)
	if err != nil {
		return nil, codingError(err)
	}
	res := &letterativ1.ListAsksResponse{Count: int32(all)} //nolint:gosec // counted by the database as such
	for i := range asks {
		a := &asks[i]
		one := &letterativ1.ListAsksResponse_Ask{Request: codingRequest(&a.Request), StepId: a.Step}
		if a.Step != 0 {
			one.TurnId = a.Turn.String()
		}
		if a.Answered != nil {
			one.AnsweredAt = timestamppb.New(*a.Answered)
		}
		res.Asks = append(res.Asks, one)
	}
	return connect.NewResponse(res), nil
}

func (s *codingAgentService) EndCodingTasks(ctx context.Context, req *connect.Request[letterativ1.EndCodingTasksRequest]) (*connect.Response[letterativ1.EndCodingTasksResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	if err := s.Coding.EndTasks(ctx, room[0], req.Msg.GetStepIds()); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.EndCodingTasksResponse{}), nil
}

func (s *codingAgentService) CompactCodingAgent(ctx context.Context, req *connect.Request[letterativ1.CompactCodingAgentRequest]) (*connect.Response[letterativ1.CompactCodingAgentResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	if err := s.Coding.Compact(ctx, room[0]); err != nil {
		return nil, codingError(err)
	}
	return connect.NewResponse(&letterativ1.CompactCodingAgentResponse{}), nil
}

func codingCompaction(k *codingagent.Compaction) *letterativ1.CodingCompaction {
	return &letterativ1.CodingCompaction{
		Id: k.ID.String(), CodingAgentId: k.Of.String(), State: codingStates[k.State], BeganAt: when(k.Began), Problem: codingProblem(k.Problem),
		AfterEvent: k.After, TokensBefore: k.Before, TokensAfter: k.Now,
	}
}

func codingAgent(a *codingagent.Agent) *letterativ1.CodingAgent {
	out := &letterativ1.CodingAgent{
		Id: a.ID.String(), Vendor: vendors[a.Vendor], SpaceName: a.SpaceName, Directory: a.Directory, Settings: codingSettings(a.Settings),
		Stopping: a.Stopping, Problem: codingProblem(a.Problem), Revision: a.Revision, Away: a.Away, Own: a.Own,
	}
	if a.Space != uuid.Nil {
		out.SpaceId = a.Space.String()
	}
	if a.Turn != nil {
		out.Turn = codingTurn(a.Turn)
	}
	for i := range a.Requests {
		out.Requests = append(out.Requests, codingRequest(&a.Requests[i]))
	}
	if a.Context.Tokens > 0 {
		out.Context = &letterativ1.CodingContext{Tokens: a.Context.Tokens, Window: a.Context.Window, Limit: a.Context.Limit}
	}
	if a.Compaction != nil {
		out.Compaction = codingCompaction(a.Compaction)
	}
	for i := range a.Tasks {
		t := &a.Tasks[i]
		out.Tasks = append(out.Tasks, &letterativ1.CodingTask{Step: codingStep(&t.Shown), TurnId: t.Turn.String(), By: t.By, CanEnd: t.CanEnd, Ending: t.Ending, Resisted: t.Resisted})
	}
	return out
}

var codingProblems = map[string]letterativ1.CodingProblem_Kind{
	driver.ProblemSignedOut:      letterativ1.CodingProblem_KIND_SIGNED_OUT,
	driver.ProblemMissing:        letterativ1.CodingProblem_KIND_MISSING,
	driver.ProblemLimit:          letterativ1.CodingProblem_KIND_LIMIT,
	driver.ProblemModel:          letterativ1.CodingProblem_KIND_MODEL,
	driver.ProblemBusy:           letterativ1.CodingProblem_KIND_BUSY,
	driver.ProblemDirectory:      letterativ1.CodingProblem_KIND_DIRECTORY,
	driver.ProblemNotFree:        letterativ1.CodingProblem_KIND_NOT_FREE,
	driver.ProblemEnded:          letterativ1.CodingProblem_KIND_ENDED,
	codingagent.ProblemExclusive: letterativ1.CodingProblem_KIND_EXCLUSIVE,
	codingagent.ProblemLeft:      letterativ1.CodingProblem_KIND_LEFT,
	codingagent.ProblemTaken:     letterativ1.CodingProblem_KIND_TAKEN,
	driver.ProblemNothing:        letterativ1.CodingProblem_KIND_NOTHING,
	codingagent.ProblemLate:      letterativ1.CodingProblem_KIND_LATE,
	driver.ProblemOther:          letterativ1.CodingProblem_KIND_OTHER,
}

func codingProblem(p *driver.Problem) *letterativ1.CodingProblem {
	if p == nil {
		return nil
	}
	kind, ok := codingProblems[p.Kind]
	if !ok {
		kind = letterativ1.CodingProblem_KIND_OTHER
	}
	return &letterativ1.CodingProblem{Kind: kind, Detail: p.Detail}
}

var codingStates = map[driver.State]letterativ1.CodingState{
	driver.Running:    letterativ1.CodingState_CODING_STATE_RUNNING,
	driver.Done:       letterativ1.CodingState_CODING_STATE_DONE,
	driver.Failed:     letterativ1.CodingState_CODING_STATE_FAILED,
	driver.Stopped:    letterativ1.CodingState_CODING_STATE_STOPPED,
	driver.Unanswered: letterativ1.CodingState_CODING_STATE_UNANSWERED,
}

var codingKinds = map[driver.Kind]letterativ1.CodingStep_Kind{
	driver.Words:      letterativ1.CodingStep_KIND_WORDS,
	driver.Thought:    letterativ1.CodingStep_KIND_THOUGHT,
	driver.Command:    letterativ1.CodingStep_KIND_COMMAND,
	driver.Edit:       letterativ1.CodingStep_KIND_EDIT,
	driver.Look:       letterativ1.CodingStep_KIND_LOOK,
	driver.Web:        letterativ1.CodingStep_KIND_WEB,
	driver.Tool:       letterativ1.CodingStep_KIND_TOOL,
	driver.Agent:      letterativ1.CodingStep_KIND_AGENT,
	driver.Plan:       letterativ1.CodingStep_KIND_PLAN,
	driver.Compact:    letterativ1.CodingStep_KIND_COMPACT,
	driver.Notice:     letterativ1.CodingStep_KIND_NOTICE,
	codingagent.Heard: letterativ1.CodingStep_KIND_HEARD,
	codingagent.Asked: letterativ1.CodingStep_KIND_ASKED,
}

func when(at *time.Time) *timestamppb.Timestamp {
	if at == nil {
		return nil
	}
	return timestamppb.New(*at)
}

// count fits a number a machine has told into the API's.
func count(n int) int32 {
	return int32(min(max(n, 0), 1<<31-1)) //nolint:gosec // bounded right here
}

func codingTurn(t *codingagent.Turn) *letterativ1.CodingTurn {
	out := &letterativ1.CodingTurn{
		Id: t.ID.String(), CodingAgentId: t.Of.String(), State: codingStates[t.State], Settings: codingSettings(t.Settings), StartedAt: timestamppb.New(t.Started), EndedAt: when(t.Ended),
		Problem: codingProblem(t.Problem), AfterEvent: t.After, Steps: count(t.Steps), Files: count(t.Files), Added: count(t.Added), Removed: count(t.Removed),
	}
	if t.At != nil {
		out.At = codingStep(t.At)
	}
	for i := range t.Agents {
		out.Agents = append(out.Agents, codingStep(&t.Agents[i]))
	}
	return out
}

func codingStep(s *codingagent.Shown) *letterativ1.CodingStep {
	out := &letterativ1.CodingStep{
		Id: s.ID, Key: s.Key, Kind: codingKinds[s.Kind], State: codingStates[s.State], Parent: s.Parent, StartedAt: timestamppb.New(s.Started), EndedAt: when(s.Ended), Brief: s.Brief,
		Name: s.Name, Detail: s.Detail, Text: s.Text, Command: s.Command, Directory: s.Directory, Input: string(s.Input), Output: s.Output, OutputCut: s.Cut,
		Files: codingFiles(s.Files), Event: s.Event, PicturesUnkept: count(s.Unkept),
	}
	if s.ExitCode != nil {
		code := int32(*s.ExitCode) //nolint:gosec // an exit code
		out.ExitCode = &code
	}
	for _, f := range s.Pictures {
		out.Pictures = append(out.Pictures, file(f))
	}
	for _, i := range s.Items {
		out.Plan = append(out.Plan, &letterativ1.CodingPlanItem{Text: i.Text, State: map[string]letterativ1.CodingPlanItem_State{
			"doing": letterativ1.CodingPlanItem_STATE_DOING, "done": letterativ1.CodingPlanItem_STATE_DONE, "open": letterativ1.CodingPlanItem_STATE_OPEN,
		}[i.State]})
	}
	if s.Request != nil {
		out.Request = codingRequest(s.Request)
	}
	return out
}

func codingFile(f driver.File) *letterativ1.CodingFile {
	return &letterativ1.CodingFile{Path: f.Path, From: f.From, Diff: f.Diff, Added: count(f.Added), Removed: count(f.Removed), Kind: fileKinds[f.Kind]}
}

func codingFiles(files []driver.File) []*letterativ1.CodingFile {
	out := make([]*letterativ1.CodingFile, len(files))
	for i, f := range files {
		out[i] = codingFile(f)
	}
	return out
}

func codingRequest(r *codingagent.Request) *letterativ1.CodingRequest {
	return &letterativ1.CodingRequest{
		Id: r.ID.String(), Kind: codingKinds[r.Kind], Command: r.Command, Directory: r.Directory, Files: codingFiles(r.Files), Name: r.Name, Input: string(r.Input),
		Why: r.Why, Scope: r.Scope, Reason: r.Reason, AskedAt: timestamppb.New(r.Asked), Step: r.Whole, State: map[string]letterativ1.CodingRequest_State{
			"waiting": letterativ1.CodingRequest_STATE_WAITING, "gone": letterativ1.CodingRequest_STATE_GONE, string(driver.Approve): letterativ1.CodingRequest_STATE_APPROVED,
			string(driver.ApproveRoom): letterativ1.CodingRequest_STATE_APPROVED_ROOM, string(driver.Deny): letterativ1.CodingRequest_STATE_DENIED,
		}[r.State],
		Cut: r.Cut,
	}
}
