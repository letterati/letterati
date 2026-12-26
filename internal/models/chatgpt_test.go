package models_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/chatgpt"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/vault"
)

// fakeChatGPT hands out tokens that last an hour. A refresh token works once.
type fakeChatGPT struct {
	*httptest.Server
	mu      sync.Mutex
	nonce   string
	issued  int
	down    bool
	clients []string // of each token request
}

func newFakeChatGPT(t *testing.T) *fakeChatGPT {
	t.Helper()
	f := &fakeChatGPT{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/models" {
			_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-7","visibility":"list"}]}`)
			return
		}
		f.clients = append(f.clients, r.FormValue("client_id"))
		if f.down {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		if r.FormValue("grant_type") == "refresh_token" && r.FormValue("refresh_token") != fmt.Sprintf("refresh-%d", f.issued) {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		f.issued++
		claims := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"nonce":%q,"email":"owner@example.com"}`, f.nonce))
		_, _ = fmt.Fprintf(w, `{"access_token":"access-%d","refresh_token":"refresh-%d","id_token":"h.%s.s","expires_in":3600,"scope":"openid chatgpt.tokens.use.direct"}`,
			f.issued, f.issued, claims)
	}))
	t.Cleanup(f.Close)
	return f
}

type chatGPTTest struct {
	*models.Service
	fake  *fakeChatGPT
	clock *clock.Fake
}

func chatGPTService(t *testing.T) chatGPTTest {
	t.Helper()
	v, err := vault.Open(filepath.Join(t.TempDir(), "key"), quiet)
	if err != nil {
		t.Fatal(err)
	}
	clk, fake := clock.NewFake(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)), newFakeChatGPT(t)
	s := models.New(testpg.Pool(t), v, clk, quiet)
	s.UseChatGPTAt(fake.URL)
	return chatGPTTest{s, fake, clk}
}

// login does what the browser does: it takes the page and comes back with
// the state and what extra says.
func (c chatGPTTest) login(t *testing.T, extra string) (sent url.Values, err error) {
	t.Helper()
	page, err := c.StartChatGPT(t.Context(), 7881)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(page)
	if err != nil {
		t.Fatal(err)
	}
	c.fake.mu.Lock()
	c.fake.nonce = u.Query().Get("nonce")
	c.fake.mu.Unlock()
	return u.Query(), c.FinishChatGPT(t.Context(), u.Query().Get("redirect_uri")+"?state="+u.Query().Get("state")+extra)
}

func TestChatGPTKeepsItsClientAndRenewsItsToken(t *testing.T) {
	t.Parallel()
	ctx, s := t.Context(), chatGPTService(t)
	first, err := s.login(t, "&code=c&client_id=mine")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Providers(ctx); err != nil || len(got) != 1 || got[0].Account != "owner@example.com" {
		t.Fatalf("providers %+v %v", got, err)
	}
	if list := lists(t, s.Service)[models.Chat]; !slices.Equal(list, []llm.Target{{Provider: llm.ProviderChatGPT, Model: "gpt-7"}}) {
		t.Errorf("chosen %+v", list)
	}

	// Many at once when it is time to renew: the refresh token is used once.
	s.clock.Advance(55 * time.Minute)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if a, err := s.Access(ctx, llm.ProviderChatGPT); err != nil || a.Key != "access-2" {
				t.Errorf("renewed: %+v %v", a, err)
			}
		})
	}
	wg.Wait()

	// While ChatGPT is down, a token that still works is used, and then none.
	s.fake.mu.Lock()
	s.fake.down = true
	s.fake.mu.Unlock()
	s.clock.Advance(55 * time.Minute)
	if a, err := s.Access(ctx, llm.ProviderChatGPT); err != nil || a.Key != "access-2" {
		t.Errorf("down: %+v %v", a, err)
	}
	s.clock.Advance(10 * time.Minute)
	if _, err := s.Access(ctx, llm.ProviderChatGPT); kind(err) != llm.KindUnavailable {
		t.Errorf("down for long: %v", err)
	}
	s.fake.mu.Lock()
	s.fake.down = false
	s.fake.mu.Unlock()
	if a, err := s.Access(ctx, llm.ProviderChatGPT); err != nil || a.Key != "access-3" {
		t.Errorf("back: %+v %v", a, err)
	}

	// Connected anew, it is the same client as before.
	if err := s.Disconnect(ctx, llm.ProviderChatGPT); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Access(ctx, llm.ProviderChatGPT); kind(err) != llm.KindNotConnected {
		t.Errorf("disconnected: %v", err)
	}
	again, err := s.login(t, "&code=c")
	if err != nil {
		t.Fatal(err)
	}
	if first.Get("client_id") != "dynamic_agent_client" || first.Get("agent_name_hint") == "" ||
		again.Get("client_id") != "mine" || again.Has("agent_name_hint") || first.Get("ext_agent_host_id") != again.Get("ext_agent_host_id") {
		t.Errorf("first %v\nagain %v", first, again)
	}
	for _, id := range s.fake.clients {
		if id != "mine" {
			t.Errorf("token requests as %q", s.fake.clients)
		}
	}
}

func TestAChatGPTLoginThatWasNotApproved(t *testing.T) {
	t.Parallel()
	ctx, s := t.Context(), chatGPTService(t)
	if _, err := s.login(t, "&error=access_denied&client_id=mine"); !errors.Is(err, chatgpt.ErrDenied) {
		t.Errorf("denied: %v", err)
	}
	if got, _ := s.Providers(ctx); len(got) != 0 {
		t.Errorf("providers %+v", got)
	}
	// It has been registered all the same.
	if sent, err := s.login(t, "&code=c"); err != nil || sent.Get("client_id") != "mine" {
		t.Errorf("again: %v %v", sent, err)
	}
}
