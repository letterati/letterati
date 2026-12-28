package push

import (
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/vault"
)

// Result is what a push service answered. That it took something does not mean that the
// device showed it.
type Result string

const (
	Accepted Result = "accepted"
	// Gone means that there is no such subscription any more.
	Gone Result = "gone"
	// Busy means that it asked to be tried later.
	Busy Result = "busy"
	// Unknown means that no answer came, so that it may have been taken.
	Unknown Result = "unknown"
	Refused Result = "refused"
)

// authFor is how long an authorization is used again. The library signs one for twelve
// hours, and Apple refuses those who come with a new one too often.
const authFor = 10 * time.Hour

const keysName = "keys"

// keys are the pair that everything sent is signed with (VAPID).
type keys struct{ Private, Public string }

type pusher interface {
	Do(r *http.Request) (*http.Response, error)
}

// notification is what the device is told, encrypted for it. web/src/sw.ts reads it. No word
// of what was said is ever in it.
type notification struct {
	Test bool `json:"test,omitempty"`
	// Agent is the id of who wrote, and Handle and Name what it goes by.
	Agent  string `json:"agent,omitempty"`
	Handle string `json:"handle,omitempty"`
	Name   string `json:"name,omitempty"`
	// Event is the last message it is about. Once the user has read that, it can go.
	Event int64 `json:"event,omitempty"`
	// Unread is how much there is to read of all agents.
	Unread int64 `json:"unread"`
}

// secret returns what is kept under a name, or makes it when there is none, it cannot be
// opened any more, or it is older than age. made says that it is a new one. No age means
// that it is good for ever.
func (s *Service) secret(ctx context.Context, name string, age time.Duration, create func() ([]byte, error)) (value []byte, made bool, err error) {
	q, now, as := dbq.New(s.Pool), s.Clock.Now(), "push_secrets/"+name
	row, err := q.PushSecret(ctx, name)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	if err == nil && (age == 0 || now.Before(row.MadeAt.Add(age))) {
		if value, err = s.Vault.Open(as, row.Sealed); err == nil {
			return value, false, nil
		}
		if !errors.Is(err, vault.ErrSealed) {
			return nil, false, err
		}
	}
	if value, err = create(); err != nil {
		return nil, false, err
	}
	return value, true, q.PutPushSecret(ctx, dbq.PutPushSecretParams{Name: name, Sealed: s.Vault.Seal(as, value), Now: now})
}

func (s *Service) loadKeys(ctx context.Context) error {
	value, made, err := s.secret(ctx, keysName, 0, func() ([]byte, error) {
		private, public, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			return nil, err
		}
		return json.Marshal(keys{Private: private, Public: public})
	})
	if err != nil {
		return err
	}
	if made {
		// If there were others before, what was subscribed with those is lost.
		if err := dbq.New(s.Pool).LosePushDevices(ctx); err != nil {
			return err
		}
	}
	return json.Unmarshal(value, &s.keys)
}

// isEndpoint reports whether an address is one that a push service of a browser gives out.
// It comes from a page, and the core sends to it from within the network it is in, so
// nothing else will do.
func isEndpoint(address string) bool {
	u, err := url.Parse(address)
	if err != nil || len(address) > 4096 || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() || u.Fragment != "" || u.RawPath != "" || strings.Contains(u.Path, "..") || len(u.Path) < 2 {
		return false
	}
	switch {
	case u.Host == "fcm.googleapis.com":
		return strings.HasPrefix(u.Path, "/fcm/send/") || strings.HasPrefix(u.Path, "/wp/")
	case u.Host == "updates.push.services.mozilla.com":
		return strings.HasPrefix(u.Path, "/wpush/")
	case u.Host == apple:
		return true
	case strings.HasSuffix(u.Host, ".notify.windows.com"):
		return strings.HasPrefix(u.Path, "/w/")
	}
	return false
}

const apple = "web.push.apple.com"

// encode checks what the browser gave, and returns it as the library takes it.
func (in Subscription) encode() ([]byte, error) {
	public, err := base64.RawURLEncoding.DecodeString(in.P256dh)
	if err != nil || !isEndpoint(in.Endpoint) {
		return nil, ErrInvalid
	}
	if _, err := ecdh.P256().NewPublicKey(public); err != nil {
		return nil, ErrInvalid
	}
	if auth, err := base64.RawURLEncoding.DecodeString(in.Auth); err != nil || len(auth) != 16 {
		return nil, ErrInvalid
	}
	return json.Marshal(webpush.Subscription{Endpoint: in.Endpoint, Keys: webpush.Keys{Auth: in.Auth, P256dh: in.P256dh}})
}

