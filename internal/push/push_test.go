package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/vault"
)

var start = time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)

const words = "The kettle is on."

// told is what arrived at the push service, and what the device read of it.
type told struct {
	notification
	raw    string
	header http.Header
}

// world is a user with two agents and one device that receives notifications, and is itself
// the push service.
type world struct {
	*Service
	t        *testing.T
	pool     *pgxpool.Pool
	clock    *clock.Fake
	ada, bea uuid.UUID
	home     map[uuid.UUID]uuid.UUID
	key      *ecdh.PrivateKey
	auth     []byte
	device   uuid.UUID
	page     presence.Report
	got      []told
	answer   answer
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	w := &world{t: t, pool: testpg.Pool(t), clock: clock.NewFake(start), ada: uuid.New(), bea: uuid.New(), home: map[uuid.UUID]uuid.UUID{}, auth: make([]byte, 16)}
	if _, err := dbq.New(w.pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	user := uuid.New()
	w.exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'user', 'Kim', now())", user)
	for name, id := range map[string]uuid.UUID{"Ada": w.ada, "Bea": w.bea} {
		home := uuid.New()
		w.home[id] = home
		w.exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', $2, now())", id, name)
		w.exec("INSERT INTO conversations (id, created_at) VALUES ($1, now())", home)
		w.exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now()), ($4, $2, $5, now())", uuid.New(), home, user, uuid.New(), id)
		w.exec("INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ($1, $2, '', 'Kim', 'en', now())", id, home)
	}
	w.exec("INSERT INTO web_sessions (token_hash, created_at, proved_at, expires_at) VALUES ('login', $1, $1, $2)", start, start.Add(24*time.Hour))
	log := slog.New(slog.DiscardHandler)
	v, err := vault.Open(filepath.Join(t.TempDir(), "key"), log)
	if err != nil {
		t.Fatal(err)
	}
	pages := presence.New(presence.Options{Pool: w.pool, Clock: w.clock, Log: log, Bell: &bell.Bell{}})
	if w.Service, err = New(t.Context(), Options{Pool: w.pool, Vault: v, Clock: w.clock, Log: log, Bell: &bell.Bell{}, Presence: pages, Origin: "https://letterati.example"}); err != nil {
		t.Fatal(err)
	}
	w.client = w
	w.answer = answer{code: http.StatusCreated}
	if w.key, err = ecdh.P256().GenerateKey(rand.Reader); err != nil {
		t.Fatal(err)
	}
	if w.device, err = w.Subscribe(t.Context(), w.subscription("https://fcm.googleapis.com/fcm/send/abc")); err != nil {
		t.Fatal(err)
	}
	w.says(w.ada)
	w.passes(time.Minute)
	if len(w.got) != 0 {
		t.Fatal("a new device is on")
	}
	w.turn(true)
	return w
}

// answer is what the push service says; with an error, nothing.
type answer struct {
	code       int
	retryAfter string
	err        error
}

func (w *world) subscription(endpoint string) Subscription {
	return Subscription{
		Session: []byte("login"), Name: "Phone", Platform: "Android · Chrome", PublicKey: w.PublicKey(), Endpoint: endpoint,
		P256dh: base64.RawURLEncoding.EncodeToString(w.key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(w.auth),
	}
}

func (w *world) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), q, args...); err != nil {
		w.t.Fatalf("%s: %v", q, err)
	}
}

func (w *world) ref() Ref {
	w.t.Helper()
	all, err := w.Devices(w.t.Context())
	if err != nil || len(all) != 1 {
		w.t.Fatalf("devices %+v %v", all, err)
	}
	return Ref{all[0].ID, all[0].Revision}
}

func (w *world) turn(on bool) {
	w.t.Helper()
	if err := w.Change(w.t.Context(), w.ref(), nil, &on); err != nil {
		w.t.Fatal(err)
	}
}

// says has an agent say something, and returns its event.
func (w *world) says(agent uuid.UUID) (event int64) {
	w.t.Helper()
	err := pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(w.t.Context(), `INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz)
			SELECT $1, 'message', conversation_id, id, jsonb_build_object('text', $2::text), now(), '' FROM members WHERE conversation_id = $3 AND person_id = $4 RETURNING id`,
			uuid.NewString(), words, w.home[agent], agent).Scan(&event); err != nil {
			return err
		}
		w.Queue(w.t.Context(), tx, agent, []int64{event})
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return event
}

