package forward

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/space"
)

// The user is signed in at a link by a cookie of its own, which the Web UI gives them
// by way of a ticket. Letterati's own session never gets to the links, and the cookie
// never to what is behind them.

const (
	// SignInPath is the page of the Web UI that sends the user on to a link, signed in.
	SignInPath = "/forward"
	// reserved is what the core answers itself at every link.
	reserved  = "/.letterati/"
	enterPath = reserved + "enter"
	// signInPath leads to the Web UI, for the user who came to a public link as
	// anybody does.
	signInPath = reserved + "sign-in"

	cookieName = "letterati_forward"
)

// cookie is the name of the cookie. With the prefix, no page at another subdomain can
// set one like it.
func (s *Service) cookie() string {
	if s.scheme == "https" {
		return "__Host-" + cookieName
	}
	return cookieName
}

// Wrap serves the links, and leaves every other host to next. Nothing of Letterati's
// is to be had at a link.
func (s *Service) Wrap(next http.Handler) http.Handler {
	if !s.Ready() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := s.nameIn(r.Host); ok {
			s.serve(w, r, name)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// nameIn is what a host is called below the domain.
func (s *Service) nameIn(host string) (string, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.CutSuffix(strings.TrimSuffix(strings.ToLower(host), "."), "."+s.domain)
}

// visit is a request that was let through, for what answers it.
type visit struct {
	f Forward
	// user says that it is the user, who may know why something does not open.
	user bool
}

type visitKey struct{}

func visitOf(r *http.Request) visit {
	v, _ := r.Context().Value(visitKey{}).(visit)
	return v
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request, name string) {
	round := s.live.now()
	f, err := s.find(r.Context(), name)
	if errors.Is(err, ErrNotFound) {
		s.page(w, r, http.StatusNotFound, "none", nil)
		return
	}
	if err != nil {
		s.failed(w, r, err)
		return
	}
	switch {
	case r.URL.Path == enterPath:
		s.enter(w, r, f)
		return
	case r.URL.Path == signInPath:
		s.signIn(w, r, f, r.URL.Query().Get("path"))
		return
	case strings.HasPrefix(r.URL.Path, reserved):
		s.page(w, r, http.StatusNotFound, "missing", nil)
		return
	}
	token, err := s.token(r, f)
	if err != nil {
		s.failed(w, r, err)
		return
	}
	user := token != ""
	switch {
	case user && !f.Public && foreign(r):
		// The page of another link is of another agent's making, and the browser sends
		// the cookie along when that asks for something here.
		s.page(w, r, http.StatusForbidden, "foreign", nil)
		return
	case !user && !f.Public && safe(r):
		s.signIn(w, r, f, r.URL.RequestURI())
		return
	case !user && !f.Public:
		s.page(w, r, http.StatusUnauthorized, "signed_out", nil)
		return
	}
	ctx, done, ok := s.live.add(context.WithValue(r.Context(), visitKey{}, visit{f: f, user: user}), round, &pass{forward: f.ID, name: f.Name, token: token})
	if !ok {
		s.serve(w, r, name)
		return
	}
	defer done()
	r = r.WithContext(ctx)
	if !user {
		over, err := s.live.turn(ctx, f.Space)
		if err != nil {
			s.away(w, r, err)
			return
		}
		defer over()
	} else if safe(r) && opens(r) && s.o.Spaces.Starts(f.Space) {
		// The user opens the link: that starts the machine, and the page asks again
		// until it is there. Whatever a page left open asks for does not.
		s.o.Spaces.Need(f.Space)
		w.Header().Set("Refresh", "3")
		s.page(w, r, http.StatusServiceUnavailable, "starting", nil)
		return
	}
	s.proxy.ServeHTTP(w, r)
}

func safe(r *http.Request) bool { return r.Method == http.MethodGet || r.Method == http.MethodHead }

// opens says whether the browser is about to show the answer as a page.
func opens(r *http.Request) bool {
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// foreign says whether a page of somewhere else asks, for more than that the browser
// goes here. Browsers do not say so for sites without HTTPS, but for what matters most
// they say where the page is from.
func foreign(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "":
		from := r.Header.Get("Origin")
		u, err := url.Parse(from)
		return from != "" && (err != nil || !strings.EqualFold(u.Host, r.Host))
	}
	return !safe(r) || !opens(r)
}

// token is the sign-in that a request brings along for a link, or empty.
func (s *Service) token(r *http.Request, f Forward) (string, error) {
	for _, c := range r.CookiesNamed(s.cookie()) {
		if ok, err := s.signedIn(r.Context(), f.ID, c.Value); err != nil || ok {
			return c.Value, err
		}
	}
	return "", nil
}

func (s *Service) signedIn(ctx context.Context, forward [16]byte, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	return dbq.New(s.o.Pool).IsPortForwardLogin(ctx, dbq.IsPortForwardLoginParams{TokenHash: hash(token), ForwardID: forward, Now: s.o.Clock.Now()})
}

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// signIn sends the browser to the Web UI, which sends the user back with a ticket.
func (s *Service) signIn(w http.ResponseWriter, r *http.Request, f Forward, to string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, strings.TrimSuffix(s.o.PublicURL, "/")+SignInPath+"?"+url.Values{"name": {f.Name}, "path": {localPath(to)}}.Encode(), http.StatusFound)
}

// enter takes the ticket and signs the user in here.
func (s *Service) enter(w http.ResponseWriter, r *http.Request, f Forward) {
	t, ok := s.redeem(r.URL.Query().Get("ticket"))
	if !ok || t.forward != f.ID {
		s.page(w, r, http.StatusBadRequest, "ticket", nil)
		return
	}
	token := rand.Text()
	n, err := dbq.New(s.o.Pool).InsertPortForwardLogin(r.Context(), dbq.InsertPortForwardLoginParams{TokenHash: hash(token), ForwardID: f.ID, SessionHash: t.session, Now: s.o.Clock.Now()})
	if err != nil {
		s.failed(w, r, err)
		return
	}
	if n == 0 { // the user has signed out meanwhile
		s.page(w, r, http.StatusBadRequest, "ticket", nil)
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure where the links are
		Name: s.cookie(), Value: token, Path: "/", MaxAge: int(auth.SessionTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.scheme == "https",
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, t.path, http.StatusFound)
}

// localPath is a path that stays at the host, and / for any other.
func localPath(p string) string {
	u, err := url.Parse(p)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") ||
		strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) {
		return "/"
	}
	return p
}

type transport struct{ s *Service }

// RoundTrip takes a request to the Space. A machine that was stopped is not started
// for anybody but the user, and is not kept from stopping either.
func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	v := visitOf(r)
	who := t.s.o.Spaces.As(v.f.Agent)
	if !v.user || t.s.o.Spaces.Asleep(v.f.Space) {
		who = who.Quietly()
	}
	res, list, err := who.Forward(r, v.f.Space, v.f.To, v.f.Public)
	if err != nil || list == nil {
		return res, err
	}
	status, header, body := listing(r, list)
	return &http.Response{
		StatusCode: status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: header,
		Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r,
	}, nil
}

