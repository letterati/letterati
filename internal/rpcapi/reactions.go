package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

// SetReaction stands in for what is written elsewhere at this time.
func (*conversationService) SetReaction(context.Context, *connect.Request[letterativ1.SetReactionRequest]) (*connect.Response[letterativ1.SetReactionResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("not yet"))
}
