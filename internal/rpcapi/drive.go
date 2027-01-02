package rpcapi

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/rooms"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type driveService struct{ Options }

func (s *driveService) ListDriveFiles(ctx context.Context, req *connect.Request[letterativ1.ListDriveFilesRequest]) (*connect.Response[letterativ1.ListDriveFilesResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	all, err := drive.All(ctx, s.Pool, ids[0])
	if err != nil {
		return nil, err
	}
	of, err := rooms.Directories(ctx, s.Pool, ids[0])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListDriveFilesResponse{}
	for _, f := range all {
		if name, _, in := strings.Cut(f.Path, "/"); in && of[name] != "" {
			res.Outside = append(res.Outside, &letterativ1.DriveDirectory{Name: name, Of: of[name]})
			delete(of, name) // told once
		}
		res.Files = append(res.Files, &letterativ1.DriveFile{Path: f.Path, Size: f.Size, Type: f.Type, ModifiedAt: timestamppb.New(f.Modified), FileId: f.ID.String()})
	}
	return connect.NewResponse(res), nil
}
