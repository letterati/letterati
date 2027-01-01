package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/space"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type workplaceService struct{ Options }

func workplaceError(err error) error {
	if errors.Is(err, space.ErrOutside) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return codingError(err)
}

var sights = map[codingagent.Sight]letterativ1.GetWorkplaceResponse_Sight{
	codingagent.SightOpen:    letterativ1.GetWorkplaceResponse_SIGHT_OPEN,
	codingagent.SightStopped: letterativ1.GetWorkplaceResponse_SIGHT_STOPPED,
	codingagent.SightAway:    letterativ1.GetWorkplaceResponse_SIGHT_AWAY,
	codingagent.SightGone:    letterativ1.GetWorkplaceResponse_SIGHT_GONE,
	codingagent.SightShut:    letterativ1.GetWorkplaceResponse_SIGHT_SHUT,
}

func (s *workplaceService) GetWorkplace(ctx context.Context, req *connect.Request[letterativ1.GetWorkplaceRequest]) (*connect.Response[letterativ1.GetWorkplaceResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	w, err := s.Coding.Workplace(ctx, room[0])
	if err != nil {
		return nil, workplaceError(err)
	}
	res := &letterativ1.GetWorkplaceResponse{Sight: sights[w.Sight], Directory: []byte(w.Directory), Repository: w.Repository, Recent: []byte(w.Recent)}
	for _, t := range w.Trees {
		res.Trees = append(res.Trees, &letterativ1.Worktree{Path: []byte(t.Path), Branch: t.Branch})
	}
	return connect.NewResponse(res), nil
}

var changeKinds = map[space.ChangeKind]letterativ1.ChangedFile_Kind{
	space.KindAdd:    letterativ1.ChangedFile_KIND_ADD,
	space.KindChange: letterativ1.ChangedFile_KIND_CHANGE,
	space.KindDelete: letterativ1.ChangedFile_KIND_DELETE,
	space.KindRename: letterativ1.ChangedFile_KIND_RENAME,
}

var fileKinds = map[string]letterativ1.CodingFile_Kind{
	"create": letterativ1.CodingFile_KIND_CREATE,
	"change": letterativ1.CodingFile_KIND_CHANGE,
	"delete": letterativ1.CodingFile_KIND_DELETE,
}

func stepPlace(s codingagent.StepAt) *letterativ1.StepPlace {
	if s.Step == 0 {
		return nil
	}
	return &letterativ1.StepPlace{TurnId: s.Turn.String(), StepId: s.Step}
}

func (s *workplaceService) ListChanges(ctx context.Context, req *connect.Request[letterativ1.ListChangesRequest]) (*connect.Response[letterativ1.ListChangesResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	w, err := s.Coding.Work(ctx, room[0], string(req.Msg.GetTree()))
	if err != nil {
		return nil, workplaceError(err)
	}
	res := &letterativ1.ListChangesResponse{Against: w.Against, More: w.More, ReadAt: timestamppb.New(w.At)}
	for _, f := range w.Files {
		res.Files = append(res.Files, &letterativ1.ChangedFile{
			Path: []byte(f.Path), From: []byte(f.From), Kind: changeKinds[f.Kind], Added: count(f.Added), Removed: count(f.Removed),
			Binary: f.Binary, OldMode: f.Before, NewMode: f.Now, Step: stepPlace(f.StepAt),
		})
	}
	for _, f := range w.Edited {
		res.Edited = append(res.Edited, &letterativ1.EditedFile{Path: f.Path, Kind: fileKinds[f.Kind], Edits: count(f.Edits), Step: stepPlace(f.StepAt)})
	}
	return connect.NewResponse(res), nil
}

func (s *workplaceService) GetChange(ctx context.Context, req *connect.Request[letterativ1.GetChangeRequest]) (*connect.Response[letterativ1.GetChangeResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	diff, more, err := s.Coding.Diff(ctx, room[0], string(req.Msg.GetTree()), string(req.Msg.GetPath()), string(req.Msg.GetFrom()))
	if err != nil {
		return nil, workplaceError(err)
	}
	return connect.NewResponse(&letterativ1.GetChangeResponse{Diff: diff, More: more}), nil
}

func (s *workplaceService) ListEdits(ctx context.Context, req *connect.Request[letterativ1.ListEditsRequest]) (*connect.Response[letterativ1.ListEditsResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	edits, more, err := s.Coding.Edits(ctx, room[0], req.Msg.GetPath())
	if err != nil {
		return nil, workplaceError(err)
	}
	res := &letterativ1.ListEditsResponse{More: more}
	for _, e := range edits {
		res.Edits = append(res.Edits, &letterativ1.FileEdit{At: timestamppb.New(e.At), Step: stepPlace(e.StepAt), File: codingFile(e.File)})
	}
	return connect.NewResponse(res), nil
}

func (s *workplaceService) ListFiles(ctx context.Context, req *connect.Request[letterativ1.ListFilesRequest]) (*connect.Response[letterativ1.ListFilesResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	entries, more, err := s.Coding.Browse(ctx, room[0], string(req.Msg.GetTree()), string(req.Msg.GetPath()), req.Msg.GetIgnored())
	if err != nil {
		return nil, workplaceError(err)
	}
	res := &letterativ1.ListFilesResponse{More: more}
	for _, e := range entries {
		one := &letterativ1.TreeEntry{Name: []byte(e.Name), Kind: letterativ1.TreeEntry_KIND_OTHER, Size: e.Size, Target: e.Target, Ignored: e.Ignored}
		switch {
		case e.Dir:
			one.Kind = letterativ1.TreeEntry_KIND_DIRECTORY
		case e.Link:
			one.Kind = letterativ1.TreeEntry_KIND_LINK
		case e.File:
			one.Kind = letterativ1.TreeEntry_KIND_FILE
		}
		res.Files = append(res.Files, one)
	}
	return connect.NewResponse(res), nil
}

func (s *workplaceService) FindFiles(ctx context.Context, req *connect.Request[letterativ1.FindFilesRequest]) (*connect.Response[letterativ1.FindFilesResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	paths, err := s.Coding.FindFiles(ctx, room[0], req.Msg.GetWords())
	if err != nil {
		return nil, workplaceError(err)
	}
	return connect.NewResponse(&letterativ1.FindFilesResponse{Paths: paths}), nil
}

func (s *workplaceService) ReadFile(ctx context.Context, req *connect.Request[letterativ1.ReadFileRequest]) (*connect.Response[letterativ1.ReadFileResponse], error) {
	room, err := parse(req.Msg.GetRoomId())
	if err != nil {
		return nil, err
	}
	f, err := s.Coding.See(ctx, room[0], string(req.Msg.GetTree()), string(req.Msg.GetPath()), req.Msg.GetEdited())
	if err != nil {
		return nil, workplaceError(err)
	}
	res := &letterativ1.ReadFileResponse{Size: f.Size, Type: f.Type, More: f.More, ReadAt: timestamppb.New(f.At)}
	switch f.Kind {
	case codingagent.SeenText:
		res.Content = &letterativ1.ReadFileResponse_Text{Text: string(f.Data)}
	case codingagent.SeenPicture:
		res.Content = &letterativ1.ReadFileResponse_Picture{Picture: f.Data}
	case codingagent.SeenOther:
	}
	return connect.NewResponse(res), nil
}