// passes lets time go by, and does all that is due meanwhile.
func (w *world) passes(d time.Duration) {
	w.t.Helper()
	for range d / time.Second {
		w.clock.Advance(time.Second)
		w.works()
	}
}

func (w *world) works() {
	w.t.Helper()
	for {
		wait, err := w.next(w.t.Context())
		if err != nil {
			w.t.Fatal(err)
		}
		if wait > 0 {
			return
		}
	}
}

func (w *world) comes() {
	w.page = presence.Report{Page: uuid.Max, Session: "another", Number: w.page.Number + 1, Visible: true, Uses: w.page.Uses + 1}
	w.Presence.Report(w.page)
}

func (w *world) leaves() {
	w.page.Number, w.page.Visible = w.page.Number+1, false
	w.Presence.Report(w.page)
}

// Do is the push service: it takes what the core sends, and the device reads it.
func (w *world) Do(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	one := told{raw: string(w.reads(body)), header: r.Header}
	if err := json.Unmarshal([]byte(one.raw), &one.notification); err != nil {
		w.t.Fatal(err)
	}
	w.got = append(w.got, one)
	if w.answer.err != nil {
		return nil, w.answer.err
	}
	return &http.Response{StatusCode: w.answer.code, Header: http.Header{"Retry-After": {w.answer.retryAfter}}, Body: http.NoBody}, nil
}

// reads opens what was encrypted for the device, as RFC 8291 has it.
func (w *world) reads(body []byte) []byte {
	w.t.Helper()
	salt, sender := body[:16], body[21:21+int(body[20])]
	from, err := ecdh.P256().NewPublicKey(sender)
	if err != nil {
		w.t.Fatal(err)
	}
	secret, err := w.key.ECDH(from)
	if err != nil {
		w.t.Fatal(err)
	}
	derive := func(secret, salt []byte, info string, n int) []byte {
		out, err := hkdf.Key(sha256.New, secret, salt, info, n)
		if err != nil {
			w.t.Fatal(err)
		}
		return out
	}
	shared := derive(secret, w.auth, "WebPush: info\x00"+string(w.key.PublicKey().Bytes())+string(sender), 32)
	block, err := aes.NewCipher(derive(shared, salt, "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		w.t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		w.t.Fatal(err)
	}
	plain, err := gcm.Open(nil, derive(shared, salt, "Content-Encoding: nonce\x00", 12), body[21+len(sender):], nil)
	if err != nil {
		w.t.Fatal(err)
	}
	// What follows the mark of the end is padding.
	return plain[:bytes.LastIndexByte(plain, 2)]
}

func TestABurstIsToldOnce(t *testing.T) {
	w := newWorld(t)
	w.exec("UPDATE members SET read_event_id = (SELECT max(id) FROM events)")
	w.says(w.ada)
	w.passes(5 * time.Second)
	last, other := w.says(w.ada), w.says(w.bea)
	w.passes(4 * time.Second)
	if len(w.got) != 0 {
		t.Fatal("it did not wait")
	}
	w.passes(time.Hour)
	if len(w.got) != 2 {
		t.Fatalf("%d were sent", len(w.got))
	}
	slices.SortFunc(w.got, func(a, b told) int { return strings.Compare(a.Name, b.Name) })
	for i, want := range []notification{{Agent: w.ada.String(), Name: "Ada", Event: last, Unread: 3}, {Agent: w.bea.String(), Name: "Bea", Event: other, Unread: 3}} {
		got := w.got[i]
		if got.notification != want {
			t.Errorf("told %+v and not %+v", got.notification, want)
		}
		if strings.Contains(got.raw, "kettle") {
			t.Errorf("it says what was said: %s", got.raw)
		}
		if topic := got.header.Get("Topic"); len(topic) != 22 {
			t.Errorf("topic %q", topic)
		}
	}
	if w.got[0].header.Get("Topic") == w.got[1].header.Get("Topic") {
		t.Error("one agent takes the place of the other")
	}
	auth := w.got[0].header.Get("Authorization")
	claims, err := base64.RawURLEncoding.DecodeString(strings.Split(auth, ".")[1])
	if err != nil || !strings.Contains(string(claims), `"sub":"https://letterati.example"`) {
		t.Errorf("signed as %s %v", claims, err)
	}
	if auth != w.got[1].header.Get("Authorization") {
		t.Error("each has an authorization of its own")
	}
}

func TestWhoNeedsNoneGetsNone(t *testing.T) {
	for name, then := range map[string]func(w *world){
		"at a page now":         func(w *world) { w.comes() },
		"at a page and gone":    func(w *world) { w.comes(); w.leaves() },
		"reads it elsewhere":    func(w *world) { w.exec("UPDATE members SET read_event_id = (SELECT max(id) FROM events)") },
		"the device is off":     func(w *world) { w.turn(false) },
		"off and on again":      func(w *world) { w.turn(false); w.turn(true) },
		"the device is deleted": func(w *world) { _ = w.Delete(w.t.Context(), w.ref()) },
		"logged out":            func(w *world) { w.exec("DELETE FROM web_sessions") },
		"the login expired":     func(w *world) { w.exec("UPDATE web_sessions SET expires_at = $1", start) },
		"they have parted":      func(w *world) { w.exec("UPDATE agents SET goodbye_at = now(), dormant_since = now()") },
		"a page is on the screen there": func(w *world) {
			w.Presence.Report(presence.Report{Page: uuid.New(), Session: "login", Number: 1, Visible: true})
		},
		"the core stopped while it sent": func(w *world) { w.exec("UPDATE pushes SET state = 'sending'") },
		"the core was away for long":     func(w *world) { w.clock.Advance(lapse) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.says(w.ada)
			w.passes(5 * time.Second)
			then(w)
			w.passes(time.Minute)
			if len(w.got) != 0 {
				t.Errorf("sent %+v", w.got)
			}
		})
	}
}

