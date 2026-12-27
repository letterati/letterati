package rpcapi

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// open are the calls that need no session: the ways to get one.
var open = map[string]bool{
	letterativ1connect.AuthServiceLoginProcedure:              true,
	letterativ1connect.AuthServiceGetLoginOptionsProcedure:    true,
	letterativ1connect.AuthServiceBeginPasskeyLoginProcedure:  true,
	letterativ1connect.AuthServiceFinishPasskeyLoginProcedure: true,
}

// guard stands before every service, so a new one is closed until it is
// opened here.
type guard struct {
	Options
	next   http.Handler
	errors *connect.ErrorWriter
	origin http.CrossOriginProtection
}

func (g *guard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The cookie is SameSite=Strict, but another port of this machine is the
	// same site and still another page.
	if err := g.origin.Check(r); err != nil {
		g.refuse(w, r, connect.NewError(connect.CodePermissionDenied, errors.New("called from another site")))
		return
	}
	// Proxies such as nginx hold a response back until it ends, which a
	// stream does not.
	w.Header().Set("X-Accel-Buffering", "no")
	if open[r.URL.Path] {
		g.next.ServeHTTP(w, r)
		return
	}
	token := g.token(r.Header)
	renewed, err := g.Auth.Use(r.Context(), token)
	if errors.Is(err, auth.ErrNoSession) {
		g.refuse(w, r, connect.NewError(connect.CodeUnauthenticated, err))
		return
	}
	if err != nil {
		g.refuse(w, r, hide(g.Log, r.URL.Path, err))
		return
	}
	if renewed {
		http.SetCookie(w, g.cookie(r.Header, token))
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go g.follow(ctx, cancel, token)
	g.next.ServeHTTP(w, r.WithContext(ctx))
}

// follow ends a call that outlives its session: a stream may stay open for
// days, and logging out elsewhere must close it.
func (g *guard) follow(ctx context.Context, cancel context.CancelFunc, token string) {
	for clock.Sleep(ctx, g.Clock, heartbeat) == nil {
		if err := g.Auth.Check(ctx, token); err != nil {
			cancel()
			return
		}
	}
}

func (g *guard) refuse(w http.ResponseWriter, r *http.Request, err error) {
	_ = g.errors.Write(w, r, err) // the caller has left
}

func (o Options) token(h http.Header) string {
	c, err := (&http.Request{Header: h}).Cookie(o.CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// cookie carries token for as long as its session lasts; without a token it
// removes the one there is.
func (o Options) cookie(request http.Header, token string) *http.Cookie {
	c := &http.Cookie{ //nolint:gosec // Secure depends on how the browser got here, as below
		Name: o.CookieName, Value: token, Path: "/", MaxAge: int(auth.SessionTTL.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		// The core itself speaks plain HTTP. On this machine there may be no
		// proxy in front of it, and a Secure cookie would be lost.
		Secure: request.Get("X-Forwarded-Proto") == "https",
	}
	if token == "" {
		c.MaxAge = -1
	}
	return c
}

// plainErrors keeps what went wrong inside out of the answers. Handlers
// return a *connect.Error for what the page can act on.
type plainErrors struct{ log *slog.Logger }

func (p plainErrors) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		res, err := next(ctx, req)
		return res, hide(p.log, req.Spec().Procedure, err)
	}
}

func (p plainErrors) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (p plainErrors) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		return hide(p.log, conn.Spec().Procedure, next(ctx, conn))
	}
}

// hide logs an unexpected error under an id and returns only the id.
func hide(log *slog.Logger, procedure string, err error) error {
	if _, ok := errors.AsType[*connect.Error](err); ok || err == nil {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err // Connect has codes for these
	}
	id := rand.Text()[:8]
	log.Error("a call failed", "procedure", procedure, "error_id", id, "err", err)
	return connect.NewError(connect.CodeInternal, errors.New("internal error "+id))
}
