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
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	own, err := memory.Current(ctx, s.Pool, ids[0])
	if err != nil {
		return nil, err
	}
	public, err := memory.PublicVersions(ctx, s.Pool, ids[0])
	if err != nil {
		return nil, err
	}
	people, err := memory.People(ctx, s.Pool, ids[0])
	if err != nil {
		return nil, err
	}
	groups, err := memory.Groups(ctx, s.Pool, ids[0])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListMemoriesResponse{}
	for _, v := range own {
		switch {
		case v.Name == "":
			res.Private = remembered(v)
		case v.Text == "":
			res.Gone = append(res.Gone, remembered(v))
		default:
			res.Notes = append(res.Notes, remembered(v))
		}
	}
	if len(public) > 0 {
		res.Public = shared(public[:1])[0]
	}
	for _, n := range people {
		res.People = append(res.People, &letterativ1.PersonMemory{PersonId: n.Person.String(), Name: n.Name, Handle: n.Handle, Platform: n.Platform, Memory: aboutPerson(n)})
	}
	for _, g := range groups {
		res.Groups = append(res.Groups, &letterativ1.GroupMemory{GroupId: g.Group.String(), Name: g.Name, Platform: g.Platform, Memory: shared([]memory.Shared{g.Shared})[0]})
	}
	return connect.NewResponse(res), nil
}

func (s *memoryService) ListMemoryVersions(ctx context.Context, req *connect.Request[letterativ1.ListMemoryVersionsRequest]) (*connect.Response[letterativ1.ListMemoryVersionsResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := s.memoryVersions(ctx, ids[0], req.Msg)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListMemoryVersionsResponse{}
	for i, v := range all {
		was := ""
		if i+1 < len(all) {
			was = all[i+1].Text
		}
		res.Versions = append(res.Versions, &letterativ1.MemoryVersion{Memory: v, Changes: pieces(was, v.Text)})
	}
	for _, v := range all {
		v.Text = ""
	}
	return connect.NewResponse(res), nil
}

// memoryVersions are all there were of the one that is asked for, the newest first.
func (s *memoryService) memoryVersions(ctx context.Context, agent uuid.UUID, req *letterativ1.ListMemoryVersionsRequest) ([]*letterativ1.Memory, error) {
	switch of := req.GetOf().(type) {
	case *letterativ1.ListMemoryVersionsRequest_Public:
		all, err := memory.PublicVersions(ctx, s.Pool, agent)
		return shared(all), err
	case *letterativ1.ListMemoryVersionsRequest_GroupId:
		ids, err := parse(of.GroupId)
		if err != nil {
			return nil, err
		}
		all, err := memory.GroupVersions(ctx, s.Pool, agent, ids[0])
		return shared(all), err
	case *letterativ1.ListMemoryVersionsRequest_PersonId:
		ids, err := parse(of.PersonId)
		if err != nil {
			return nil, err
		}
		all, err := memory.PersonVersions(ctx, s.Pool, agent, ids[0])
		return each(all, aboutPerson), err
	}
	all, err := memory.Versions(ctx, s.Pool, agent, req.GetName())
	return each(all, remembered), err
}

func each[A, B any](all []A, as func(A) B) []B {
	out := make([]B, len(all))
	for i, one := range all {
		out[i] = as(one)
	}
	return out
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
		out[i] = remembered(memory.Version{Version: v.Version, Text: v.Text, Step: v.Step, At: v.At})
		out[i].ByUser = v.ByUser
	}
	return out
}

func aboutPerson(n memory.Person) *letterativ1.Memory {
	return remembered(memory.Version{Version: n.Version, Text: n.Text, Step: n.Step, At: n.At})
}

func remembered(v memory.Version) *letterativ1.Memory {
	return &letterativ1.Memory{Name: v.Name, Version: int32(v.Version), Text: v.Text, Step: v.Step, At: timestamppb.New(v.At)} //nolint:gosec // stored in 32 bits
}