// newClient goes straight to a push service: through no proxy that the environment names,
// after no redirect, and to no address within a network.
func newClient() *http.Client {
	return &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{DialContext: dial, MaxResponseHeaderBytes: 32 << 10, IdleConnTimeout: time.Minute, ForceAttemptHTTP2: true},
	}
}

// dial connects to the very address that it has looked at: looked up again, the name might
// lead to another one.
func dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if !isPublic(ip) {
			continue
		}
		if conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port)); err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("the push service cannot be reached")
}

// within are the networks that are not public though netip does not say so: "this" one,
// that of carriers, and those that are kept for later.
var within = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("240.0.0.0/4")}

func isPublic(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range within {
		if p.Contains(ip) {
			return false
		}
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate()
}

// Do sends what the library has made ready, with the authorization that was used before for
// the same push service: the library signs a new one every time. It is its HTTPClient.
func (s *Service) Do(r *http.Request) (*http.Response, error) {
	if !isEndpoint(r.URL.String()) {
		return nil, ErrInvalid
	}
	// It is for this service, signed with these keys, and says who sends.
	sum := sha256.Sum256([]byte(r.URL.Host + "\x00" + s.keys.Public + "\x00" + s.Origin))
	s.signing.Lock()
	auth, _, err := s.secret(r.Context(), "auth/"+base64.RawURLEncoding.EncodeToString(sum[:]), authFor, func() ([]byte, error) {
		return []byte(r.Header.Get("Authorization")), nil
	})
	s.signing.Unlock()
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", string(auth))
	return s.client.Do(r)
}

// send has a device show something, and returns what the push service answered and, when it
// is busy, how long it asks to be left alone. What went wrong is not logged: an error may
// name the address of the device.
func (s *Service) send(ctx context.Context, d dbq.PushDevice, n notification, ttl time.Duration) (Result, time.Duration) {
	plain, err := s.Vault.Open(sealedAs(d.ID), d.Subscription)
	if err != nil {
		return Gone, 0 // sealed with a key that is lost
	}
	var to webpush.Subscription
	if json.Unmarshal(plain, &to) != nil || !isEndpoint(to.Endpoint) {
		return Refused, 0
	}
	payload, err := json.Marshal(n)
	if err != nil {
		return Refused, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := webpush.SendNotificationWithContext(ctx, payload, &to, &webpush.Options{
		Subscriber: s.subject(), VAPIDPublicKey: s.keys.Public, VAPIDPrivateKey: s.keys.Private,
		HTTPClient: s, TTL: max(0, int(ttl/time.Second)), Topic: n.topic(),
	})
	if err != nil {
		return Unknown, 0
	}
	defer func() { _ = res.Body.Close() }()
	switch code := res.StatusCode; {
	case code >= 200 && code < 300:
		return Accepted, 0
	// At Apple a 404 may also be about the path.
	case code == http.StatusGone, code == http.StatusNotFound && !strings.HasPrefix(to.Endpoint, "https://"+apple+"/"):
		return Gone, 0
	case code == http.StatusTooManyRequests, code >= 500:
		after := res.Header.Get("Retry-After")
		if seconds, err := strconv.ParseUint(after, 10, 31); err == nil {
			return Busy, time.Duration(seconds) * time.Second //nolint:gosec // in 31 bits
		}
		if at, err := http.ParseTime(after); err == nil {
			return Busy, at.Sub(s.Clock.Now())
		}
		return Busy, 0
	}
	return Refused, 0
}

// subject says who sends, by which a push service can find whoever runs this. It has to be
// an address with HTTPS; at localhost, where there may be none, nobody asks for it.
func (s *Service) subject() string {
	if rest, ok := strings.CutPrefix(s.Origin, "http://"); ok {
		return "https://" + rest
	}
	return s.Origin
}

// topic is what a push service goes by to keep only the latest for a device that it does
// not reach now. It takes at most 32 characters of base64url.
func (n notification) topic() string {
	if n.Test {
		return "test"
	}
	id := uuid.MustParse(n.Agent)
	return base64.RawURLEncoding.EncodeToString(id[:])
}
