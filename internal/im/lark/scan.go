package lark

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

// State is where a scan is.
type State int

const (
	// Waiting means that the code can be scanned.
	Waiting State = iota
	// Expired means that nobody did in time, Declined that they did not agree, and
	// Failed that no account came of it for another reason.
	Expired
	Declined
	Failed
)

const (
	// hold and every are how long a code holds, and how often Lark is asked about
	// it, where it does not say.
	hold  = 10 * time.Minute
	every = 5 * time.Second
	// atMost bounds what it says.
	atMost = time.Hour
	// remembered is how long a page may still ask how a scan ended.
	remembered = 10 * time.Minute
	// tries is how often an account is kept for an agent when the database fails:
	// Lark gives the secret away once.
	tries = 5
)

// wants is what an app is made with: it may send as itself, upload files for that,
// hear what is written to it alone, and read that again, with its files, and it may
// change its own name (rename.go). In groups it may hear what names it and all that people
// say, know what a group and the people in it are called, hear that it was brought in or
// taken out, and leave. It may put reactions on messages, and hears of those that people
// put there, for which it has what it reads messages with. Nothing of what Lark gives such
// an app otherwise.
//
// To hear all that is said is one of the permissions that an organisation may want to
// review. To hear what names the app is asked for besides, so that it has at least that
// where the other is not given. An app that was made before has none of those for groups,
// and all here does without them.
//
// Lark's documents also name im:resource:upload for uploading, which allows less.
// But no app can be given it: it is not among the permissions one can choose from,
// and the page on which the user agrees leaves out, without a word, what it does
// not know.
var wants = map[string]any{
	"preset": false,
	"scopes": map[string]any{"tenant": []string{"im:message:send_as_bot", "im:resource", "im:message.p2p_msg:readonly", "im:message:readonly", "application:application:patch",
		"im:message.group_at_msg:readonly", hearsAll, "im:chat:readonly", "im:chat.members:write_only", "im:message.reactions:write_only"}},
	"events": map[string]any{"items": map[string]any{"tenant": []string{received, broughtIn, takenOut, disbanded, reactionPut, reactionGone}}},
}

// Scan is one attempt to give an agent an account: a code that the user scans
// with Lark, where an app is made for them once they agree.
type Scan struct {
	// URL is what the code says. It may be opened on a phone just as well.
	URL     string
	Expires time.Time
	State   State
}

type attempt struct {
	Scan
	agent  uuid.UUID
	device string
	name   string
	brand  brand
	every  time.Duration
	ended  time.Time
}

// Accounts is what is needed of im.Service.
type Accounts interface {
	Called(ctx context.Context, agent uuid.UUID) (name, language string, err error)
	Connect(ctx context.Context, agent uuid.UUID, b im.Bot, peer *im.Person) error
	Changed()
}

// Scans are those under way, one for an agent. They are only in memory: after a
// restart of the core another has to be begun.
type Scans struct {
	lark  *Lark
	im    Accounts
	log   *slog.Logger
	begun chan *attempt

	mu sync.Mutex
	of map[uuid.UUID]*attempt
}

// NewScans returns scans whose outcome goes to accounts.
func NewScans(l *Lark, accounts Accounts, log *slog.Logger) *Scans {
	return &Scans{lark: l, im: accounts, log: log, begun: make(chan *attempt), of: map[uuid.UUID]*attempt{}}
}

// Run follows the scans until ctx ends.
func (s *Scans) Run(ctx context.Context) {
	var running sync.WaitGroup
	defer running.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case a := <-s.begun:
			running.Go(func() { s.follow(ctx, a) })
		}
	}
}

// Of is an agent's scan; false when there is none.
func (s *Scans) Of(agent uuid.UUID) (Scan, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.of[agent]
	if a == nil || a.State != Waiting && s.lark.clock.Now().Sub(a.ended) >= remembered {
		return Scan{}, false
	}
	return a.Scan, true
}

// Begin begins a scan for an agent, unless one is waiting already. im.ErrNone
// when it cannot have an account.
func (s *Scans) Begin(ctx context.Context, agent uuid.UUID) error {
	name, language, err := s.im.Called(ctx, agent)
	if err != nil {
		return err
	}
	if now, ok := s.Of(agent); ok && now.State == Waiting {
		return nil
	}
	a := &attempt{agent: agent, name: name, brand: feishu}
	if err := s.lark.begin(ctx, a, language); err != nil {
		return err
	}
	s.mu.Lock()
	if other := s.of[agent]; other != nil && other.State == Waiting {
		// Somebody pressed the button twice. Nobody will scan this one.
		s.mu.Unlock()
		return nil
	}
	s.of[agent] = a
	s.mu.Unlock()
	select {
	case s.begun <- a:
	case <-ctx.Done():
		s.end(a, Failed)
		return ctx.Err()
	}
	s.im.Changed()
	return nil
}

func (s *Scans) end(a *attempt, state State) {
	s.mu.Lock()
	a.State, a.ended = state, s.lark.clock.Now()
	s.mu.Unlock()
	s.im.Changed()
}