func (s *Service) newProxy() *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Proto", s.scheme)
			s.dropCookie(pr.Out.Header)
		},
		Transport:      transport{s},
		ModifyResponse: s.keepCookie,
		ErrorHandler:   s.away,
		// It would say what goes through.
		ErrorLog: log.New(io.Discard, "", 0),
	}
}

// dropCookie keeps the sign-in from the Space, and leaves every other cookie.
func (s *Service) dropCookie(h http.Header) {
	var kept []string
	for _, line := range h.Values("Cookie") {
		for one := range strings.SplitSeq(line, ";") {
			name, _, _ := strings.Cut(one, "=")
			if one = strings.TrimSpace(one); one != "" && strings.TrimSpace(name) != s.cookie() {
				kept = append(kept, one)
			}
		}
	}
	h.Del("Cookie")
	if len(kept) > 0 {
		h.Set("Cookie", strings.Join(kept, "; "))
	}
}

// keepCookie keeps what is in the Space from setting the sign-in.
func (s *Service) keepCookie(res *http.Response) error {
	lines := res.Header.Values("Set-Cookie")
	res.Header.Del("Set-Cookie")
	for _, line := range lines {
		if name, _, _ := strings.Cut(line, "="); strings.TrimSpace(name) != s.cookie() {
			res.Header.Add("Set-Cookie", line)
		}
	}
	return nil
}

// away says why nothing came of a request. Only the user learns what it has to do with
// the Space, or a port or file there.
func (s *Service) away(w http.ResponseWriter, r *http.Request, err error) {
	v := visitOf(r)
	if errors.Is(context.Cause(r.Context()), errCut) {
		s.page(w, r, http.StatusForbidden, "cut", nil)
		return
	}
	if r.Context().Err() != nil {
		return // whoever asked has left
	}
	said, _ := errors.AsType[*space.InvalidError](err)
	switch {
	case errors.Is(err, space.ErrMissing):
		s.page(w, r, http.StatusNotFound, "missing", nil)
		return
	case errors.Is(err, space.ErrReadOnly):
		w.Header().Set("Allow", "GET, HEAD")
		s.page(w, r, http.StatusMethodNotAllowed, "read_only", nil)
		return
	case !v.user:
		if said == nil && !errors.Is(err, space.ErrNotConnected) && !errors.Is(err, space.ErrNothingListens) && !errors.Is(err, space.ErrNoAnswer) {
			s.o.Log.Warn("a port forward", "forward", v.f.ID, "err", err)
		}
		s.page(w, r, http.StatusServiceUnavailable, "away", map[string]string{"sign_in": signInPath + "?" + url.Values{"path": {r.URL.RequestURI()}}.Encode()})
		return
	}
	about := map[string]string{"space": s.spaceName(r.Context(), v.f), "port": strconv.Itoa(v.f.To.Port)}
	switch {
	case errors.Is(err, space.ErrNothingListens):
		s.page(w, r, http.StatusBadGateway, "silent", about)
	case errors.Is(err, space.ErrNoAnswer):
		s.page(w, r, http.StatusBadGateway, "no_answer", about)
	case said != nil:
		about["reason"] = said.Reason
		s.page(w, r, http.StatusForbidden, "unreadable", about)
	case errors.Is(err, space.ErrNotConnected), errors.Is(err, space.ErrNotFound):
		s.page(w, r, http.StatusBadGateway, "disconnected", about)
	default:
		s.failed(w, r, err)
	}
}

func (s *Service) spaceName(ctx context.Context, f Forward) string {
	all, err := s.o.Spaces.As(f.Agent).Spaces(ctx)
	if err != nil {
		return ""
	}
	for _, one := range all {
		if one.ID == f.Space {
			return one.Name
		}
	}
	return ""
}

// failed is for what is Letterati's own fault.
func (s *Service) failed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return
	}
	id := rand.Text()[:8]
	s.o.Log.Error("a port forward", "error_id", id, "err", err)
	s.page(w, r, http.StatusInternalServerError, "failed", map[string]string{"id": id})
}
