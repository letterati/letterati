package rpcapi_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/forward"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark"
	"github.com/letterati/letterati/internal/im/lark/larktest"
	"github.com/letterati/letterati/internal/im/telegram"
	"github.com/letterati/letterati/internal/im/telegram/telegramtest"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/speech"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/tests3"
	"github.com/letterati/letterati/internal/vault"
	"github.com/letterati/letterati/internal/wake"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

const cookieName = "letterati_test"

type core struct {
	*httptest.Server
	auth  *auth.Service
	clock *clock.Fake
	pool  *pgxpool.Pool
	// files takes those of at most 10 MB. Under /broken they are served without
	// their storage.
	files *files.Store
	bots  *telegramtest.Server
	larks *larktest.Server
	scans *lark.Scans
	im    *im.Service
	pages *presence.Service
	ring  *bell.Bell
	// models knows of outages, as a runner would tell it.
	models *models.Service
}

func serve(t *testing.T) *core {
	t.Helper()
	t.Parallel()
	return serveWith(t, testpg.Pool(t), nil)
}

// serveWith has the Spaces of a core that runs; nil for one that connects none.
func serveWith(t *testing.T, pool *pgxpool.Pool, spaces *space.Manager) *core {
	t.Helper()
	clk := clock.NewFake(start)
	if _, err := dbq.New(pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	a := auth.New(pool, clk, log)
	ring := &bell.Bell{}
	v, err := vault.Open(filepath.Join(t.TempDir(), "key"), log)
	if err != nil {
		t.Fatal(err)
	}
	if spaces == nil {
		spaces = space.New(space.Options{Pool: pool, Vault: v, Clock: clk, Log: log, Bell: ring})
	}
	people := agents.New(pool, clk, ring)
	people.Machines = spaces
	chats := rooms.New(pool, clk, ring)
	kept, _ := tests3.Files(t, pool, clk, 10<<20)
	coding := codingagent.New(codingagent.Options{Pool: pool, Clock: clk, Log: log, Bell: ring, Spaces: spaces, Rooms: chats, Files: kept, Drivers: codingtest.Vendors})
	bots := telegramtest.New(t)
	tg := telegram.New(bots.URL)
	larks := larktest.New(clk.Now)
	t.Cleanup(larks.Close)
	lk := lark.New(larks.URL, clk)
	pages := presence.New(presence.Options{Pool: pool, Clock: clk, Log: log, Bell: ring})
	messaging := im.New(im.Options{Pool: pool, Vault: v, Clock: clk, Log: log, Bell: ring, Files: kept, Presence: pages, Adapters: map[string]im.Adapter{telegram.Platform: tg, lark.Platform: lk}})
	scans, providers := lark.NewScans(lk, messaging, log), models.New(pool, v, clk, log)
	links, err := forward.New(forward.Options{Pool: pool, Clock: clk, Log: log, Bell: ring, Spaces: spaces, URL: "https://links.example", PublicURL: "https://letterati.example"})
	if err != nil {
		t.Fatal(err)
	}
	o := rpcapi.Options{
		Forwards: links,
		Speech:   speech.New(speech.Options{Pool: pool, Clock: clk, Log: log, Access: providers.Access, Models: providers.Transcribers}),
		Auth:     a, Models: providers, Agents: people, Rooms: chats, Coding: coding, Runner: wake.New(wake.Options{}), Spaces: spaces, IM: messaging, Telegram: tg, Lark: scans, Presence: pages, Notices: notices.New(pool, clk, log, ring), Files: kept, Skills: skills.New(skills.Options{Pool: pool, Clock: clk, Log: log, Files: kept}), Bell: ring, Pool: pool, Clock: clk, Log: log, CookieName: cookieName, Version: "v1", Migration: 9, StartedAt: start,
	}
	mux := http.NewServeMux()
	mux.Handle("/", rpcapi.Handler(o))
	mux.Handle(rpcapi.FilesPath, rpcapi.Files(o))
	if o.Files, err = files.New(files.Options{Pool: pool, Clock: clk, Log: log, URL: "http://a:" + "b@127.0.0.1:1/none", Max: 1}); err != nil {
		t.Fatal(err)
	}
	mux.Handle("/broken"+rpcapi.FilesPath, http.StripPrefix("/broken", rpcapi.Files(o)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &core{srv, a, clk, pool, kept, bots, larks, scans, messaging, pages, ring, providers}
}

// page is a browser's: it keeps the session cookie and sends it along.
type page struct {
	base   http.RoundTripper
	cookie *http.Cookie
	set    int // how often the core set it
}

func (p *page) RoundTrip(r *http.Request) (*http.Response, error) {
	if p.cookie != nil {
		r.AddCookie(p.cookie)
	}
	res, err := p.base.RoundTrip(r)
	if err == nil {
		for _, c := range res.Cookies() {
			p.cookie, p.set = c, p.set+1
		}
	}
	return res, err
}

func (c *core) page() (*page, *http.Client) {
	p := &page{base: c.Client().Transport}
	return p, &http.Client{Transport: p}
}

func (c *core) login(t *testing.T, h *http.Client) {
	t.Helper()
	code, err := c.auth.IssueCode(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := letterativ1connect.NewAuthServiceClient(h, c.URL+rpcapi.Prefix).
		Login(t.Context(), connect.NewRequest(&letterativ1.LoginRequest{Code: code})); err != nil {
		t.Fatal(err)
	}
}

func (c *core) watch(t *testing.T, h *http.Client) *connect.ServerStreamForClient[letterativ1.WatchResponse] {
	t.Helper()
	stream, err := letterativ1connect.NewSystemServiceClient(h, c.URL+rpcapi.Prefix).
		Watch(t.Context(), connect.NewRequest(&letterativ1.WatchRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	return stream
}

// beat lets one heartbeat pass once the stream waits for it, and with it the
// check of its session.
func (c *core) beat() {
	for c.clock.Waiters() < 2 {
		time.Sleep(time.Millisecond)
	}
	c.clock.Advance(15 * time.Second)
}

func TestWatchAnswersAtOnceAndBeats(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	stream := c.watch(t, h)
	if !stream.Receive() {
		t.Fatalf("no first message: %v", stream.Err())
	}
	if m := stream.Msg(); m.GetVersion() != "v1" || m.GetMigration() != 9 || !m.GetStartedAt().AsTime().Equal(start) {
		t.Errorf("got %v", m)
	}
	c.beat()
	if !stream.Receive() {
		t.Fatalf("no heartbeat: %v", stream.Err())
	}
}

// Every method there is, so that a new service cannot be forgotten.
func TestEverythingButLoginNeedsASession(t *testing.T) {
	c := serve(t)
	seen := 0
	protoregistry.GlobalFiles.RangeFilesByPackage("letterati.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				procedure := fmt.Sprintf("/%s/%s", service.FullName(), method.Name())
				if procedure == letterativ1connect.AuthServiceLoginProcedure {
					continue
				}
				seen++
				if code := c.call(t, procedure, method.IsStreamingServer(), nil); code != "unauthenticated" {
					t.Errorf("%s without a session: %s", procedure, code)
				}
			}
		}
		return true
	})
	if seen == 0 {
		t.Error("no methods found")
	}
}

func TestOtherSitesAreRefused(t *testing.T) {
	c := serve(t)
	p, h := c.page()
	c.login(t, h)
	for name, header := range map[string]map[string]string{
		"another site":           {"Sec-Fetch-Site": "cross-site"},
		"another port":           {"Sec-Fetch-Site": "same-site"},
		"another, plain HTTP":    {"Origin": "http://evil.example"},
		"another, login as well": {"Origin": "http://evil.example", "procedure": letterativ1connect.AuthServiceLoginProcedure},
	} {
		procedure := letterativ1connect.AuthServiceLogoutProcedure
		if other, ok := header["procedure"]; ok {
			procedure = other
			delete(header, "procedure")
		}
		header["Cookie"] = p.cookie.Name + "=" + p.cookie.Value
		if code := c.call(t, procedure, false, header); code != "permission_denied" {
			t.Errorf("%s: %s", name, code)
		}
	}
	if err := c.auth.Check(t.Context(), p.cookie.Value); err != nil {
		t.Errorf("the session is gone: %v", err)
	}
}

// call posts an empty message and returns the error code of the answer.
func (c *core) call(t *testing.T, procedure string, stream bool, header map[string]string) string {
	t.Helper()
	kind, body := "application/json", "{}"
	if stream {
		kind, body = "application/connect+json", "\x00\x00\x00\x00\x02{}"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+rpcapi.Prefix+procedure, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", kind)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := c.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	answer := make([]byte, 4096)
	n, _ := res.Body.Read(answer)
	_, rest, _ := strings.Cut(string(answer[:n]), `"code":"`)
	code, _, _ := strings.Cut(rest, `"`)
	return code
}

func TestTheCookie(t *testing.T) {
	c := serve(t)
	p, h := c.page()
	c.login(t, h)
	first := *p.cookie
	if !first.HttpOnly || first.SameSite != http.SameSiteStrictMode || first.Secure || first.MaxAge != 30*24*60*60 {
		t.Errorf("after login: %v", &first)
	}
	// A session in use goes on, and its cookie with it.
	c.clock.Advance(48 * time.Hour)
	if stream := c.watch(t, h); !stream.Receive() {
		t.Fatal(stream.Err())
	}
	if p.set != 2 || p.cookie.Value != first.Value || p.cookie.MaxAge != first.MaxAge {
		t.Errorf("two days later, set %d times: %v", p.set, p.cookie)
	}
}

func TestBehindHTTPSTheCookieIsSecure(t *testing.T) {
	c := serve(t)
	p, h := c.page()
	code, err := c.auth.IssueCode(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	req := connect.NewRequest(&letterativ1.LoginRequest{Code: code})
	req.Header().Set("X-Forwarded-Proto", "https")
	if _, err := letterativ1connect.NewAuthServiceClient(h, c.URL+rpcapi.Prefix).Login(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if !p.cookie.Secure {
		t.Errorf("got %v", p.cookie)
	}
}

func TestLogoutEndsOpenStreams(t *testing.T) {
	c := serve(t)
	p, h := c.page()
	c.login(t, h)
	stream := c.watch(t, h)
	if !stream.Receive() {
		t.Fatal(stream.Err())
	}
	if _, err := letterativ1connect.NewAuthServiceClient(h, c.URL+rpcapi.Prefix).
		Logout(t.Context(), connect.NewRequest(&letterativ1.LogoutRequest{})); err != nil {
		t.Fatal(err)
	}
	if p.cookie.MaxAge >= 0 {
		t.Errorf("the cookie stays: %v", p.cookie)
	}
	c.beat()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for stream.Receive() { // a last heartbeat may win the race
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the stream is still open")
	}
}

func TestWrongCodesSayWhy(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	api := letterativ1connect.NewAuthServiceClient(h, c.URL+rpcapi.Prefix)
	for i := range 11 {
		want := connect.CodeInvalidArgument
		if i == 10 {
			want = connect.CodeResourceExhausted
		}
		_, err := api.Login(t.Context(), connect.NewRequest(&letterativ1.LoginRequest{Code: "nope"}))
		if connect.CodeOf(err) != want {
			t.Fatalf("try %d: %v", i+1, err)
		}
	}
}
