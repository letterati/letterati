// Package lark is the adapter of internal/im for Lark, which is called Feishu in
// China: one platform at two addresses, with the same API. An agent's account
// there is an app of the user's own that is a bot. It is made by scanning a code
// (Scans), and what is written to it comes over a socket, so that nothing here
// has to be reachable from outside.
//
// The API is documented at https://open.larksuite.com/document and
// https://open.feishu.cn/document. How the code and the socket work is not; that
// is from the vendor's own library, github.com/larksuite/oapi-sdk-go.
//
// No error leaves this package with an app's secret, its token or the address of
// its socket in it (internal/im/wire).
package lark

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

// Platform is what Lark is called in the database.
const Platform = "lark"

const (
	// patience is how long any answer may take.
	patience = 20 * time.Second
	// early is how long before its end a token is not used any more.
	early = 5 * time.Minute
	// maxAnswer is how many bytes of an answer are read: fifty messages, each as
	// long as may be.
	maxAnswer = 32 << 20
)

// Lark speaks with Lark and Feishu.
type Lark struct {
	api   string
	clock clock.Clock
	http  *http.Client

	mu   sync.Mutex
	apps map[string]*app // by account
}

// New returns an adapter. api is empty, or the address of something that stands
// in for all the hosts there are: it is asked with the name of the host first in
// the path. The proxy settings of the environment apply.
func New(api string, c clock.Clock) *Lark {
	return &Lark{api: strings.TrimRight(api, "/"), clock: c, http: wire.Client(), apps: map[string]*app{}}
}

// Name is what users call it, under either name.
func (l *Lark) Name() string { return "Lark / 飞书" }

func (l *Lark) at(host string) string {
	if l.api == "" {
		return "https://" + host
	}
	return l.api + "/" + host
}

// brand is where somebody has their account: the two know nothing of each
// other's users and apps.
type brand string

const (
	feishu brand = "feishu"
	larks  brand = "lark"
)

func (b brand) open() string {
	if b == larks {
		return "open.larksuite.com"
	}
	return "open.feishu.cn"
}

func (b brand) accounts() string {
	if b == larks {
		return "accounts.larksuite.com"
	}
	return "accounts.feishu.cn"
}

// credential is what is kept of an app besides its id.
type credential struct {
	Secret string `json:"secret"`
	Brand  brand  `json:"brand"`
	// User is who made the app, by the id they have for it. Nobody else is heard.
	User string `json:"user"`
}

// app is one at work, with what need not be kept.
type app struct {
	id string
	credential

	mu    sync.Mutex
	token string
	until time.Time

	// chat is the one with the user, once something was sent there and found is
	// closed.
	chat  string
	knows sync.Once
	found chan struct{}
}

func (a *app) know(chat string) {
	if chat != "" {
		a.knows.Do(func() { a.chat = chat; close(a.found) })
	}
}

