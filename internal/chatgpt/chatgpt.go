// Package chatgpt signs in with ChatGPT, so that agents can run on the
// owner's subscription.
//
// The first login registers this installation: it goes out under a shared
// client id and comes back with one of its own, which every later login and
// refresh uses.
package chatgpt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/llm"
)

const (
	authorizeURL = "https://auth.openai.com/api/accounts/authorize"
	tokenURL     = "https://auth.openai.com/api/accounts/oauth/token" //nolint:gosec // an address, not a token
	resource     = "https://api.openai.com/v1"
	firstClient  = "dynamic_agent_client"
	appName      = "Letterati"

	// useScope is the one that lets the core spend the subscription.
	useScope = "chatgpt.tokens.use.direct"
	scopes   = "openid profile email offline_access resource.invoke " + useScope

	// CallbackPath is where the browser returns to, on 127.0.0.1: the only
	// kind of address ChatGPT sends it to.
	CallbackPath = "/auth/callback"

	loginTTL = 15 * time.Minute
	timeout  = 30 * time.Second
)

var (
	// ErrNotCallback means that an address is not one a login ends at.
	ErrNotCallback = errors.New("this is not the address the login ended at")
	// ErrExpired means that the login was started too long ago, before the
	// core restarted, or is finished already.
	ErrExpired = errors.New("this login has expired or was used; start again")
	// ErrDenied means that the owner did not agree, or not to all of it.
	ErrDenied = errors.New("the login was not approved")
)

// Tokens are what a login is worth.
type Tokens struct {
	Access    string    `json:"access"`
	Refresh   string    `json:"refresh"`
	ExpiresAt time.Time `json:"expires_at"`
	// RefreshAt is the earliest time ChatGPT takes the refresh token.
	RefreshAt time.Time `json:"refresh_at"`
}

// Grant is a finished login.
type Grant struct {
	ClientID string
	Email    string
	Tokens   Tokens
}

// Client talks to ChatGPT's login. Logins under way are kept in memory.
type Client struct {
	// AuthorizeURL and TokenURL are ChatGPT's; tests put their own.
	AuthorizeURL, TokenURL string

	http  *http.Client
	clock clock.Clock

	mu      sync.Mutex
	pending map[string]pending
}

type pending struct {
	clientID, verifier, nonce, redirect string
	until                               time.Time
}

// New returns a client.
func New(c clock.Clock) *Client {
	return &Client{
		AuthorizeURL: authorizeURL, TokenURL: tokenURL,
		http: &http.Client{Timeout: timeout}, clock: c, pending: map[string]pending{},
	}
}

// Start returns the page to send the owner to. clientID is empty for an
// installation that has none yet. port is where the browser reaches the core
// on its own machine, if it does.
func (c *Client) Start(clientID, installID string, port int) string {
	p := pending{
		clientID: clientID, verifier: random(32), nonce: random(24),
		redirect: fmt.Sprintf("http://127.0.0.1:%d%s", port, CallbackPath), until: c.clock.Now().Add(loginTTL),
	}
	state := random(24)
	c.mu.Lock()
	maps.DeleteFunc(c.pending, func(_ string, old pending) bool { return !c.clock.Now().Before(old.until) })
	c.pending[state] = p
	c.mu.Unlock()

	challenge := sha256.Sum256([]byte(p.verifier))
	q := url.Values{
		"client_id": {clientID}, "ext_agent_host_id": {"urn:uuid:" + installID},
		"response_type": {"code"}, "redirect_uri": {p.redirect}, "scope": {scopes}, "resource": {resource},
		"state": {state}, "nonce": {p.nonce},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	if clientID == "" {
		q.Set("client_id", firstClient)
		q.Set("agent_name_hint", appName)
	}
	return c.AuthorizeURL + "?" + q.Encode()
}

// Finish takes the address the browser ended up at. The state in it is proof
// enough that the owner started the login: it is random, works once, and was
// only given to them.
//
// With ErrDenied the grant may still hold a client id to keep.
func (c *Client) Finish(ctx context.Context, callback string) (Grant, error) {
	u, err := url.Parse(strings.TrimSpace(callback))
	if err != nil || u.Query().Get("state") == "" {
		return Grant{}, ErrNotCallback
	}
	q := u.Query()
	c.mu.Lock()
	p, ok := c.pending[q.Get("state")]
	delete(c.pending, q.Get("state"))
	c.mu.Unlock()
	if !ok || !c.clock.Now().Before(p.until) {
		return Grant{}, ErrExpired
	}
	g := Grant{ClientID: p.clientID}
	if issued := q.Get("client_id"); issued != "" {
		if g.ClientID != "" && g.ClientID != issued {
			return Grant{}, ErrNotCallback
		}
		g.ClientID = issued
	}
	if q.Get("error") != "" {
		return g, ErrDenied
	}
	if g.ClientID == "" || q.Get("code") == "" {
		return Grant{}, ErrNotCallback
	}
	answer, err := c.token(ctx, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {g.ClientID}, "code": {q.Get("code")},
		"code_verifier": {p.verifier}, "redirect_uri": {p.redirect}, "resource": {resource},
	})
	if err != nil {
		return g, err
	}
	// The token came straight from ChatGPT, so its signature adds nothing.
	// The nonce ties it to this login.
	claims := claims(answer.IDToken)
	if claims.Nonce != p.nonce {
		return g, failed(llm.KindUnknown, errors.New("the answer belongs to another login"))
	}
	if !slices.Contains(strings.Fields(answer.Scope), useScope) {
		return g, ErrDenied
	}
	g.Email, g.Tokens = claims.Email, answer.tokens(c.clock.Now())
	if g.Tokens.Access == "" || g.Tokens.Refresh == "" {
		return g, failed(llm.KindUnknown, errors.New("the answer lacks a token"))
	}
	return g, nil
}

