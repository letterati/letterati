package rpcapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/notices"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

const ready = letterativ1.ListPasskeysResponse_STANDING_READY

// place is where passkeys are used, and whether the page that asks is there: at exactly
// the public URL, and not just at the same host. The host is the whole of it, never a
// domain above it, which others may share.
func (o Options) place(request http.Header) (auth.Place, letterativ1.ListPasskeysResponse_Standing) {
	if o.PublicURL == "" {
		return auth.Place{}, letterativ1.ListPasskeysResponse_STANDING_NO_PUBLIC_URL
	}
	u, err := url.Parse(o.PublicURL)
	if err != nil {
		return auth.Place{}, letterativ1.ListPasskeysResponse_STANDING_UNSUITABLE_PUBLIC_URL
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	local := host == "localhost" || strings.HasSuffix(host, ".localhost")
	if net.ParseIP(host) != nil || u.Scheme != "https" && !local {
		return auth.Place{}, letterativ1.ListPasskeysResponse_STANDING_UNSUITABLE_PUBLIC_URL
	}
	// As a browser writes it, which leaves out the port that goes without saying.
	at := auth.Place{Host: host, Origin: u.Scheme + "://" + host}
	if port != "" && port != map[string]string{"https": "443", "http": "80"}[u.Scheme] {
		at.Origin += ":" + port
	}
	if request.Get("Origin") != at.Origin {
		return at, letterativ1.ListPasskeysResponse_STANDING_ELSEWHERE
	}
	return at, ready
}

// passkeyPlace is place for a call that is of no use elsewhere.
func (o Options) passkeyPlace(request http.Header) (auth.Place, error) {
	at, standing := o.place(request)
	if standing != ready {
		return at, connect.NewError(connect.CodeUnavailable, errors.New("passkeys do not work at this address"))
	}
	return at, nil
}

func passkeyError(err error) error {
	for known, code := range map[error]connect.Code{
		auth.ErrNeedsProof: connect.CodeFailedPrecondition, auth.ErrPasskey: connect.CodeInvalidArgument, auth.ErrInvalidCode: connect.CodeInvalidArgument, auth.ErrPasskeyName: connect.CodeInvalidArgument,
		auth.ErrTooManyFailures: connect.CodeResourceExhausted, auth.ErrNoPasskey: connect.CodeNotFound, auth.ErrPasskeyExists: connect.CodeAlreadyExists, auth.ErrNoSession: connect.CodeUnauthenticated,
	} {
		if errors.Is(err, known) {
			return connect.NewError(code, known)
		}
	}
	return err
}

func passkeyChallenge(c auth.Challenge) *letterativ1.PasskeyChallenge {
	return &letterativ1.PasskeyChallenge{Id: c.ID, OptionsJson: string(c.Options)}
}

func (s *login) GetLoginOptions(ctx context.Context, req *connect.Request[letterativ1.GetLoginOptionsRequest]) (*connect.Response[letterativ1.GetLoginOptionsResponse], error) {
	res := &letterativ1.GetLoginOptionsResponse{}
	if at, standing := s.place(req.Header()); standing == ready {
		var err error
		if res.Passkey, err = s.Auth.HasPasskey(ctx, at); err != nil {
			return nil, err
		}
	}
	return connect.NewResponse(res), nil
}

func (s *login) BeginPasskeyLogin(_ context.Context, req *connect.Request[letterativ1.BeginPasskeyLoginRequest]) (*connect.Response[letterativ1.BeginPasskeyLoginResponse], error) {
	at, err := s.passkeyPlace(req.Header())
	if err != nil {
		return nil, err
	}
	c, err := s.Auth.BeginPasskeyLogin(at)
	if err != nil {
		return nil, passkeyError(err)
	}
	return connect.NewResponse(&letterativ1.BeginPasskeyLoginResponse{Challenge: passkeyChallenge(c)}), nil
}

func (s *login) FinishPasskeyLogin(ctx context.Context, req *connect.Request[letterativ1.FinishPasskeyLoginRequest]) (*connect.Response[letterativ1.FinishPasskeyLoginResponse], error) {
	at, err := s.passkeyPlace(req.Header())
	if err != nil {
		return nil, err
	}
	a := req.Msg.GetAnswer()
	token, err := s.Auth.PasskeyLogin(ctx, at, a.GetChallengeId(), a.GetCredentialJson())
	if err != nil {
		return nil, passkeyError(err)
	}
	return opened(s.Options, req.Header(), token, &letterativ1.FinishPasskeyLoginResponse{}), nil
}

type passkeyService struct{ Options }

func (s *passkeyService) ListPasskeys(ctx context.Context, req *connect.Request[letterativ1.ListPasskeysRequest]) (*connect.Response[letterativ1.ListPasskeysResponse], error) {
	at, standing := s.place(req.Header())
	all, err := s.Auth.Passkeys(ctx)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListPasskeysResponse{Standing: standing}
	if standing == letterativ1.ListPasskeysResponse_STANDING_ELSEWHERE {
		res.PublicUrl = at.Origin
	}
	for _, p := range all {
		one := &letterativ1.Passkey{Id: p.ID.String(), Name: p.Name, Host: p.Host, Usable: standing == ready && p.Host == at.Host, CreatedAt: timestamppb.New(p.CreatedAt)}
		if p.LastUsedAt != nil {
			one.LastUsedAt = timestamppb.New(*p.LastUsedAt)
		}
		res.Passkeys = append(res.Passkeys, one)
	}
	return connect.NewResponse(res), nil
}

func (s *passkeyService) BeginPasskey(ctx context.Context, req *connect.Request[letterativ1.BeginPasskeyRequest]) (*connect.Response[letterativ1.BeginPasskeyResponse], error) {
	at, err := s.passkeyPlace(req.Header())
	if err != nil {
		return nil, err
	}
	you, err := s.Agents.Profile(ctx)
	if err != nil {
		return nil, err
	}
	account := you.Name
	if account == "" {
		account = "Letterati"
	}
	c, err := s.Auth.BeginPasskey(ctx, at, s.token(req.Header()), account)
	if err != nil {
		return nil, passkeyError(err)
	}
	return connect.NewResponse(&letterativ1.BeginPasskeyResponse{Challenge: passkeyChallenge(c)}), nil
}

func (s *passkeyService) FinishPasskey(ctx context.Context, req *connect.Request[letterativ1.FinishPasskeyRequest]) (*connect.Response[letterativ1.FinishPasskeyResponse], error) {
	at, err := s.passkeyPlace(req.Header())
	if err != nil {
		return nil, err
	}
	a := req.Msg.GetAnswer()
	if _, err := s.Auth.AddPasskey(ctx, at, s.token(req.Header()), a.GetChallengeId(), a.GetCredentialJson(), req.Msg.GetFallbackName(), s.told(ctx, false)); err != nil {
		return nil, passkeyError(err)
	}
	s.Bell.Ring()
	return connect.NewResponse(&letterativ1.FinishPasskeyResponse{}), nil
}

func (s *passkeyService) RenamePasskey(ctx context.Context, req *connect.Request[letterativ1.RenamePasskeyRequest]) (*connect.Response[letterativ1.RenamePasskeyResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.Auth.RenamePasskey(ctx, ids[0], req.Msg.GetName()); err != nil {
		return nil, passkeyError(err)
	}
	return connect.NewResponse(&letterativ1.RenamePasskeyResponse{}), nil
}

func (s *passkeyService) DeletePasskey(ctx context.Context, req *connect.Request[letterativ1.DeletePasskeyRequest]) (*connect.Response[letterativ1.DeletePasskeyResponse], error) {
	ids, err := parse(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.Auth.DeletePasskey(ctx, s.token(req.Header()), ids[0], s.told(ctx, true)); err != nil {
		return nil, passkeyError(err)
	}
	s.Bell.Ring()
	return connect.NewResponse(&letterativ1.DeletePasskeyResponse{}), nil
}

// told tells the user of a change together with it: one that nobody hears of might be
// somebody else's.
func (s *passkeyService) told(ctx context.Context, deleted bool) func(pgx.Tx, auth.Passkey) error {
	return func(tx pgx.Tx, p auth.Passkey) error {
		sent, err := s.IM.PasskeyChanged(ctx, tx, p.ID, p.Name, deleted)
		if err != nil {
			return err
		}
		n := notices.Notice{Kind: notices.Passkey, Passkey: p.ID, Details: notices.Details{What: notices.Added, Name: p.Name}, Sent: sent}
		if deleted {
			n.Details.What = notices.Deleted
		}
		s.Notices.PostIn(ctx, tx, n)
		return nil
	}
}

func (s *passkeyService) ProveByCode(ctx context.Context, req *connect.Request[letterativ1.ProveByCodeRequest]) (*connect.Response[letterativ1.ProveByCodeResponse], error) {
	if err := s.Auth.ProveByCode(ctx, s.token(req.Header()), req.Msg.GetCode()); err != nil {
		return nil, passkeyError(err)
	}
	return connect.NewResponse(&letterativ1.ProveByCodeResponse{}), nil
}

func (s *passkeyService) BeginProof(_ context.Context, req *connect.Request[letterativ1.BeginProofRequest]) (*connect.Response[letterativ1.BeginProofResponse], error) {
	at, err := s.passkeyPlace(req.Header())
	if err != nil {
		return nil, err
	}
	c, err := s.Auth.BeginProof(at, s.token(req.Header()))
	if err != nil {
		return nil, passkeyError(err)
	}
	return connect.NewResponse(&letterativ1.BeginProofResponse{Challenge: passkeyChallenge(c)}), nil
}

func (s *passkeyService) FinishProof(ctx context.Context, req *connect.Request[letterativ1.FinishProofRequest]) (*connect.Response[letterativ1.FinishProofResponse], error) {
	at, err := s.passkeyPlace(req.Header())
	if err != nil {
		return nil, err
	}
	a := req.Msg.GetAnswer()
	if err := s.Auth.ProveByPasskey(ctx, at, s.token(req.Header()), a.GetChallengeId(), a.GetCredentialJson()); err != nil {
		return nil, passkeyError(err)
	}
	return connect.NewResponse(&letterativ1.FinishProofResponse{}), nil
}