func (l *Lark) app(c im.Connection) (*app, error) {
	var with credential
	if err := json.Unmarshal(c.Credential, &with); err != nil {
		return nil, &im.Trouble{Problem: im.ProblemRefused}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.apps[c.Account]
	if a == nil || a.credential != with {
		a = &app{id: c.Account, credential: with, found: make(chan struct{})}
		l.apps[c.Account] = a
	}
	return a, nil
}

// refusal is Lark saying no: it has done nothing of what it was asked.
type refusal struct {
	Status, Code int
	Msg          string
	// After is how long it wants not to be asked.
	After time.Duration
}

func (r *refusal) Error() string { return fmt.Sprintf("lark: %d %s", r.Code, r.Msg) }

// Detail is what it said, for the user to read or look up.
func (r *refusal) detail() string {
	return fmt.Sprintf("%s (%d)", strings.TrimRight(r.Msg, ". "), r.Code)
}

// The codes are those of
// https://open.feishu.cn/document/ukTMukTMukTM/ugjM14COyUjL4ITN and of the pages
// on each method.
var (
	// stale says that a token is not valid, or not any more.
	stale = []int{99991661, 99991663, 99991664, 99991665, 99991668, 99991671, 99991677}
	// passing says that it may be otherwise soon: too many calls, for a second or a
	// whole month, or trouble of Lark's own.
	passing = []int{1, 5000, 10012, 10013, 55001, 90217, 230020, 1000004, 1000005, 99991400, 99991403, socketTrouble}
	// disabled says that the app was switched off, or taken out of the user's
	// organisation.
	disabled = []int{10014, 20009, 99991662, 99991673}
	// unready says that the app is no bot. It was made as one, so what makes it one
	// has not been allowed yet.
	unready = []int{11205, 230006}
	// credentials says that the app or its secret is not known, or still not after a
	// new token.
	credentials = append([]int{10003, 10015}, stale...)
)

func (r *refusal) passes() bool {
	return r.Status >= 500 || r.Status == http.StatusTooManyRequests || slices.Contains(passing, r.Code)
}

// trouble is what an error says about the app, where it does.
func trouble(err error) error {
	r, ok := errors.AsType[*refusal](err)
	switch {
	case !ok || r.passes():
		return err
	case r.Code == socketsFull:
		return &im.Trouble{Problem: im.ProblemElsewhere, Detail: r.detail()}
	case slices.Contains(unready, r.Code):
		return &im.Trouble{Problem: im.ProblemUnapproved, Detail: r.detail()}
	// A wrong secret has been seen to come with the code of an app that is off.
	case slices.Contains(disabled, r.Code) && !strings.Contains(strings.ToLower(r.Msg), "secret"):
		return &im.Trouble{Problem: im.ProblemDisabled, Detail: r.detail()}
	}
	return &im.Trouble{Problem: im.ProblemRefused, Detail: r.detail()}
}

// call asks the API one thing as an app. It returns a *refusal when Lark says no,
// and wire.Unheard when it was not asked; after any other error it may have been.
func (l *Lark) call(ctx context.Context, a *app, method, path string, params url.Values, body, result any) error {
	for again := false; ; again = true {
		token, err := l.token(ctx, a)
		if err != nil {
			// Without one the question itself was not asked, whatever became of that
			// about the token.
			if _, ok := errors.AsType[*refusal](err); ok {
				return err
			}
			return wire.Never(err)
		}
		err = l.ask(ctx, method, a.Brand.open(), path+query(params), token, body, result, a.Secret, token)
		if r, ok := errors.AsType[*refusal](err); !ok || again || !slices.Contains(stale, r.Code) {
			return err
		}
		a.mu.Lock()
		if a.token == token {
			a.token = ""
		}
		a.mu.Unlock()
	}
}

func query(params url.Values) string {
	if len(params) == 0 {
		return ""
	}
	return "?" + params.Encode()
}

// token is what the app shows with each call. It is good for two hours.
func (l *Lark) token(ctx context.Context, a *app) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" && l.clock.Now().Before(a.until) {
		return a.token, nil
	}
	var got struct {
		Token  string `json:"tenant_access_token"`
		Expire int    `json:"expire"`
	}
	began := l.clock.Now()
	err := l.ask(ctx, http.MethodPost, a.Brand.open(), "/open-apis/auth/v3/tenant_access_token/internal", "", map[string]string{"app_id": a.id, "app_secret": a.Secret}, &got, a.Secret)
	if err != nil {
		return "", err
	}
	if got.Token == "" {
		return "", errors.New("lark: no token came")
	}
	a.token, a.until = got.Token, began.Add(time.Duration(got.Expire)*time.Second-early)
	return a.token, nil
}

// ask sends one question to a host. Every answer has a code, which is 0 when it
// was done.
func (l *Lark) ask(ctx context.Context, method, host, path, token string, body, result any, secrets ...string) error {
	name, _, _ := strings.Cut(path, "?")
	fail := func(err error) error { return fmt.Errorf("lark: %s %s: %w", method, name, err) }
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	raw := []byte(nil)
	if body != nil {
		var err error
		if raw, err = encode(body); err != nil {
			return wire.Never(fail(err))
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, l.at(host)+path, bytes.NewReader(raw))
	if err != nil {
		return wire.Never(fail(errors.New("the address is not valid")))
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, answer, err := wire.Ask(l.http, req, maxAnswer, secrets...)
	if err != nil {
		return fail(err)
	}
	var said struct {
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(answer, &said); err != nil || said.Code == nil {
		// Something on the way answered instead.
		if res.StatusCode == http.StatusServiceUnavailable || res.StatusCode == http.StatusTooManyRequests {
			return &refusal{Status: res.StatusCode, Msg: res.Status, After: after(res)}
		}
		return fail(fmt.Errorf("no answer of the API's: %s", res.Status))
	}
	if *said.Code != 0 {
		return &refusal{Status: res.StatusCode, Code: *said.Code, Msg: wire.Hide(said.Msg, secrets...), After: after(res)}
	}
	if err := json.Unmarshal(answer, result); err != nil {
		return fail(errors.New("the answer is not as expected"))
	}
	return nil
}

// after is how many seconds Lark wants to be left alone for.
func after(res *http.Response) time.Duration {
	n, err := strconv.Atoi(res.Header.Get("x-ogw-ratelimit-reset"))
	if err != nil || n < 0 || n > 24*60*60 {
		return 0
	}
	return time.Duration(n) * time.Second
}

// encode is JSON without signs written in another way than they have to be: Lark
// counts how long it is.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

// stands asks how an app stands, and what it is called.
func (l *Lark) stands(ctx context.Context, a *app) (name string, err error) {
	var got struct {
		Bot struct {
			Status int    `json:"activate_status"`
			Name   string `json:"app_name"`
		} `json:"bot"`
	}
	got.Bot.Status = -1
	if err := l.call(ctx, a, http.MethodGet, "/open-apis/bot/v3/info", nil, nil, &got); err != nil {
		return "", trouble(err)
	}
	switch got.Bot.Status {
	case 0, 3: // nobody has installed it yet, or not switched it on after that
		err = &im.Trouble{Problem: im.ProblemUnapproved}
	case 1, 5, 6: // switched off, or the organisation's plan is over
		err = &im.Trouble{Problem: im.ProblemDisabled}
	}
	return got.Bot.Name, err
}
