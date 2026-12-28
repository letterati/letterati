package wake_test

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/vault"
)

// device is one of the user's that receives notifications.
func (w *world) device() {
	w.t.Helper()
	for _, q := range []string{
		"INSERT INTO web_sessions (token_hash, created_at, proved_at, expires_at) VALUES ('login', now(), now(), 'infinity')",
		"INSERT INTO push_devices (id, session, name, platform, fingerprint, subscription, enabled, created_at) VALUES (gen_random_uuid(), 'login', 'Phone', 'iOS', '', '', true, now())",
	} {
		if _, err := w.pool.Exec(w.t.Context(), q); err != nil {
			w.t.Fatal(err)
		}
	}
}

// What goes to a messaging platform reaches the user there, and a notification of it would
// be a second one.
func TestOnlyWhatStaysOnTheWebIsNotified(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.stop()
	m.notifies = true
	m.run()
	m.undisturbed()
	m.device()
	m.mind("Ada", "home: Good morning.", say("Good morning, Kim."))
	m.mind("Ada", "home: Hello from afar.", say("Hello yourself."))
	m.tells(m.home("Ada").Conversation, "Good morning.")
	m.passed()
	if n := m.count("SELECT count(*) FROM pushes"); n != 1 {
		t.Errorf("%d notifications of what is on the web alone", n)
	}
	asked := m.asked("Ada")
	if got := last(asked[len(asked)-1]); !strings.HasPrefix(got, "Said; Kim can see it. If it stays unread, a notification may remind Kim on a device of theirs") {
		t.Errorf("told %q", got)
	}
	m.connect("Ada", "carrier", &there)
	m.carrier.Write("Ada", incoming("1", "Hello from afar."))
	m.until("it is heard", func() bool { return m.count("SELECT count(*) FROM pending_wakes") == 1 })
	m.passed()
	m.until("it is answered there", func() bool { return sent(m.carrier.Sent("Ada")) == "Hello yourself." })
	if n := m.count("SELECT count(*) FROM pushes"); n != 1 {
		t.Errorf("%d notifications with what went to a platform", n)
	}
}

// What an agent is told of notifications as a context begins is part of what is told of its
// requests later.
func TestAnAgentIsToldOfNotifications(t *testing.T) {
	w := newWorld(t, calls(say("Good morning.")), rests)
	w.stop()
	var err error
	if w.secrets, err = vault.Open(filepath.Join(t.TempDir(), "key"), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	w.notifies = true
	w.run()
	w.device()
	w.write(letter("Ada", "Hello."))
	w.rested()
	if got := all(w.asked[0]); !strings.Contains(got, "a notification may remind Kim on a device of theirs") {
		t.Errorf("does not read of it in %s", got)
	}
	w.retold(w.agent(), w.asked)
}
