package rpcapi

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/clock"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

// heartbeat is shorter than the idle timeouts of common reverse proxies.
const heartbeat = 15 * time.Second

type system struct{ Options }

func (s *system) Watch(ctx context.Context, _ *connect.Request[letterativ1.WatchRequest], stream *connect.ServerStream[letterativ1.WatchResponse]) error {
	for {
		if err := stream.Send(&letterativ1.WatchResponse{Version: s.Version, StartedAt: timestamppb.New(s.StartedAt)}); err != nil {
			return err
		}
		if err := clock.Sleep(ctx, s.Clock, heartbeat); err != nil {
			return nil // the page left, or the core is stopping
		}
	}
}