// Refresh trades a refresh token for new tokens. The old one is used up, so
// the caller must keep what comes back.
func (c *Client) Refresh(ctx context.Context, clientID string, old Tokens) (Tokens, error) {
	answer, err := c.token(ctx, url.Values{
		"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {old.Refresh}, "resource": {resource},
	})
	if err != nil {
		return Tokens{}, err
	}
	t := answer.tokens(c.clock.Now())
	if t.Refresh == "" {
		t.Refresh = old.Refresh
	}
	if t.Access == "" {
		return Tokens{}, failed(llm.KindUnknown, errors.New("the answer lacks a token"))
	}
	return t, nil
}

type tokenAnswer struct {
	Access    string          `json:"access_token"`
	Refresh   string          `json:"refresh_token"`
	IDToken   string          `json:"id_token"`
	ExpiresIn int             `json:"expires_in"`
	Scope     string          `json:"scope"`
	RefreshAt json.RawMessage `json:"earliest_refresh_at"`
}

func (a tokenAnswer) tokens(now time.Time) Tokens {
	life := time.Duration(a.ExpiresIn) * time.Second
	t := Tokens{Access: a.Access, Refresh: a.Refresh, ExpiresAt: now.Add(life), RefreshAt: now.Add(life * 9 / 10)}
	raw := strings.Trim(string(a.RefreshAt), `"`)
	if sec, err := strconv.ParseFloat(raw, 64); err == nil && sec > 0 {
		t.RefreshAt = time.Unix(int64(sec), 0).UTC()
	} else if at, err := time.Parse(time.RFC3339, raw); err == nil {
		t.RefreshAt = at
	}
	return t
}

func (c *Client) token(ctx context.Context, form url.Values) (tokenAnswer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		return tokenAnswer{}, failed(llm.KindUnavailable, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return tokenAnswer{}, failed(llm.KindUnavailable, err)
	}
	if res.StatusCode != http.StatusOK {
		kind := llm.KindAuth
		if res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests {
			kind = llm.KindUnavailable
		}
		// An error's body holds no tokens.
		return tokenAnswer{}, failed(kind, fmt.Errorf("HTTP %d: %.300s", res.StatusCode, body))
	}
	var a tokenAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return tokenAnswer{}, failed(llm.KindUnavailable, errors.New("the answer is not JSON"))
	}
	return a, nil
}

func failed(kind llm.ErrorKind, err error) error {
	return &llm.Error{Kind: kind, Provider: llm.ProviderChatGPT, Err: err}
}

func claims(idToken string) (out struct {
	Nonce string `json:"nonce"`
	Email string `json:"email"`
}) {
	if parts := strings.Split(idToken, "."); len(parts) == 3 {
		if raw, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
			_ = json.Unmarshal(raw, &out) // no nonce then, which fails
		}
	}
	return out
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}
