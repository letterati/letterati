package rpcapi

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/memory"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type memoryService struct{ Options }

func (s *memoryService) ListMemories(ctx context.Context, req *connect.Request[letterativ1.ListMemoriesRequest]) (*connect.Response[letterativ1.ListMemoriesResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := memory.Current(ctx, s.Pool, agent)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListMemoriesResponse{}
	for _, v := range all {
		switch {
		case v.Name == "":
			res.List = remembered(v)
		case v.Text == "":
			res.Gone = append(res.Gone, remembered(v))
		default:
			res.Documents = append(res.Documents, remembered(v))
		}
	}
	return connect.NewResponse(res), nil
}

func (s *memoryService) ListMemoryVersions(ctx context.Context, req *connect.Request[letterativ1.ListMemoryVersionsRequest]) (*connect.Response[letterativ1.ListMemoryVersionsResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := memory.Versions(ctx, s.Pool, agent, req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListMemoryVersionsResponse{}
	for _, v := range all {
		res.Versions = append(res.Versions, remembered(v))
	}
	return connect.NewResponse(res), nil
}

func (s *memoryService) ListNotes(ctx context.Context, req *connect.Request[letterativ1.ListNotesRequest]) (*connect.Response[letterativ1.ListNotesResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := memory.AllNotes(ctx, s.Pool, ids[0])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListNotesResponse{}
	for _, n := range all {
		res.Notes = append(res.Notes, &letterativ1.Notes{PersonId: n.Person.String(), Name: n.Name, Handle: n.Handle, Platform: n.Platform, Memory: noted(n)})
	}
	return connect.NewResponse(res), nil
}

func (s *memoryService) ListNotesVersions(ctx context.Context, req *connect.Request[letterativ1.ListNotesVersionsRequest]) (*connect.Response[letterativ1.ListNotesVersionsResponse], error) {
	ids, err := parse(req.Msg.GetAgentId(), req.Msg.GetPersonId())
	if err != nil {
		return nil, err
	}
	all, err := memory.NotesVersions(ctx, s.Pool, ids[0], ids[1])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListNotesVersionsResponse{}
	for _, n := range all {
		res.Versions = append(res.Versions, noted(n))
	}
	return connect.NewResponse(res), nil
}

func noted(n memory.Notes) *letterativ1.Memory {
	return remembered(memory.Version{Version: n.Version, Text: n.Text, At: n.At})
}

func remembered(v memory.Version) *letterativ1.Memory {
	return &letterativ1.Memory{Name: v.Name, Version: int32(v.Version), Text: v.Text, At: timestamppb.New(v.At)} //nolint:gosec // stored in 32 bits
}
