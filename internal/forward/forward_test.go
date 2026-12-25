package forward_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/forward"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
)

const (
	domain = "links.example"
	webUI  = "https://letterati.example"
)

// fixture is a core with a Space of an agent's, and the links to what is in there.
type fixture struct {
	*spacetest.Fixture
	*forward.Service
	owner *auth.Service
	// session is the user's at the Web UI, and server where the links are served.
	session string
	server  *httptest.Server
	log     *strings.Builder
}

func with(f *spacetest.Fixture) *fixture {
	t := f.T
	t.Helper()
	out := &fixture{Fixture: f, log: &strings.Builder{}}
	log := slog.New(slog.NewTextHandler(io.MultiWriter(t.Output(), &locked{w: out.log}), nil))
	var err error
	out.Service, err = forward.New(forward.Options{Pool: f.Pool, Clock: f.Clock, Log: log, Bell: f.Bell, Spaces: f.Manager, URL: "http://" + domain, PublicURL: webUI + "/"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		out.Run(ctx)
		close(done)
	}()
	out.owner = auth.New(f.Pool, f.Clock, slog.New(slog.DiscardHandler))
	out.session = out.login()
	out.server = httptest.NewServer(out.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "Letterati") })))
	t.Cleanup(func() {
		cancel()
		<-done
		out.server.CloseClientConnections()
		out.server.Close()
	})
	return out
}

type locked struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *locked) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// connected has a machine of the user's that the agent may use.
func connected(t *testing.T) *fixture {
	t.Helper()
	f := spacetest.New(t)
	f.Attach()
	f.Give(f.ID, f.Agent, space.Authorized)
	return with(f)
}

func (f *fixture) login() string {
	f.T.Helper()
	code, err := f.owner.IssueCode(f.T.Context(), time.Minute)
	if err != nil {
		f.T.Fatal(err)
	}
	token, err := f.owner.Login(f.T.Context(), code)
	if err != nil {
		f.T.Fatal(err)
	}
	return token
}

// do runs a script on the machine, as its user.
func (f *fixture) do(script string) {
	f.T.Helper()
	f.Machine.Root("cd " + f.Machine.Home + " && sudo -u " + f.Machine.User + " bash -ec " + quote(script))
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (f *fixture) path(name string) space.ForwardTo {
	return space.ForwardTo{Path: f.Machine.Home + "/" + name}
}

func (f *fixture) open(to space.ForwardTo, name string) forward.Forward {
	f.T.Helper()
	l, err := f.Open(f.T.Context(), f.Agent, f.ID, to, name)
	if err != nil {
		f.T.Fatal(err)
	}
	return l
}

// serve has something answer at a port of the machine.
func (f *fixture) serve(h http.HandlerFunc) int {
	f.T.Helper()
	ln, port := f.Machine.Listen()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: time.Minute, ErrorLog: slog.NewLogLogger(slog.DiscardHandler, slog.LevelDebug)}
	go func() { _ = srv.Serve(ln) }()
	f.T.Cleanup(func() { _ = srv.Close() })
	return port
}

// browser is somebody's browser. It goes to no other host by itself.
type browser struct {
	*http.Client
	f *fixture
}

func (f *fixture) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp", f.server.Listener.Addr().String())
}

