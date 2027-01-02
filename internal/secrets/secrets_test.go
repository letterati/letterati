package secrets_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/secrets"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
)

// value is what the user enters in the tests, and is to be found nowhere afterwards.
const value = "correct-horse-battery"

// desk is an agent with a Space, and what the user is asked for there.
type desk struct {
	*spacetest.Fixture
	t     *testing.T
	agent agents.Agent
	*secrets.Service
	log *logged
	// stop ends Run.
	stop func()
}

// logged is all that was logged.
type logged struct {
	mu sync.Mutex
	b  bytes.Buffer
	to io.Writer
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b.Write(p)
	return l.to.Write(p)
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	t.Parallel()
	d := &desk{Fixture: spacetest.New(t), t: t, log: &logged{to: t.Output()}}
	d.Log = d.log
	d.Core(0) // one that logs there
	if _, err := dbq.New(d.Pool).EnsureInstallation(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	store, id := agents.New(d.Pool, clock.Real{}, d.Bell), uuid.New()
	if err := store.Write(t.Context(), agents.First{Agent: id, Letter: events.Letter{To: "Ada", Text: "Hello."}, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	all, err := store.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.ID == id {
			d.agent = a
		}
	}
	d.Agent = id
	d.Connect()
	d.serve()
	return d
}

// serve starts a service as a core does.
func (d *desk) serve() {
	d.Service = secrets.New(secrets.Options{Pool: d.Pool, Clock: clock.Real{}, Log: slog.New(slog.NewTextHandler(d.log, nil)), Bell: d.Bell, Spaces: d.Manager})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s := d.Service
	go func() {
		s.Run(ctx)
		close(done)
	}()
	d.stop = sync.OnceFunc(func() {
		cancel()
		<-done
	})
	d.t.Cleanup(d.stop)
}

func (d *desk) asks(a secrets.Asked) uuid.UUID {
	d.t.Helper()
	if wrong := a.Clean(); wrong != "" {
		d.t.Fatal(wrong)
	}
	var id uuid.UUID
	err := pgx.BeginFunc(d.t.Context(), d.Pool, func(tx pgx.Tx) (err error) {
		id, _, _, err = secrets.Ask(d.t.Context(), tx, secrets.Asking{Conversation: d.agent.Conversation, Member: d.agent.Member, Space: d.ID, SpaceName: "Test", Asked: a}, time.Now())
		return err
	})
	if err != nil {
		d.t.Fatal(err)
	}
	return id
}

// enters is the user doing so; it returns the request once nothing is on its way any more.
func (d *desk) enters(id uuid.UUID, replace bool, values ...string) secrets.Request {
	d.t.Helper()
	in := make([][]byte, len(values))
	for i, v := range values {
		in[i] = []byte(v)
	}
	if _, err := d.Provide(d.t.Context(), id, in, replace); err != nil {
		d.t.Fatal(err)
	}
	return d.rests(id)
}

func (d *desk) rests(id uuid.UUID) secrets.Request {
	d.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r, err := d.Service.Get(d.t.Context(), id)
		if err != nil {
			d.t.Fatal(err)
		}
		if r.State != secrets.Sending && r.State != secrets.Running {
			return r
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("it is %s", r.State)
		}
	}
}

// told is what the agent was told of one, in the order of it, each with the wake that it is for.
func (d *desk) told(id uuid.UUID) []events.SecretSettled {
	d.t.Helper()
	rows, err := d.Pool.Query(d.t.Context(), "SELECT e.payload FROM events e JOIN deliveries d ON d.event_id = e.id WHERE e.kind = $1 AND e.payload->>'request' = $2 ORDER BY e.id", events.KindSecretSettled, id.String())
	if err != nil {
		d.t.Fatal(err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	if err != nil {
		d.t.Fatal(err)
	}
	out := make([]events.SecretSettled, len(found))
	for i, raw := range found {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			d.t.Fatal(err)
		}
	}
	return out
}

func (d *desk) on(script string) string {
	d.t.Helper()
	return d.Machine.Root("cd " + d.Machine.Home + " && " + script)
}

// nowhere checks that what the user entered is in no table and in no log.
func (d *desk) nowhere(what string) {
	d.t.Helper()
	rows, err := d.Pool.Query(d.t.Context(), "SELECT format('%I.%I', schemaname, tablename) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')")
	if err != nil {
		d.t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) < 20 {
		d.t.Fatalf("%d tables: %v", len(tables), err)
	}
	for _, table := range tables {
		var n int
		sql := fmt.Sprintf("SELECT count(*) FROM %s AS t WHERE strpos(t::text, $1) > 0 OR strpos(t::text, $2) > 0", table)
		if err := d.Pool.QueryRow(d.t.Context(), sql, what, hex.EncodeToString([]byte(what))).Scan(&n); err != nil || n > 0 {
			d.t.Errorf("%d rows of %s have it: %v", n, table, err)
		}
	}
	d.log.mu.Lock()
	defer d.log.mu.Unlock()
	if strings.Contains(d.log.b.String(), what) {
		d.t.Error("it is in the log")
	}
}

func TestIntoFiles(t *testing.T) {
	d := newDesk(t)
	d.on("mkdir keys && echo old > keys/there && chown -R --reference=. keys")
	id := d.asks(secrets.Asked{Secrets: []secrets.Wanted{{Name: "Token", Path: "~/new/token"}, {Name: "Key", Path: "~/keys/there"}}})
	// The file came to be there after the agent had asked, so the user decides, and until then
	// none is written.
	r := d.enters(id, false, " "+value+"\n", "one\ntwo "+value+"\n")
	if r.State != secrets.Open || r.Problem == nil || r.Problem.Kind != secrets.FileThere || !slices.Equal(r.Problem.Of, []int{1}) {
		t.Fatalf("it is %s, %+v", r.State, r.Problem)
	}
	if got := d.on("cat keys/there; ls new 2>/dev/null || true"); got != "old" {
		t.Errorf("there is %q", got)
	}
	if got := d.told(id); len(got) != 0 {
		t.Errorf("told %+v", got)
	}
	// What came to be there only after the user was told is not what they agreed to.
	d.on("mkdir new && echo other > new/token && chown -R --reference=. new")
	r = d.enters(id, true, value, value)
	if r.State != secrets.Open || r.Problem == nil || r.Problem.Kind != secrets.FileThere || !slices.Equal(r.Problem.Of, []int{0, 1}) {
		t.Fatalf("it is %s, %+v", r.State, r.Problem)
	}
	if got := d.on("cat new/token keys/there"); got != "other\nold" {
		t.Errorf("there is %q", got)
	}
	if r = d.enters(id, true, " "+value+"\n", "one\ntwo "+value+"\n"); r.State != secrets.Done {
		t.Fatalf("it is %s, %+v", r.State, r.Problem)
	}
	if got := d.on("stat -c %a%U new/token keys/there; od -An -c new/token | tail -c 4; cat keys/there"); got != fmt.Sprintf("600%[1]s\n600%[1]s\n  y\none\ntwo %[2]s", d.Machine.User, value) {
		t.Errorf("there is %q", got)
	}
	got := d.told(id)
	if len(got) != 1 || got[0].State != events.SecretWritten || strings.Join(got[0].Files, " ") != "Test:~/new/token Test:~/keys/there" {
		t.Errorf("told %+v", got)
	}
	if _, err := d.Provide(t.Context(), id, [][]byte{[]byte("x"), []byte("x")}, true); !errors.Is(err, secrets.ErrOver) {
		t.Errorf("entered again: %v", err)
	}
	d.nowhere(value)

	// Where the agent does not work any more, nothing of the user's goes.
	id = d.asks(secrets.Asked{Secrets: []secrets.Wanted{{Name: "Token", Path: "~/late"}}})
	if err := d.Revoke(t.Context(), d.ID, d.agent.ID); err != nil {
		t.Fatal(err)
	}
	if r = d.enters(id, false, value); r.State != secrets.Open || r.Problem == nil || r.Problem.Kind != secrets.NoSpace {
		t.Errorf("it is %s, %+v", r.State, r.Problem)
	}
	if got := d.on("ls late 2>/dev/null || true"); got != "" {
		t.Errorf("there is %s", got)
	}
	// Nor is the user asked again where nobody is any more.
	if _, err := d.Pool.Exec(t.Context(), "UPDATE conversations SET archived_at = now() WHERE id = $1", d.agent.Conversation); err != nil {
		t.Fatal(err)
	}
	if r = d.enters(id, false, value); r.State != secrets.Withdrawn {
		t.Errorf("it is %s, %+v", r.State, r.Problem)
	}
}

func TestToACommand(t *testing.T) {
	d := newDesk(t)
	// It prints what it got, as a careless one does.
	id := d.asks(secrets.Asked{Secrets: []secrets.Wanted{{Name: "Passphrase"}}, Command: `read -r got; echo "got $got"; [ "$got" = ` + value[:7] + `"-horse-battery" ] || { echo wrong >&2; exit 2; }`})
	r := d.enters(id, false, "mistyped-words")
	if r.State != secrets.Open || r.Problem == nil || r.Problem.Kind != secrets.Failed || r.Problem.ExitCode != 2 || r.Problem.Output != "got ••••\nwrong" {
		t.Fatalf("it is %s, %+v", r.State, r.Problem)
	}
	if got := d.told(id); len(got) != 0 {
		t.Errorf("told %+v", got)
	}
	if r = d.enters(id, false, value); r.State != secrets.Done {
		t.Fatalf("it is %s, %+v", r.State, r.Problem)
	}
	if got := d.told(id); len(got) != 1 || got[0].State != events.SecretTaken || !got[0].Ran || got[0].Output != "got ••••" {
		t.Errorf("told %+v", got)
	}
	d.nowhere(value)
	d.nowhere("mistyped-words")
	// It did print the secret, so the agent does not find the command among its own.
	if all, err := d.Manager.As(d.agent.ID).Processes(t.Context(), d.ID); err != nil || len(all) != 0 {
		t.Errorf("it finds %+v: %v", all, err)
	}
}

// A core that is killed has nothing of what the user entered, so what had not arrived is asked
// for again, and a command that has it is waited for and never run a second time.
func TestAKilledCore(t *testing.T) {
	d := newDesk(t)
	id := d.asks(secrets.Asked{Secrets: []secrets.Wanted{{Name: "Passphrase"}}, Command: `cat > /dev/null; echo ran >> runs; until [ -e go ]; do sleep 0.02; done; echo went`})
	r, err := d.Provide(t.Context(), id, [][]byte{[]byte(value)}, false)
	if err != nil || r.State != secrets.Running {
		t.Fatalf("it is %s: %v", r.State, err)
	}
	half := d.asks(secrets.Asked{Secrets: []secrets.Wanted{{Name: "Token", Path: "~/token"}}})
	// This one waits for what it will never get, and that one goes on until somebody stops it.
	given := d.asks(secrets.Asked{Secrets: []secrets.Wanted{{Name: "Passphrase"}}, Command: `echo began >> given; cat > /dev/null; exec sleep 611`})
	endless := d.asks(secrets.Asked{Secrets: []secrets.Wanted{{Name: "Passphrase"}}, Command: `cat > /dev/null; exec sleep 613`})
	if r, err := d.Provide(t.Context(), endless, [][]byte{[]byte(value)}, false); err != nil || r.State != secrets.Running {
		t.Fatalf("it is %s: %v", r.State, err)
	}
	d.stop()
	started := space.Command{ID: space.Unlisted + given.String() + "-1", Command: `echo began >> given; cat > /dev/null; exec sleep 611`, KeepInput: true}
	if _, err := d.Manager.As(d.agent.ID).Start(t.Context(), d.ID, started); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool.Exec(t.Context(), "UPDATE secret_requests SET state = 'sending', tries = 1 WHERE id = ANY ($1)", []uuid.UUID{half, given}); err != nil {
		t.Fatal(err)
	}
	d.Core(0)
	d.serve() // before the machine is there again
	if err := d.Decline(t.Context(), endless); err != nil {
		t.Fatal(err)
	}
	d.Await(space.StateConnected)
	if r := d.rests(given); r.State != secrets.Open || r.Problem == nil || r.Problem.Kind != secrets.Interrupted {
		t.Errorf("it is %s, %+v", r.State, r.Problem)
	}
	if got := d.on("cat given; until ! pgrep -f '^(cat|sleep 61[13])$' > /dev/null; do sleep 0.05; done"); got != "began" {
		t.Errorf("it began, and began again: %s", got)
	}
	if r := d.rests(half); r.State != secrets.Open || r.Problem == nil || r.Problem.Kind != secrets.Interrupted {
		t.Errorf("it is %s, %+v", r.State, r.Problem)
	}
	d.on("touch go")
	if r := d.rests(id); r.State != secrets.Done {
		t.Errorf("it is %s, %+v", r.State, r.Problem)
	}
	// It might have printed the secret, which nobody can look for any more.
	if got := d.told(id); len(got) != 1 || got[0].Output != "" || !got[0].Hidden {
		t.Errorf("told %+v", got)
	}
	if got := d.on("cat runs; grep -rl " + value + " .letterati || true"); got != "ran" {
		t.Errorf("it ran, and the daemon kept it: %s", got)
	}

	// Declined while it runs, the command ends.
	id = d.asks(secrets.Asked{Secrets: []secrets.Wanted{{Name: "Passphrase"}}, Command: "cat > /dev/null; exec sleep 612"})
	if r, err := d.Provide(t.Context(), id, [][]byte{[]byte(value)}, false); err != nil || r.State != secrets.Running {
		t.Fatalf("it is %s: %v", r.State, err)
	}
	if err := d.Decline(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if got := d.told(id); len(got) != 1 || got[0].State != events.SecretDeclined {
		t.Errorf("told %+v", got)
	}
	if got := d.on("pgrep -fc '^sleep 612' || true"); got != "0" {
		t.Errorf("%s still run", got)
	}
}