func TestOnlyWhatWasNotTakenIsSentAgain(t *testing.T) {
	for name, c := range map[string]struct {
		answer answer
		sent   int
		last   Result
	}{
		"no answer": {answer{err: errors.New("the line went dead")}, 1, Unknown},
		"busy":      {answer{code: http.StatusTooManyRequests, retryAfter: "40"}, 3, Busy},
		"broken":    {answer{code: http.StatusBadGateway}, 3, Busy},
		"for long":  {answer{code: http.StatusServiceUnavailable, retryAfter: "7200"}, 1, Busy},
		"refused":   {answer{code: http.StatusForbidden}, 1, Refused},
		"gone":      {answer{code: http.StatusGone}, 1, Gone},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.answer = c.answer
			w.says(w.ada)
			w.passes(12 * time.Second)
			if len(w.got) != 1 {
				t.Fatalf("sent %d times at first", len(w.got))
			}
			w.passes(15 * time.Minute)
			if len(w.got) != c.sent {
				t.Errorf("sent %d times", len(w.got))
			}
			all, err := w.Devices(t.Context())
			if err != nil || len(all) != 1 || all[0].Last != c.last || all[0].Reaches == (c.last == Gone) || all[0].Enabled == (c.last == Gone) {
				t.Errorf("devices %+v %v", all, err)
			}
		})
	}
}

func TestOnlyPushServicesAreAskedFor(t *testing.T) {
	w := newWorld(t)
	for _, address := range []string{
		"", "https://push.example/fcm/send/abc", "http://fcm.googleapis.com/fcm/send/abc", "https://fcm.googleapis.com:8443/fcm/send/abc",
		"https://fcm.googleapis.com.example/fcm/send/abc", "https://kim@fcm.googleapis.com/fcm/send/abc", "https://fcm.googleapis.com/other",
		"https://fcm.googleapis.com/fcm/send/../../other", "https://127.0.0.1/w/", "https://notify.windows.com.example/w/abc",
	} {
		if _, err := w.Subscribe(t.Context(), w.subscription(address)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", address, err)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fd00::1", "fe80::1", "::ffff:10.0.0.1"} {
		if isPublic(netip.MustParseAddr(ip)) {
			t.Errorf("%s is public", ip)
		}
	}
}

// What runs in the background waits until the pages had the time to say that they are open.
func TestNothingGoesBeforePresenceIsKnown(t *testing.T) {
	w := newWorld(t)
	w.says(w.ada)
	w.clock.Advance(after)
	log := slog.New(slog.DiscardHandler)
	w.Presence = presence.New(presence.Options{Pool: w.pool, Clock: w.clock, Log: log, Bell: &bell.Bell{}})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	w.Run(ctx)
	if len(w.got) != 0 {
		t.Errorf("sent %+v", w.got)
	}
}
