package chatgpt_test

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/chatgpt"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/llm"
)

const install = "7b0c5a52-7c0e-4a8e-9f7e-0d6c1f4f2a10"

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// serve answers every token request with what answer returns.
func serve(t *testing.T, answer func(url.Values) (int, string)) (*chatgpt.Client, *clock.Fake) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		status, body := answer(r.PostForm)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	clk := clock.NewFake(start)
	c := chatgpt.New(clk)
	c.TokenURL = srv.URL
	return c, clk
}

func query(t *testing.T, page string) url.Values {
	t.Helper()
	u, err := url.Parse(page)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func tokens(nonce, scope string) string {
	claims := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"nonce":%q,"email":"owner@example.com"}`, nonce))
	return fmt.Sprintf(`{"access_token":"a","refresh_token":"r","id_token":"h.%s.s","expires_in":3600,"scope":%q,"earliest_refresh_at":%d}`,
		claims, scope, start.Add(40*time.Minute).Unix())
}

func TestTheCodeIsTradedWithItsProof(t *testing.T) {
	t.Parallel()
	var sent url.Values
	var nonce string
	c, _ := serve(t, func(form url.Values) (int, string) {
		sent = form
		return http.StatusOK, tokens(nonce, "openid chatgpt.tokens.use.direct")
	})
	q := query(t, c.Start("", install, 7881))
	nonce = q.Get("nonce")
	if q.Get("redirect_uri") != "http://127.0.0.1:7881/auth/callback" || q.Get("ext_agent_host_id") != "urn:uuid:"+install {
		t.Errorf("asked with %v", q)
	}
	callback := q.Get("redirect_uri") + "?code=the-code&client_id=mine&state=" + q.Get("state")
	g, err := c.Finish(t.Context(), " "+callback+"\n")
	if err != nil {
		t.Fatal(err)
	}
	want := chatgpt.Grant{ClientID: "mine", Email: "owner@example.com", Tokens: chatgpt.Tokens{
		Access: "a", Refresh: "r", ExpiresAt: start.Add(time.Hour), RefreshAt: start.Add(40 * time.Minute),
	}}
	if !g.Tokens.RefreshAt.Equal(want.Tokens.RefreshAt) || g.ClientID != want.ClientID || g.Email != want.Email || !g.Tokens.ExpiresAt.Equal(want.Tokens.ExpiresAt) {
		t.Errorf("grant %+v", g)
	}
	proof := sha256.Sum256([]byte(sent.Get("code_verifier")))
	if sent.Get("code") != "the-code" || sent.Get("client_id") != "mine" || q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(proof[:]) {
		t.Errorf("sent %v", sent)
	}
	if _, err := c.Finish(t.Context(), callback); !errors.Is(err, chatgpt.ErrExpired) {
		t.Errorf("used twice: %v", err)
	}
}

func TestWhatIsNotALogin(t *testing.T) {
	t.Parallel()
	status, body := http.StatusOK, tokens("another", "chatgpt.tokens.use.direct")
	c, clk := serve(t, func(url.Values) (int, string) { return status, body })
	finish := func(clientID, extra string) error {
		_, err := c.Finish(t.Context(), "/auth/callback?state="+query(t, c.Start(clientID, install, 1)).Get("state")+extra)
		return err
	}
	for _, address := range []string{"", "https://example.com/", "::", "http://127.0.0.1:1/auth/callback?code=c"} {
		if _, err := c.Finish(t.Context(), address); !errors.Is(err, chatgpt.ErrNotCallback) {
			t.Errorf("%q: %v", address, err)
		}
	}
	for name, tt := range map[string]struct {
		clientID, extra string
		want            error
	}{
		"no code":           {"mine", "", chatgpt.ErrNotCallback},
		"no client":         {"", "&code=c", chatgpt.ErrNotCallback},
		"another client":    {"mine", "&code=c&client_id=yours", chatgpt.ErrNotCallback},
		"the owner said no": {"mine", "&error=access_denied", chatgpt.ErrDenied},
	} {
		if err := finish(tt.clientID, tt.extra); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var e *llm.Error
	if err := finish("mine", "&code=c"); !errors.As(err, &e) || e.Kind != llm.KindUnknown {
		t.Errorf("another login's answer: %v", err)
	}
	status, body = http.StatusBadRequest, `{"error":"invalid_grant"}`
	if err := finish("mine", "&code=c"); !errors.As(err, &e) || e.Kind != llm.KindAuth {
		t.Errorf("refused: %v", err)
	}
	status = http.StatusBadGateway
	if err := finish("mine", "&code=c"); !errors.As(err, &e) || e.Kind != llm.KindUnavailable {
		t.Errorf("down: %v", err)
	}

	page := c.Start("mine", install, 1)
	clk.Advance(15 * time.Minute)
	if _, err := c.Finish(t.Context(), "/auth/callback?code=c&state="+query(t, page).Get("state")); !errors.Is(err, chatgpt.ErrExpired) {
		t.Errorf("too late: %v", err)
	}
}

func TestWithoutTheSubscriptionScopeItIsNotApproved(t *testing.T) {
	t.Parallel()
	var nonce string
	c, _ := serve(t, func(url.Values) (int, string) { return http.StatusOK, tokens(nonce, "openid") })
	q := query(t, c.Start("mine", install, 1))
	nonce = q.Get("nonce")
	if _, err := c.Finish(t.Context(), "/auth/callback?code=c&state="+q.Get("state")); !errors.Is(err, chatgpt.ErrDenied) {
		t.Errorf("got %v", err)
	}
}
