package agents_test

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/testpg"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// store has no runner, so nobody reads a letter.
func store(t *testing.T) (*agents.Store, *pgxpool.Pool, *clock.Fake) {
	t.Helper()
	t.Parallel()
	pool := testpg.Pool(t)
	if _, err := dbq.New(pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO providers (id, credential, connected_at) VALUES ('openai', '', now())"); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(start)
	return agents.New(pool, clk, &bell.Bell{}), pool, clk
}

func letter(id uuid.UUID, to, sign string) agents.First {
	return agents.First{Agent: id, Letter: events.Letter{To: to, Text: "Hello.", Sign: sign}, Language: "en"}
}

func list(t *testing.T, s *agents.Store) []agents.Agent {
	t.Helper()
	all, err := s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestALetterThatIsSentTwiceMakesOneAgent(t *testing.T) {
	s, _, _ := store(t)
	ids := []uuid.UUID{uuid.New(), uuid.New()}
	for _, id := range ids {
		var all sync.WaitGroup
		got := make([]error, 8)
		for i := range got {
			all.Go(func() { got[i] = s.Write(t.Context(), letter(id, "Ferney", "")) })
		}
		all.Wait()
		written := 0
		for _, err := range got {
			if err == nil {
				written++
			} else if !errors.Is(err, agents.ErrExists) {
				t.Error(err)
			}
		}
		if written != 1 {
			t.Errorf("written %d times", written)
		}
	}
	if all := list(t, s); len(all) != 2 || all[0].Conversation == all[1].Conversation {
		t.Errorf("agents %+v", all)
	}
	if err := s.Write(t.Context(), letter(uuid.Nil, "Ferney", "")); !errors.Is(err, agents.ErrInvalid) {
		t.Errorf("to nobody: %v", err)
	}
}

func TestOnlyTheLetterThatIsNamedIsRewritten(t *testing.T) {
	s, pool, clk := store(t)
	ctx, first, second := t.Context(), uuid.New(), uuid.New()
	user := func() (id uuid.UUID, name string) {
		t.Helper()
		if err := pool.QueryRow(ctx, "SELECT id, name FROM persons WHERE kind = 'user'").Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		return id, name
	}
	own := &llm.Target{Provider: "openai", Model: "m-1"}
	write := func(f agents.First) {
		t.Helper()
		if err := s.Write(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	fail := func(id uuid.UUID) {
		t.Helper()
		for _, a := range list(t, s) {
			if a.ID == id {
				if again, err := s.Fail(ctx, a.Member, agents.Problem{Kind: llm.KindLimit}, time.Minute, nil); err != nil || again {
					t.Fatal(again, err)
				}
			}
		}
	}

	// The first signature is the user's name, and may be put right.
	write(letter(first, "Ferney", "Wrne"))
	fail(first)
	write(letter(first, "Ferney", "Wren"))
	if _, name := user(); name != "Wren" {
		t.Errorf("the user is %q", name)
	}
	fail(first)
	clk.Advance(time.Minute)
	f := letter(second, "Voltaire", "W.")
	f.Model = own
	write(f)
	if _, name := user(); name != "Wren" {
		t.Errorf("after another letter the user is %q", name)
	}
	all := list(t, s)
	if all[0].UserName != "Wren" || all[1].UserName != "W." || all[0].Model != nil || !reflect.DeepEqual(all[1].Model, own) {
		t.Errorf("agents %+v", all)
	}
	fail(second)

	write(letter(second, "Candide", "W."))
	if now := list(t, s); !reflect.DeepEqual(now[0], all[0]) || now[1].Name != "Candide" || now[1].Problem != nil || now[1].Model != nil {
		t.Errorf("agents %+v", now)
	}
	id, _ := user()
	if err := s.Write(ctx, letter(id, "Me", "")); !errors.Is(err, agents.ErrInvalid) {
		t.Errorf("to the user: %v", err)
	}
	f.Agent, f.Model = uuid.New(), &llm.Target{Provider: "gemini", Model: "m"}
	if e, ok := errors.AsType[*llm.Error](s.Write(ctx, f)); !ok || e.Kind != llm.KindNotConnected {
		t.Errorf("with a model nobody offers: %v", e)
	}
	if len(list(t, s)) != 2 {
		t.Error("it made an agent all the same")
	}

	// Taking one back leaves the other as it is, and the user.
	fail(second)
	if err := s.Withdraw(ctx, second); err != nil {
		t.Fatal(err)
	}
	if now := list(t, s); len(now) != 1 || !reflect.DeepEqual(now[0], all[0]) {
		t.Errorf("agents %+v", now)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM events").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d events, %v", n, err)
	}
	// One that is awake has a problem of its own, and stays.
	if _, err := pool.Exec(ctx, "UPDATE agents SET awake_at = now()"); err != nil {
		t.Fatal(err)
	}
	if err := s.Withdraw(ctx, first); !errors.Is(err, agents.ErrExists) {
		t.Errorf("one that is awake: %v", err)
	}
}

func TestWhatTheUserHasRead(t *testing.T) {
	s, pool, _ := store(t)
	ctx := t.Context()
	for _, name := range []string{"Ferney", "Voltaire"} {
		if err := s.Write(ctx, letter(uuid.New(), name, "")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE agents SET awake_at = now()"); err != nil {
		t.Fatal(err)
	}
	ferney, voltaire := list(t, s)[0], list(t, s)[1]
	speaks := func(a agents.Agent) (id int64) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) (err error) {
			id, _, err = events.Record(ctx, tx, events.New{RequestID: uuid.NewString(), Kind: events.KindMessage, Conversation: a.Conversation, Author: a.Member, Payload: events.Message{Text: "Well."}, At: start})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	unread := func(what string, first, second int) {
		t.Helper()
		if all := list(t, s); all[0].Unread != first || all[1].Unread != second {
			t.Errorf("%s: %d and %d", what, all[0].Unread, all[1].Unread)
		}
	}
	read := func(a agents.Agent, event int64) {
		t.Helper()
		if err := s.MarkRead(ctx, a.Conversation, event); err != nil {
			t.Fatal(err)
		}
	}
	unread("the letters alone", 0, 0)
	one, two, other := speaks(ferney), speaks(ferney), speaks(voltaire)
	unread("before", 2, 1)
	read(ferney, one)
	unread("the first", 1, 1)
	read(ferney, other)
	unread("one from elsewhere", 1, 1)
	read(ferney, two)
	read(ferney, one)
	unread("an older one again", 0, 1)
	if err := s.Say(ctx, agents.Said{Conversation: voltaire.Conversation, ID: uuid.New(), Text: "Go on."}); err != nil {
		t.Fatal(err)
	}
	unread("an answer", 0, 0)
	speaks(voltaire)
	unread("after it", 0, 1)
}