// follow asks Lark what became of a scan until it is over.
func (s *Scans) follow(ctx context.Context, a *attempt) {
	log := s.log.With("platform", Platform, "agent", a.agent)
	for wait := a.every; ; {
		left := a.Expires.Sub(s.lark.clock.Now())
		if left <= 0 {
			s.end(a, Expired)
			return
		}
		if clock.Sleep(ctx, s.lark.clock, min(wait, left)) != nil {
			return
		}
		wait = a.every
		got, err := s.lark.poll(ctx, a)
		if err != nil {
			// It may be there again before the code runs out.
			log.Warn("a scan could not be asked about", "err", err)
			continue
		}
		if got.User.Brand == larks && a.brand != larks {
			// They have their account at the other host, and only that one gives them
			// the app.
			a.brand, wait = larks, 0
			continue
		}
		if got.App != "" && got.Secret != "" {
			s.keep(ctx, log, a, got)
			return
		}
		switch got.Error {
		case "slow_down":
			a.every += every
			wait = a.every
		case "access_denied":
			s.end(a, Declined)
			return
		case "expired_token":
			s.end(a, Expired)
			return
		case "authorization_pending", "":
		default:
			log.Warn("a scan failed", "said", wire.Hide(got.Error, a.device))
			s.end(a, Failed)
			return
		}
	}
}

// keep gives the agent the account that was made.
func (s *Scans) keep(ctx context.Context, log *slog.Logger, a *attempt, got polled) {
	if got.User.ID == "" {
		// Nobody could ever talk with it.
		log.Warn("a scan did not say whose it was")
		s.end(a, Failed)
		return
	}
	with := credential{Secret: got.Secret, Brand: a.brand, User: got.User.ID}
	raw, err := json.Marshal(with) //nolint:gosec // im.Service seals it
	if err != nil {
		s.end(a, Failed)
		return
	}
	bot := im.Bot{Platform: Platform, Account: got.App, Name: a.name, Credential: raw}
	// The user may have called it something else while they agreed. Whatever is in
	// the way of asking shows once it is to receive.
	if name, _ := s.lark.stands(ctx, &app{id: got.App, credential: with}); name != "" {
		bot.Name = name
	}
	for n := range tries {
		err = s.im.Connect(ctx, a.agent, bot, &im.Person{ID: got.User.ID})
		_, taken := errors.AsType[*im.TakenError](err)
		if err == nil || taken || errors.Is(err, im.ErrNone) || clock.Sleep(ctx, s.lark.clock, time.Second<<n) != nil {
			break
		}
	}
	if err != nil {
		log.Error("an account that was made could not be connected", "err", err)
		s.end(a, Failed)
		return
	}
	s.mu.Lock()
	delete(s.of, a.agent)
	s.mu.Unlock()
	s.im.Changed()
}

const registration = "/oauth/v1/app/registration"

// begin asks for a code. Which of the two hosts somebody belongs to shows only
// when they have scanned it; every code begins at the first.
func (l *Lark) begin(ctx context.Context, a *attempt, language string) error {
	var got struct {
		Device string `json:"device_code"`
		URL    string `json:"verification_uri_complete"`
		Every  int    `json:"interval"`
		Hold   int    `json:"expire_in"`
		Error  string `json:"error"`
	}
	began := l.clock.Now()
	err := l.register(ctx, a.brand, url.Values{
		"action": {"begin"}, "archetype": {"PersonalAgent"}, "auth_method": {"client_secret"}, "request_user_info": {"open_id"},
	}, &got)
	if err != nil {
		return err
	}
	at, err := url.Parse(got.URL)
	if err != nil || got.Device == "" || at.Host == "" || at.Scheme != "https" && l.api == "" {
		return fmt.Errorf("lark: no code to scan came: %s", wire.Hide(cmp.Or(got.Error, "the answer is not as expected"), got.Device))
	}
	addons, err := packed(wants)
	if err != nil {
		return err
	}
	desc := "An agent in Letterati"
	if language == "zh-Hans" {
		desc = "Letterati 里的 Agent"
	}
	q := at.Query()
	for k, v := range map[string]string{
		"from": "sdk", "tp": "sdk", "source": "letterati", "name": a.name, "desc": desc, "addons": addons, "createOnly": "true",
	} {
		q.Set(k, v)
	}
	at.RawQuery = q.Encode()
	a.URL, a.device = at.String(), got.Device
	a.every, a.Expires = seconds(got.Every, every), began.Add(seconds(got.Hold, hold))
	return nil
}

// seconds is what Lark says, or else what is usual.
func seconds(n int, usual time.Duration) time.Duration {
	if n <= 0 {
		return usual
	}
	return min(time.Duration(n)*time.Second, atMost)
}

// packed is JSON as Lark takes it in an address.
func packed(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := z.Write(raw); err != nil {
		return "", err
	}
	if err := z.Close(); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b.Bytes()), nil
}

// polled is what became of a scan so far.
type polled struct {
	App    string `json:"client_id"`
	Secret string `json:"client_secret"`
	User   struct {
		ID    string `json:"open_id"`
		Brand brand  `json:"tenant_brand"`
	} `json:"user_info"`
	Error string `json:"error"`
}

func (l *Lark) poll(ctx context.Context, a *attempt) (got polled, err error) {
	err = l.register(ctx, a.brand, url.Values{"action": {"poll"}, "device_code": {a.device}}, &got, a.device)
	return got, err
}

// register asks the host where people log in. It says what is wrong in the
// answer, whatever its status.
func (l *Lark) register(ctx context.Context, b brand, form url.Values, result any, secrets ...string) error {
	fail := func(err error) error { return fmt.Errorf("lark: %s: %w", form.Get("action"), err) }
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.at(b.accounts())+registration, strings.NewReader(form.Encode()))
	if err != nil {
		return fail(errors.New("the address is not valid"))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := wire.Ask(l.http, req, maxAnswer, secrets...)
	if err != nil {
		return fail(err)
	}
	if err := json.Unmarshal(res.Body, result); err != nil {
		return fail(fmt.Errorf("no answer as expected: %s", res.Status))
	}
	return nil
}
