package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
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
			res.Private = remembered(v)
		case v.Text == "":
			res.Gone = append(res.Gone, remembered(v))
		default:
			res.Notes = append(res.Notes, remembered(v))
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

func (s *memoryService) ListPersonMemories(ctx context.Context, req *connect.Request[letterativ1.ListPersonMemoriesRequest]) (*connect.Response[letterativ1.ListPersonMemoriesResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := memory.People(ctx, s.Pool, ids[0])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListPersonMemoriesResponse{}
	for _, n := range all {
		res.People = append(res.People, &letterativ1.PersonMemory{PersonId: n.Person.String(), Name: n.Name, Handle: n.Handle, Platform: n.Platform, Memory: aboutPerson(n)})
	}
	return connect.NewResponse(res), nil
}

func (s *memoryService) ListPersonMemoryVersions(ctx context.Context, req *connect.Request[letterativ1.ListPersonMemoryVersionsRequest]) (*connect.Response[letterativ1.ListPersonMemoryVersionsResponse], error) {
	ids, err := parse(req.Msg.GetAgentId(), req.Msg.GetPersonId())
	if err != nil {
		return nil, err
	}
	all, err := memory.PersonVersions(ctx, s.Pool, ids[0], ids[1])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListPersonMemoryVersionsResponse{}
	for _, n := range all {
		res.Versions = append(res.Versions, aboutPerson(n))
	}
	return connect.NewResponse(res), nil
}

func (s *memoryService) GetPublicMemory(ctx context.Context, req *connect.Request[letterativ1.GetPublicMemoryRequest]) (*connect.Response[letterativ1.GetPublicMemoryResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := s.Agents.PublicMemory(ctx, ids[0])
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.GetPublicMemoryResponse{Versions: shared(all), Max: memory.MaxPublic}), nil
}

func (s *memoryService) SetPublicMemory(ctx context.Context, req *connect.Request[letterativ1.SetPublicMemoryRequest]) (*connect.Response[letterativ1.SetPublicMemoryResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	switch err := s.Agents.SetPublicMemory(ctx, ids[0], req.Msg.GetText(), int(req.Msg.GetBasedOn())); {
	case errors.Is(err, agents.ErrNobody):
		return nil, connect.NewError(connect.CodeNotFound, err)
	case err != nil:
		return nil, notSet(err)
	}
	return connect.NewResponse(&letterativ1.SetPublicMemoryResponse{}), nil
}

// notSet is what the page is told when a text of the user's was not written.
func notSet(err error) error {
	switch {
	case errors.Is(err, memory.ErrChanged):
		return connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, memory.ErrLong):
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return err
}

// shared are the versions of what an agent and the user both write.
func shared(all []memory.Shared) []*letterativ1.Memory {
	out := make([]*letterativ1.Memory, len(all))
	for i, v := range all {
		out[i] = remembered(memory.Version{Version: v.Version, Text: v.Text, At: v.At})
		out[i].ByUser = v.ByUser
	}
	return out
}

func aboutPerson(n memory.Person) *letterativ1.Memory {
	return remembered(memory.Version{Version: n.Version, Text: n.Text, At: n.At})
}

func remembered(v memory.Version) *letterativ1.Memory {
	return &letterativ1.Memory{Name: v.Name, Version: int32(v.Version), Text: v.Text, At: timestamppb.New(v.At)} //nolint:gosec // stored in 32 bits
}
