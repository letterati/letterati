package rpcapi

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/calls"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type callService struct{ Options }

const (
	callPage = 50
	// callTotalDays is how far back the totals go.
	callTotalDays = 30
)

// callStates are how a call can have ended besides being refused by its provider.
var callStates = map[string]letterativ1.Call_State{
	calls.OK: letterativ1.Call_STATE_DONE, calls.Empty: letterativ1.Call_STATE_EMPTY, calls.Late: letterativ1.Call_STATE_LATE,
	calls.Stopped: letterativ1.Call_STATE_STOPPED, calls.Interrupted: letterativ1.Call_STATE_INTERRUPTED,
}

func (s *callService) ListCalls(ctx context.Context, req *connect.Request[letterativ1.ListCallsRequest]) (*connect.Response[letterativ1.ListCallsResponse], error) {
	var of *uuid.UUID // all of them
	if req.Msg.GetAgentId() != "" {
		r, err := s.reader(ctx, req.Msg.GetAgentId(), 0)
		if err != nil {
			return nil, err
		}
		of = &r.agent.ID
	}
	q := dbq.New(s.Pool)
	list, err := q.CallsBefore(ctx, dbq.CallsBeforeParams{AgentID: of, Purpose: req.Msg.GetPurpose(), Before: req.Msg.GetBefore(), Most: callPage + 1})
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListCallsResponse{Older: len(list) > callPage}
	for _, c := range list[:min(len(list), callPage)] {
		res.Calls = append(res.Calls, callOf(c))
	}
	if req.Msg.GetBefore() != 0 {
		return connect.NewResponse(res), nil
	}
	if res.Purposes, err = q.CallPurposes(ctx, of); err != nil {
		return nil, err
	}
	totals, err := q.CallTotals(ctx, dbq.CallTotalsParams{AgentID: of, Since: s.Clock.Now().AddDate(0, 0, -callTotalDays)})
	if err != nil {
		return nil, err
	}
	res.TotalDays = callTotalDays
	for _, t := range totals {
		total := &letterativ1.CallTotal{Purpose: t.Purpose, Provider: t.Provider, Model: t.Model, Calls: count(int(t.Calls)), Failed: count(int(t.Failed)), Unpriced: count(int(t.Unpriced))}
		if t.InputTokens > 0 { // no call has none: then nothing was counted
			total.InputTokens, total.OutputTokens = &t.InputTokens, &t.OutputTokens
		}
		if t.Priced > 0 {
			total.Cost = &t.Cost
		}
		res.Totals = append(res.Totals, total)
	}
	return connect.NewResponse(res), nil
}

func callOf(c dbq.ModelCall) *letterativ1.Call {
	out := &letterativ1.Call{
		Id: c.ID, Began: timestamppb.New(c.BeganAt), Purpose: c.Purpose, Provider: c.Provider, Model: c.Model, State: letterativ1.Call_STATE_GOING_ON,
		TookMs: c.TookMs, InputTokens: c.InputTokens, CachedTokens: c.CachedTokens, OutputTokens: c.OutputTokens, Cost: c.Cost,
	}
	if c.AgentID != nil {
		out.AgentId = c.AgentID.String()
	}
	if c.Result != nil {
		var known bool
		if out.State, known = callStates[*c.Result]; !known {
			out.State, out.Why = letterativ1.Call_STATE_FAILED, kinds[llm.ErrorKind(*c.Result)].kind
		}
	}
	return out
}