func (f *fixture) stranger() browser {
	jar, _ := cookiejar.New(nil)
	t := &http.Transport{DialContext: f.dial, DisableCompression: true}
	f.T.Cleanup(t.CloseIdleConnections)
	return browser{&http.Client{Jar: jar, Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, f}
}

// user is the user, signed in at a link.
func (f *fixture) user(l forward.Forward) browser {
	f.T.Helper()
	b := f.stranger()
	to, err := f.Enter(f.T.Context(), auth.SessionKey(f.session), l.Name, "/")
	if err != nil {
		f.T.Fatal(err)
	}
	if got := b.get(to); got.status != http.StatusFound || got.header.Get("Location") != "/" {
		f.T.Fatalf("signing in: %+v", got)
	}
	return b
}

type answer struct {
	status int
	header http.Header
	body   string
}

func (b browser) get(address string, header ...string) answer {
	b.f.T.Helper()
	return b.ask(http.MethodGet, address, header...)
}

func (b browser) ask(method, address string, header ...string) answer {
	b.f.T.Helper()
	req, err := http.NewRequestWithContext(b.f.T.Context(), method, address, nil)
	if err != nil {
		b.f.T.Fatal(err)
	}
	for pair := range slices.Chunk(header, 2) {
		req.Header.Add(pair[0], pair[1])
	}
	res, err := b.Do(req)
	if err != nil {
		b.f.T.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		b.f.T.Fatal(err)
	}
	return answer{res.StatusCode, res.Header, string(body)}
}

func (a answer) is(t *testing.T, what string, status int, has ...string) {
	t.Helper()
	if a.status != status {
		t.Errorf("%s: %d %s, want %d", what, a.status, a.body, status)
	}
	for _, s := range has {
		if !strings.Contains(a.body, s) {
			t.Errorf("%s: no %q in %s", what, s, a.body)
		}
	}
}

// heard are the notes that an agent was given about its links; none may have woken it.
func (f *fixture) heard(agent uuid.UUID) []events.Forward {
	f.T.Helper()
	rows, err := f.Pool.Query(f.T.Context(), "SELECT e.payload, d.wakes FROM events e JOIN deliveries d ON d.event_id = e.id JOIN members m ON m.id = d.member_id WHERE e.kind = 'forward' AND m.person_id = $1 ORDER BY e.id", agent)
	if err != nil {
		f.T.Fatal(err)
	}
	defer rows.Close()
	var out []events.Forward
	for rows.Next() {
		var raw []byte
		var wakes bool
		if err := rows.Scan(&raw, &wakes); err != nil {
			f.T.Fatal(err)
		}
		if wakes {
			f.T.Error("it woke for its links")
		}
		var e events.Forward
		if err := json.Unmarshal(raw, &e); err != nil {
			f.T.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func TestOpen(t *testing.T) {
	t.Parallel()
	f := connected(t)
	ctx := t.Context()
	f.do("mkdir -p site .draft && echo hello > 'My Page.html' && echo x > 原型.html && ln -s nowhere dangling")
	page := f.open(f.path("My Page.html"), "")
	if page.Name != "my-page" || page.Link != "http://my-page."+domain+"/" || page.Public {
		t.Errorf("%+v", page)
	}
	if p := f.open(space.ForwardTo{Port: 3000}, ""); p.Name != "p3000" {
		t.Errorf("a port is called %q", p.Name)
	}
	if d := f.open(f.path(".draft/"), ""); d.Name != "draft" || d.To != f.path(".draft") {
		t.Errorf("%+v", d)
	}
	if again := f.open(f.path("My Page.html"), "my-page"); again.ID != page.ID {
		t.Error("the same once more is another link")
	}
	other := f.NewAgent()
	f.Give(f.ID, other, space.Authorized)
	for what, c := range map[string]struct {
		agent, in uuid.UUID
		to        space.ForwardTo
		name      string
		want      error
	}{
		"a name that is taken":        {f.Agent, f.ID, space.ForwardTo{Port: 1}, "my-page", forward.ErrTaken},
		"another agent's name":        {other, f.ID, f.path("My Page.html"), "my-page", forward.ErrTaken},
		"a name with a dot":           {f.Agent, f.ID, space.ForwardTo{Port: 1}, "a.b", forward.ErrName},
		"a name in capitals":          {f.Agent, f.ID, space.ForwardTo{Port: 1}, "Page", forward.ErrName},
		"a name that is too long":     {f.Agent, f.ID, space.ForwardTo{Port: 1}, strings.Repeat("a", 64), forward.ErrName},
		"a path that gives no name":   {f.Agent, f.ID, f.path("原型.html"), "", forward.ErrNoName},
		"nothing at all":              {f.Agent, f.ID, space.ForwardTo{}, "x", forward.ErrPort},
		"a port that is none":         {f.Agent, f.ID, space.ForwardTo{Port: 65536}, "x", forward.ErrPort},
		"a path that is not absolute": {f.Agent, f.ID, space.ForwardTo{Path: "site"}, "x", forward.ErrPath},
		"a file that is not there":    {f.Agent, f.ID, f.path("gone"), "", space.ErrMissing},
		"a link to nowhere":           {f.Agent, f.ID, f.path("dangling"), "", space.ErrMissing},
		"a Space it does not have":    {f.NewAgent(), f.ID, space.ForwardTo{Port: 1}, "x", space.ErrNotFound},
		"a file in one":               {f.NewAgent(), f.ID, f.path("site"), "x", space.ErrNotFound},
	} {
		if l, err := f.Open(ctx, c.agent, c.in, c.to, c.name); !errors.Is(err, c.want) {
			t.Errorf("%s: %+v, %v", what, l, err)
		}
	}
	if err := f.people().Pause(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Open(ctx, f.Agent, f.ID, space.ForwardTo{Port: 1}, "x"); !errors.Is(err, space.ErrNotFound) {
		t.Errorf("while it is paused: %v", err)
	}

	// Each has its own, and nobody else's.
	if all, err := f.List(ctx, other); err != nil || len(all) != 0 {
		t.Errorf("the other has %+v, %v", all, err)
	}
	if _, err := f.Close(ctx, other, f.ID, "my-page"); !errors.Is(err, forward.ErrNotFound) {
		t.Errorf("the other closes it: %v", err)
	}
	if l, err := f.Close(ctx, f.Agent, f.ID, "my-page"); err != nil || l.ID != page.ID {
		t.Errorf("closed: %+v, %v", l, err)
	}
	all, err := f.List(ctx, f.Agent)
	if err != nil || len(all) != 2 || all[0].Name != "p3000" {
		t.Errorf("then it has %+v, %v", all, err)
	}
	if got := f.heard(f.Agent); len(got) != 0 {
		t.Errorf("it was told %+v of what it did itself", got)
	}

	for i := range 98 {
		if _, err := f.Pool.Exec(ctx, "INSERT INTO port_forwards (id, name, space_id, agent_id, port, created_at) VALUES ($1, $2, $3, $4, 1, now())", uuid.New(), fmt.Sprintf("many-%d", i), f.ID, f.Agent); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.people().Resume(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Open(ctx, f.Agent, f.ID, space.ForwardTo{Port: 1}, "x"); !errors.Is(err, forward.ErrMany) {
		t.Errorf("one too many: %v", err)
	}
	if strings.Contains(f.log.String(), "my-page") || strings.Contains(f.log.String(), "My Page") {
		t.Error("the log has names of files")
	}
}

func TestWithoutADomain(t *testing.T) {
	t.Parallel()
	f := connected(t)
	f.open(space.ForwardTo{Port: 3000}, "")
	s, err := forward.New(forward.Options{Pool: f.Pool, Clock: f.Clock, Log: slog.New(slog.DiscardHandler), Bell: f.Bell, Spaces: f.Manager})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(t.Context(), f.Agent, f.ID, space.ForwardTo{Port: 1}, "x"); !errors.Is(err, forward.ErrNoDomain) {
		t.Errorf("open: %v", err)
	}
	if all, err := s.Look(t.Context(), f.Agent); err != nil || len(all) != 1 || all[0].Link != "" || all[0].State != "" || s.Ready() {
		t.Errorf("there is %+v, %v", all, err)
	}
	if _, err := s.Enter(t.Context(), nil, "p3000", "/"); !errors.Is(err, forward.ErrNotFound) {
		t.Errorf("enter: %v", err)
	}
}

func (f *fixture) people() *agents.Store {
	f.T.Helper()
	if _, err := f.Pool.Exec(f.T.Context(), "UPDATE agents SET awake_at = now()"); err != nil {
		f.T.Fatal(err)
	}
	s := agents.New(f.Pool, f.Clock, f.Bell)
	s.Machines = f.Manager
	return s
}

func TestPort(t *testing.T) {
	t.Parallel()
	f := connected(t)
	var seen http.Request
	port := f.serve(func(w http.ResponseWriter, r *http.Request) {
		seen = *r
		w.Header().Set("Letterati-Forward", "silent")
		w.Header().Add("Set-Cookie", "letterati_forward=mine; Path=/")
		w.Header().Add("Set-Cookie", "own=1")
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.Copy(w, r.Body)
		_, _ = io.WriteString(w, "from the machine")
	})
	l := f.open(space.ForwardTo{Port: port}, "app")
	user := f.user(l)
	got := user.ask(http.MethodPost, l.Link+"a%2Fb//c?x;y=%zz", "Cookie", "theirs=2", "Letterati-Forward", "path=/etc", "X-Forwarded-For", "1.2.3.4", "Origin", "http://app."+domain)
	got.is(t, "the program answers", http.StatusTeapot, "from the machine")
	if got.header.Get("Letterati-Forward") != "" || !slices.Equal(got.header.Values("Set-Cookie"), []string{"own=1"}) {
		t.Errorf("with %v", got.header)
	}
	if seen.RequestURI != "/a%2Fb//c?x;y=%zz" || seen.Host != "app."+domain || seen.Header.Get("Letterati-Forward") != "" {
		t.Errorf("it was asked for %s at %s with %v", seen.RequestURI, seen.Host, seen.Header)
	}
	if c := seen.Header.Get("Cookie"); c != "theirs=2" {
		t.Errorf("with the cookies %q", c)
	}
	if h := seen.Header; h.Get("X-Forwarded-Proto") != "http" || h.Get("X-Forwarded-Host") != "app."+domain || h.Get("X-Forwarded-For") != "127.0.0.1" {
		t.Errorf("for %v", h)
	}

	silent := f.open(space.ForwardTo{Port: 9}, "silent")
	f.user(silent).get(silent.Link).is(t, "nothing listens", http.StatusBadGateway, "port 9", "“Test”")
	f.user(silent).get(silent.Link, "Accept-Language", "zh-CN,en;q=0.5").is(t, "in Chinese", http.StatusBadGateway, "Space「Test」", "zh-Hans")
	ln, broken := f.Machine.Listen()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "SSH-2.0\r\n\r\n")
			_ = c.Close()
		}
	}()
	odd := f.open(space.ForwardTo{Port: broken}, "odd")
	f.user(odd).get(odd.Link).is(t, "it speaks no HTTP", http.StatusBadGateway, "valid HTTP response")

	all, err := f.Look(t.Context(), f.Agent)
	if err != nil || len(all) != 3 || all[0].State != forward.StateThere || all[1].State != forward.StateSilent || all[2].State != forward.StateThere {
		t.Errorf("they are %+v, %v", all, err)
	}
	if err := f.SetEnabled(t.Context(), f.ID, false); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateDisabled)
	user.get(l.Link).is(t, "the Space is away", http.StatusBadGateway, "“Test”", "not connected")
	if all, err := f.Look(t.Context(), f.Agent); err != nil || all[0].State != forward.StateAway {
		t.Errorf("then they are %+v, %v", all, err)
	}
}

func TestFiles(t *testing.T) {
	t.Parallel()
	f := connected(t)
	f.do(`mkdir -p site/sub site/.git site/empty secret
		echo '<h1>one</h1>' > site/page.html; echo abcdef > site/data.txt; echo hidden > site/.env; echo hidden > site/.git/config
		echo '<b>sub</b>' > site/sub/index.html; echo '?' > 'site/a#b ?&.txt'; echo private > secret/key; echo shut > site/shut; chmod 0 site/shut
		ln -s ../secret site/way; ln -s ../secret/key site/key; ln -s data.txt site/link; mkfifo site/pipe; ln -s site moved`)
	dir := f.open(f.path("site"), "")
	b := f.user(dir)
	at := func(p string) string { return dir.Link + p }

	list := b.get(dir.Link)
	list.is(t, "a directory", http.StatusOK, `href="./page.html"`, `href="./sub/"`, `href="./a%23b%20%3F&amp;.txt"`, "a#b ?&amp;.txt", ">sub/<")
	if strings.Contains(list.body, ".git") || strings.Contains(list.body, ".env") {
		t.Errorf("it lists what is hidden: %s", list.body)
	}
	b.get(at("empty/")).is(t, "one that is empty", http.StatusOK, "This directory is empty")
	for _, p := range []string{".env", ".git/config", "%2eenv", "sub/../.env", "sub/%2e%2e/.git/config", "gone", "page.html/x", "%00"} {
		b.get(at(p)).is(t, p, http.StatusNotFound)
	}
	b.get(at("a%23b%20%3F&.txt")).is(t, "an odd name", http.StatusOK, "?")
	b.get(at("shut")).is(t, "one that is shut", http.StatusForbidden, "permission denied")
	b.get(at("pipe")).is(t, "a pipe", http.StatusForbidden, "not a regular file")
	b.get(at("sub/")).is(t, "a directory with a page", http.StatusOK, "<b>sub</b>")
	if got := b.get(at("sub?q=1")); got.status != http.StatusFound || got.header.Get("Location") != "/sub/?q=1" {
		t.Errorf("a directory without a slash: %+v", got)
	}
	if got := b.get(at("page.html/")); got.status != http.StatusFound || got.header.Get("Location") != "/page.html" {
		t.Errorf("a file with a slash: %+v", got)
	}
	// The user alone sees where links lead.
	b.get(at("key")).is(t, "a link to elsewhere", http.StatusOK, "private")
	b.get(at("way/key")).is(t, "a directory elsewhere", http.StatusOK, "private")

	page := b.get(at("page.html"))
	page.is(t, "a page", http.StatusOK, "<h1>one</h1>")
	if !strings.HasPrefix(page.header.Get("Content-Type"), "text/html") || page.header.Get("Cache-Control") != "no-cache" {
		t.Errorf("with %v", page.header)
	}
	if got := b.get(at("page.html"), "If-None-Match", page.header.Get("Etag")); got.status != http.StatusNotModified {
		t.Errorf("unchanged: %+v", got)
	}
	f.do("echo '<h1>two</h1>' > site/page.html")
	b.get(at("page.html"), "If-None-Match", page.header.Get("Etag")).is(t, "changed", http.StatusOK, "<h1>two</h1>")
	if got := b.get(at("data.txt"), "Range", "bytes=2-3"); got.status != http.StatusPartialContent || got.body != "cd" {
		t.Errorf("a part: %+v", got)
	}
	if got := b.ask(http.MethodHead, at("data.txt")); got.status != http.StatusOK || got.header.Get("Content-Length") != "7" || got.body != "" {
		t.Errorf("the head: %+v", got)
	}
	if got := b.ask(http.MethodPut, at("data.txt")); got.status != http.StatusMethodNotAllowed || got.header.Get("Allow") != "GET, HEAD" {
		t.Errorf("written to: %+v", got)
	}

	// Of a file, what is beside it can be opened, too.
	one := f.open(f.path("site/page.html"), "")
	beside := f.user(one)
	beside.get(one.Link).is(t, "a file", http.StatusOK, "<h1>two</h1>")
	beside.get(one.Link+"data.txt").is(t, "beside it", http.StatusOK, "abcdef")
	f.do("rm site/page.html")
	beside.get(one.Link).is(t, "a file that is gone", http.StatusNotFound)
	if all, err := f.Look(t.Context(), f.Agent); err != nil || all[0].State != forward.StateThere || all[1].State != forward.StateMissing {
		t.Errorf("they are %+v, %v", all, err)
	}

	// Public, nothing gets out of the directory, however it is led there.
	for _, l := range []forward.Forward{dir, f.open(f.path("moved"), "")} {
		if err := f.SetPublic(t.Context(), l.ID, true); err != nil {
			t.Fatal(err)
		}
		for who, b := range map[string]browser{"a stranger": f.stranger(), "the user": f.user(l)} {
			b.get(l.Link+"link").is(t, who+" at a link that stays inside", http.StatusOK, "abcdef")
			for _, p := range []string{"key", "way/", "way/key", ".env"} {
				b.get(l.Link+p).is(t, who+" at "+p, http.StatusNotFound)
			}
		}
	}
	f.do("ln -s ../../secret/key site/empty/index.html")
	f.stranger().get(at("empty/")).is(t, "an index.html that leads out", http.StatusNotFound)
	f.stranger().get(at("shut")).is(t, "one that is shut", http.StatusServiceUnavailable)
	for _, name := range []string{"site", "secret", "data.txt", "page.html"} {
		if strings.Contains(f.log.String(), name) {
			t.Errorf("the log has %q", name)
		}
	}
}

func TestSignIn(t *testing.T) {
	t.Parallel()
	f := connected(t)
	ctx := t.Context()
	port := f.serve(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "secret") })
	l, second := f.open(space.ForwardTo{Port: port}, "app"), f.open(space.ForwardTo{Port: port}, "second")

	b := f.stranger()
	got := b.get(l.Link + "a?b=c&d")
	if want := webUI + "/forward?" + (url.Values{"name": {"app"}, "path": {"/a?b=c&d"}}).Encode(); got.status != http.StatusFound || got.header.Get("Location") != want || strings.Contains(got.body, "secret") {
		t.Errorf("without a session: %+v, want %s", got, want)
	}
	b.ask(http.MethodPost, l.Link).is(t, "a form without a session", http.StatusUnauthorized)
	b.get("http://gone."+domain+"/").is(t, "no such link", http.StatusNotFound, "does not exist")
	b.get("http://a.b."+domain+"/").is(t, "deeper down", http.StatusNotFound)
	b.get("http://"+domain+"/").is(t, "the domain itself", http.StatusOK, "Letterati")
	b.get(l.Link+".letterati/other").is(t, "what is Letterati's own", http.StatusNotFound)

	enter := func(session, name, path string) string {
		t.Helper()
		to, err := f.Enter(ctx, auth.SessionKey(session), name, path)
		if err != nil {
			t.Fatal(err)
		}
		return to
	}
	ticket := enter(f.session, "app", "/a?b=c")
	got = b.get(ticket)
	if c := got.header.Get("Set-Cookie"); got.status != http.StatusFound || got.header.Get("Location") != "/a?b=c" || !strings.Contains(c, "HttpOnly") || !strings.Contains(c, "SameSite=Lax") || strings.Contains(c, "Domain") || strings.Contains(c, f.session) {
		t.Errorf("signed in: %+v", got)
	}
	b.get(l.Link).is(t, "then", http.StatusOK, "secret")
	b.get(ticket).is(t, "the ticket once more", http.StatusBadRequest)
	if got := b.get(second.Link); got.status != http.StatusFound {
		t.Errorf("the other link: %+v", got)
	}
	moved := strings.Replace(enter(f.session, "app", "/"), "//app.", "//second.", 1)
	b.get(moved).is(t, "a ticket for the other link", http.StatusBadRequest)
	if got := f.stranger().get(enter(f.session, "app", "//evil.example/")); got.header.Get("Location") != "/" {
		t.Errorf("sent on to %v", got.header)
	}
	if _, err := f.Enter(ctx, auth.SessionKey(f.session), "gone", "/"); !errors.Is(err, forward.ErrNotFound) {
		t.Errorf("a ticket for no link: %v", err)
	}

	// Pages elsewhere may lead here, and no more than that.
	for what, c := range map[string]struct {
		method string
		header []string
		want   int
	}{
		"a link":                 {http.MethodGet, []string{"Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "navigate"}, http.StatusOK},
		"its own page":           {http.MethodPost, []string{"Sec-Fetch-Site", "same-origin", "Sec-Fetch-Mode", "cors"}, http.StatusOK},
		"a script":               {http.MethodGet, []string{"Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "no-cors"}, http.StatusForbidden},
		"a form":                 {http.MethodPost, []string{"Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "navigate"}, http.StatusForbidden},
		"a WebSocket":            {http.MethodGet, []string{"Origin", "http://second." + domain, "Connection", "Upgrade", "Upgrade", "websocket"}, http.StatusForbidden},
		"a WebSocket of its own": {http.MethodGet, []string{"Origin", "http://app." + domain}, http.StatusOK},
	} {
		if got := b.ask(c.method, l.Link, c.header...); got.status != c.want {
			t.Errorf("%s: %d", what, got.status)
		}
	}

	// It is worth no more than the session it came of.
	stale := enter(f.session, "second", "/")
	if err := f.owner.Logout(ctx, f.session); err != nil {
		t.Fatal(err)
	}
	f.Recheck(ctx)
	if got := b.get(l.Link); got.status != http.StatusFound {
		t.Errorf("after signing out: %+v", got)
	}
	b.get(stale).is(t, "a ticket from before", http.StatusBadRequest)
}

func TestPublic(t *testing.T) {
	t.Parallel()
	f := connected(t)
	ctx := t.Context()
	port := f.serve(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "for all") })
	l, silent := f.open(space.ForwardTo{Port: port}, "app"), f.open(space.ForwardTo{Port: 9}, "silent")
	f.do("mkdir site")
	files := f.open(f.path("site"), "")
	for _, one := range []forward.Forward{l, l, silent, files} {
		if err := f.SetPublic(ctx, one.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	b := f.stranger()
	b.get(l.Link).is(t, "anybody", http.StatusOK, "for all")
	away := b.get(silent.Link + "x?y")
	away.is(t, "nothing listens", http.StatusServiceUnavailable, `href="/.letterati/sign-in?path=%2Fx%3Fy"`)
	for _, told := range []string{"port", "Space", "Test", "9", "listen"} {
		if strings.Contains(away.body[strings.Index(away.body, "<main"):], told) {
			t.Errorf("a stranger is told %q: %s", told, away.body)
		}
	}
	if got := b.get(silent.Link + ".letterati/sign-in?path=%2Fx%3Fy"); got.status != http.StatusFound || got.header.Get("Location") != webUI+"/forward?name=silent&path=%2Fx%3Fy" {
		t.Errorf("the way in: %+v", got)
	}
	f.user(silent).get(silent.Link).is(t, "the user", http.StatusBadGateway, "“Test”")
	f.do("rmdir site")
	gone := b.get(files.Link)
	gone.is(t, "a directory that is gone", http.StatusNotFound)
	if strings.Contains(gone.body, "site") {
		t.Errorf("a stranger is told the path: %s", gone.body)
	}

	if err := f.SetPublic(ctx, l.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := b.get(l.Link); got.status != http.StatusFound {
		t.Errorf("no more: %+v", got)
	}
	if err := errors.Join(f.CloseByUser(ctx, l.ID)); err != nil {
		t.Fatal(err)
	}
	b.get(l.Link).is(t, "closed", http.StatusNotFound)
	for what, err := range map[string]error{"close": f.CloseByUser(ctx, l.ID), "public": f.SetPublic(ctx, l.ID, true)} {
		if !errors.Is(err, forward.ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Told once for each change, and not of one that changed nothing.
	var got []string
	for _, e := range f.heard(f.Agent) {
		got = append(got, e.About+" "+strings.Join(e.Names, ","))
	}
	if want := []string{"public app", "public silent", "public site", "private app", "closed app"}; !slices.Equal(got, want) {
		t.Errorf("it was told %q", got)
	}
}

// echo answers an upgrade with whatever comes, and any other request with a line now
// and then, without an end.
func echo(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Upgrade") != "" {
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Upgrade", r.Header.Get("Upgrade"))
		w.WriteHeader(http.StatusSwitchingProtocols)
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = io.Copy(c, rw)
		return
	}
	for r.Context().Err() == nil {
		_, _ = io.WriteString(w, "tick\n")
		_ = http.NewResponseController(w).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// hangs opens what does not end by itself, an upgraded connection and an answer, and
// returns a channel that is closed once both are over.
func (b browser) hangs(l forward.Forward) <-chan struct{} {
	b.f.T.Helper()
	u, _ := url.Parse(l.Link)
	conn, err := b.f.dial(b.f.T.Context(), "", "")
	if err != nil {
		b.f.T.Fatal(err)
	}
	b.f.T.Cleanup(func() { _ = conn.Close() })
	req := "GET / HTTP/1.1\r\nHost: " + u.Host + "\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"
	for _, c := range b.Jar.Cookies(u) {
		req += "Cookie: " + c.String() + "\r\n"
	}
	_, _ = io.WriteString(conn, req+"\r\n")
	r := bufio.NewReader(conn)
	for line := ""; line != "\r\n"; {
		if line, err = r.ReadString('\n'); err != nil {
			b.f.T.Fatal(err)
		}
		if strings.HasPrefix(line, "HTTP") && !strings.Contains(line, "101") {
			b.f.T.Fatalf("upgrade: %s", line)
		}
	}
	_, _ = io.WriteString(conn, "ping\n")
	if got, err := r.ReadString('\n'); got != "ping\n" {
		b.f.T.Fatalf("it says %q, %v", got, err)
	}
	ask, _ := http.NewRequestWithContext(b.f.T.Context(), http.MethodGet, l.Link, nil)
	res, err := b.Do(ask) //nolint:bodyclose // below, once it is over
	if err != nil {
		b.f.T.Fatal(err)
	}
	if line, err := bufio.NewReader(res.Body).ReadString('\n'); line != "tick\n" {
		b.f.T.Fatalf("it says %q, %v", line, err)
	}
	over := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, r)
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		close(over)
	}()
	return over
}

func isOver(t *testing.T, what string, over <-chan struct{}) {
	t.Helper()
	select {
	case <-over:
	case <-time.After(20 * time.Second):
		t.Errorf("%s: it goes on", what)
	}
}

func goesOn(t *testing.T, what string, over <-chan struct{}) {
	t.Helper()
	select {
	case <-over:
		t.Errorf("%s: it was cut off", what)
	case <-time.After(300 * time.Millisecond):
	}
}

// TestCutOff: whatever takes a link away takes what is open through it away as well.
func TestCutOff(t *testing.T) {
	t.Parallel()
	f := connected(t)
	ctx := t.Context()
	port := f.serve(echo)
	link := func(name string) forward.Forward { return f.open(space.ForwardTo{Port: port}, name) }
	public := func(l forward.Forward, public bool) {
		t.Helper()
		if err := f.SetPublic(ctx, l.ID, public); err != nil {
			t.Fatal(err)
		}
	}

	one, other := link("one"), link("other")
	public(one, true)
	stranger, user := f.stranger().hangs(one), f.user(one).hangs(one)
	elsewhere := f.user(other).hangs(other)
	public(one, false)
	isOver(t, "a stranger once it is private", stranger)
	goesOn(t, "the user then", user)
	if err := f.CloseByUser(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	isOver(t, "the user once it is closed", user)
	goesOn(t, "another link", elsewhere)
	if err := f.owner.Logout(ctx, f.session); err != nil {
		t.Fatal(err)
	}
	f.Recheck(ctx)
	isOver(t, "after signing out", elsewhere)
	f.session = f.login()

	own := f.user(link("own")).hangs(link("own"))
	if _, err := f.Close(ctx, f.Agent, f.ID, "own"); err != nil {
		t.Fatal(err)
	}
	isOver(t, "closed by the agent", own)

	// What becomes of the Space or the agent.
	people := f.people()
	hang := func(name string) <-chan struct{} { l := link(name); return f.user(l).hangs(l) }
	paused := hang("paused")
	if err := people.Pause(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	goesOn(t, "while the agent is paused", paused)
	if err := people.Resume(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	if err := f.ChangeGrant(ctx, f.ID, f.Agent, space.Authorized, "a note"); err != nil {
		t.Fatal(err)
	}
	goesOn(t, "with another note", paused)
	if err := f.ChangeGrant(ctx, f.ID, f.Agent, space.Exclusive, ""); err != nil {
		t.Fatal(err)
	}
	isOver(t, "given in another way", paused)
	revoked := hang("revoked")
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	isOver(t, "taken back", revoked)
	f.Give(f.ID, f.Agent, space.Exclusive)
	parted := hang("parted")
	if err := errors.Join(people.Pause(ctx, f.Agent), people.SayGoodbye(ctx, f.Agent, "", "")); err != nil {
		t.Fatal(err)
	}
	isOver(t, "after a goodbye", parted)
	if err := people.Meet(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	var met events.Met
	var raw []byte
	if err := f.Pool.QueryRow(ctx, "SELECT payload FROM events WHERE kind = 'met'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &met); err != nil || !slices.Equal(met.Forwards, []string{"parted"}) {
		t.Errorf("then it is told %+v, %v", met, err)
	}
	deleted := hang("deleted")
	if _, err := f.Delete(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	isOver(t, "deleted", deleted)
	var got []string
	for _, e := range f.heard(f.Agent) {
		got = append(got, e.About+" "+strings.Join(e.Names, ",")+" "+e.Space)
	}
	if want := []string{"public one ", "private one ", "closed one ", "ended other,paused Test", "ended revoked Test", "ended deleted Test"}; !slices.Equal(got, want) {
		t.Errorf("it was told %q", got)
	}
}

// TestInAContainer: the way in is another one, and all is the same.
func TestInAContainer(t *testing.T) {
	t.Parallel()
	s := spacetest.WithKeeper(t)
	s.ID = s.Contain("Home")
	s.Await(space.StateConnected)
	s.Give(s.ID, s.Agent, space.Exclusive)
	f := with(s)
	f.throughTheMachine()
}

// throughTheMachine has a page, a program and an upgraded connection come out of a
// machine. The one for tests has Perl, as every Debian does.
func (f *fixture) throughTheMachine() {
	t := f.T
	t.Helper()
	const program = `use IO::Socket::INET; $/ = "\r\n"; $SIG{CHLD} = "IGNORE";
my $s = IO::Socket::INET->new(LocalAddr => "127.0.0.1", LocalPort => 3000, Listen => 9, ReuseAddr => 1) or die;
while (my $c = $s->accept) {
	next if fork;
	my ($path, $up) = ((split " ", <$c>)[1], 0);
	while (<$c>) { last if $_ eq $/; $up ||= /^upgrade:/i }
	my $said = "from $path";
	syswrite $c, $up ? "HTTP/1.1 101 Go\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n" : "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: " . length($said) . "\r\n\r\n$said";
	if ($up) { $/ = "\n"; while (<$c>) { syswrite $c, $_ } }
	exit;
}`
	if _, err := f.As(f.Agent).Start(t.Context(), f.ID, space.Command{Command: "mkdir -p ~/site && echo '<h1>here</h1>' > ~/site/index.html && exec perl -e " + quote(program)}); err != nil {
		t.Fatal(err)
	}
	app := f.open(space.ForwardTo{Port: 3000}, "app")
	eventually(t, "the program is there", func() bool {
		all, err := f.Look(t.Context(), f.Agent)
		return err == nil && all[0].State == forward.StateThere
	})
	granted, err := f.As(f.Agent).Spaces(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	site := f.open(space.ForwardTo{Path: granted[0].Info.Home + "/site"}, "")
	f.user(site).get(site.Link).is(t, "a page", http.StatusOK, "<h1>here</h1>")
	user := f.user(app)
	user.get(app.Link+"a?b").is(t, "a program", http.StatusOK, "from /a?b")
	conn, err := f.dial(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	u, _ := url.Parse(app.Link)
	_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: "+u.Host+"\r\nCookie: "+user.Jar.Cookies(u)[0].String()+"\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	said := bufio.NewReader(conn)
	for line := ""; line != "ping\n"; {
		if line, err = said.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" { // it may only speak once the answer is there
			_, _ = io.WriteString(conn, "ping\n")
		}
	}
	if err := f.CloseByUser(t.Context(), app.ID); err != nil {
		t.Fatal(err)
	}
	if rest, err := io.ReadAll(said); len(rest) > 0 {
		t.Errorf("then it says %q, %v", rest, err)
	}
}

func eventually(t *testing.T, what string, so func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !so(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not so after a minute: %s", what)
		}
	}
}

// TestAMachineThatStops: the user starts one by opening a link, and nobody else does.
func TestAMachineThatStops(t *testing.T) {
	t.Parallel()
	s := spacetest.InCloud(t)
	s.Rent("Cloud")
	f := with(s)
	f.throughTheMachine()
	granted, err := f.As(f.Agent).Spaces(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	site := f.open(space.ForwardTo{Path: granted[0].Info.Home + "/site"}, "site")
	if err := f.SetPublic(t.Context(), site.ID, true); err != nil {
		t.Fatal(err)
	}
	stranger, user := f.stranger(), f.user(site)
	stranger.get(site.Link).is(t, "while it runs", http.StatusOK, "here")
	// The program would keep it running.
	if _, err := f.As(f.Agent).Start(t.Context(), f.ID, space.Command{Command: "pkill node"}); err != nil {
		t.Fatal(err)
	}
	// Strangers do not keep it from stopping, nor does a page that looks at the links.
	eventually(t, "it stops", func() bool {
		f.Pass(5 * time.Minute)
		stranger.get(site.Link)
		if _, err := f.Look(t.Context(), f.Agent); err != nil {
			t.Fatal(err)
		}
		s, err := f.Get(f.ID)
		return err == nil && s.State == space.StateStopped
	})
	stranger.get(site.Link, "Accept", "text/html").is(t, "a stranger once it is stopped", http.StatusServiceUnavailable, "cannot be opened at present")
	user.get(site.Link, "Sec-Fetch-Mode", "cors").is(t, "a page left open", http.StatusBadGateway, "not connected")
	time.Sleep(300 * time.Millisecond)
	if s := f.Await(space.StateStopped); s.State != space.StateStopped {
		t.Errorf("it is %s", s.State)
	}
	got := user.get(site.Link, "Accept", "text/html")
	got.is(t, "the user opens it", http.StatusServiceUnavailable, "is starting")
	if got.header.Get("Refresh") == "" {
		t.Errorf("the page does not ask again: %v", got.header)
	}
	eventually(t, "it is there", func() bool { return user.get(site.Link, "Accept", "text/html").status == http.StatusOK })
}
