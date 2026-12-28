package rpcapi

import (
	"context"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/jobs"
	"github.com/letterati/letterati/internal/llm"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type jobService struct{ Options }

const (
	jobPage = 50
	// jobTotalDays is how far back the totals go.
	jobTotalDays = 30
)

// jobStates are how a job can have ended besides being refused by its provider.
var jobStates = map[string]letterativ1.Job_State{
	jobs.OK: letterativ1.Job_STATE_DONE, jobs.Empty: letterativ1.Job_STATE_EMPTY, jobs.Late: letterativ1.Job_STATE_LATE,
	jobs.Stopped: letterativ1.Job_STATE_STOPPED, jobs.Interrupted: letterativ1.Job_STATE_INTERRUPTED,
}

func (s *jobService) ListJobs(ctx context.Context, req *connect.Request[letterativ1.ListJobsRequest]) (*connect.Response[letterativ1.ListJobsResponse], error) {
	r, err := s.reader(ctx, req.Msg.GetAgentId(), 0)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.Pool)
	list, err := q.JobsBefore(ctx, dbq.JobsBeforeParams{AgentID: r.agent.ID, Purpose: req.Msg.GetPurpose(), Before: req.Msg.GetBefore(), Most: jobPage + 1})
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListJobsResponse{Older: len(list) > jobPage}
	for _, j := range list[:min(len(list), jobPage)] {
		res.Jobs = append(res.Jobs, jobOf(j))
	}
	if req.Msg.GetBefore() != 0 {
		return connect.NewResponse(res), nil
	}
	if res.Purposes, err = q.JobPurposes(ctx, r.agent.ID); err != nil {
		return nil, err
	}
	totals, err := q.JobTotals(ctx, dbq.JobTotalsParams{AgentID: r.agent.ID, Since: s.Clock.Now().AddDate(0, 0, -jobTotalDays)})
	if err != nil {
		return nil, err
	}
	res.TotalDays = jobTotalDays
	for _, t := range totals {
		of := &letterativ1.JobTotal{Purpose: t.Purpose, Provider: t.Provider, Model: t.Model, Jobs: count(int(t.Jobs)), Failed: count(int(t.Failed)), Unpriced: count(int(t.Unpriced))}
		if t.InputTokens > 0 { // no call has none: then nothing was counted
			of.InputTokens, of.OutputTokens = &t.InputTokens, &t.OutputTokens
		}
		if t.Priced > 0 {
			of.Cost = &t.Cost
		}
		res.Totals = append(res.Totals, of)
	}
	return connect.NewResponse(res), nil
}

func jobOf(j dbq.Job) *letterativ1.Job {
	out := &letterativ1.Job{
		Id: j.ID, Began: timestamppb.New(j.BeganAt), Purpose: j.Purpose, Provider: j.Provider, Model: j.Model, State: letterativ1.Job_STATE_GOING_ON,
		TookMs: j.TookMs, InputTokens: j.InputTokens, CachedTokens: j.CachedTokens, OutputTokens: j.OutputTokens, Cost: j.Cost,
	}
	if j.Result != nil {
		var known bool
		if out.State, known = jobStates[*j.Result]; !known {
			out.State, out.Why = letterativ1.Job_STATE_FAILED, kinds[llm.ErrorKind(*j.Result)].kind
		}
	}
	return out
}
