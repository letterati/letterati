package rpcapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/secrets"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type secretService struct{ Options }

func (s *secretService) GetSecretRequest(ctx context.Context, req *connect.Request[letterativ1.GetSecretRequestRequest]) (*connect.Response[letterativ1.GetSecretRequestResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	r, err := s.Secrets.Get(ctx, ids[0])
	if err != nil {
		return nil, secretError(err)
	}
	return connect.NewResponse(&letterativ1.GetSecretRequestResponse{Request: s.secret(r)}), nil
}

func (s *secretService) ProvideSecret(ctx context.Context, req *connect.Request[letterativ1.ProvideSecretRequest]) (*connect.Response[letterativ1.ProvideSecretResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	r, err := s.Secrets.Provide(ctx, ids[0], req.Msg.GetValues(), req.Msg.GetReplace())
	if err != nil {
		return nil, secretError(err)
	}
	return connect.NewResponse(&letterativ1.ProvideSecretResponse{Request: s.secret(r)}), nil
}

func (s *secretService) DeclineSecret(ctx context.Context, req *connect.Request[letterativ1.DeclineSecretRequest]) (*connect.Response[letterativ1.DeclineSecretResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.Secrets.Decline(ctx, ids[0]); err != nil {
		return nil, secretError(err)
	}
	return connect.NewResponse(&letterativ1.DeclineSecretResponse{}), nil
}

func secretError(err error) error {
	switch {
	case errors.Is(err, secrets.ErrNone):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, secrets.ErrOver):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, secrets.ErrValue):
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return err
}

var secretStates = map[string]letterativ1.SecretRequest_State{
	secrets.Open: letterativ1.SecretRequest_STATE_OPEN, secrets.Sending: letterativ1.SecretRequest_STATE_SENDING, secrets.Running: letterativ1.SecretRequest_STATE_RUNNING,
	secrets.Done: letterativ1.SecretRequest_STATE_DONE, secrets.Declined: letterativ1.SecretRequest_STATE_DECLINED, secrets.Withdrawn: letterativ1.SecretRequest_STATE_WITHDRAWN,
}

var secretProblems = map[string]letterativ1.SecretProblem_Kind{
	secrets.NotConnected: letterativ1.SecretProblem_KIND_NOT_CONNECTED, secrets.NoSpace: letterativ1.SecretProblem_KIND_NO_SPACE, secrets.FileThere: letterativ1.SecretProblem_KIND_FILE_THERE,
	secrets.Refused: letterativ1.SecretProblem_KIND_REFUSED, secrets.Failed: letterativ1.SecretProblem_KIND_FAILED, secrets.Interrupted: letterativ1.SecretProblem_KIND_INTERRUPTED,
}

func (o Options) secret(r secrets.Request) *letterativ1.SecretRequest {
	out := &letterativ1.SecretRequest{
		Id: r.ID.String(), ConversationId: r.Conversation.String(), AgentId: r.Asker.String(), Url: r.URL, Replace: r.Replace, Command: r.Command, Directory: r.Directory,
		Space: r.SpaceName, Reachable: o.Spaces.Connected(r.Space) || o.Spaces.Asleep(r.Space), State: secretStates[r.State], Tries: r.Tries, AskedAt: timestamppb.New(r.AskedAt),
	}
	for _, one := range r.Secrets {
		out.Secrets = append(out.Secrets, &letterativ1.SecretRequest_Secret{Name: one.Name, Path: one.Path})
	}
	if r.SettledAt != nil {
		out.SettledAt = timestamppb.New(*r.SettledAt)
	}
	if p := r.Problem; p != nil {
		out.Problem = &letterativ1.SecretProblem{Kind: secretProblems[p.Kind], Reason: p.Reason, ExitCode: count(p.ExitCode), Output: p.Output}
		for _, at := range p.Of {
			out.Problem.Of = append(out.Problem.Of, count(at))
		}
	}
	return out
}

// secretsOf are those that some events are about, by their ids, as they stand now.
func (o Options) secretsOf(ctx context.Context, found []events.Event) (map[uuid.UUID]*letterativ1.SecretRequest, error) {
	var ids []uuid.UUID
	for _, e := range found {
		if e.Kind == events.KindSecret || e.Kind == events.KindSecretSettled {
			var s events.Secret // what became of it says more, of no use here
			if err := e.Decode(&s); err != nil {
				return nil, err
			}
			ids = append(ids, s.Request)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	all, err := secrets.ByID(ctx, o.Pool, ids...)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]*letterativ1.SecretRequest, len(all))
	for _, r := range all {
		out[r.ID] = o.secret(r)
	}
	return out, nil
}
