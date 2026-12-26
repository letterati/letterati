package agents_test

import (
	"cmp"
	"errors"
	"reflect"
	"strings"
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
	for n, id := range ids {
		var all sync.WaitGroup
		got := make([]error, 8)
		for i := range got {
			all.Go(func() { got[i] = s.Write(t.Context(), letter(id, []string{"Ferney", "Voltaire"}[n], "")) })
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
	own := func(id uuid.UUID) (models string) {
		t.Helper()
		if err := pool.QueryRow(ctx, "SELECT COALESCE(string_agg(model, ' ' ORDER BY place), '') FROM model_lists WHERE agent_id = $1", id).Scan(&models); err != nil {
			t.Fatal(err)
		}
		return models
	}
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
	f.Model = &llm.Target{Provider: "openai", Model: "m-1"}
	write(f)
	if _, name := user(); name != "Wren" {
		t.Errorf("after another letter the user is %q", name)
	}
	all := list(t, s)
	if all[0].UserName != "Wren" || all[1].UserName != "W." || own(first) != "" || own(second) != "m-1" {
		t.Errorf("agents %+v", all)
	}
	fail(second)

	write(letter(second, "Candide", "W."))
	if now := list(t, s); !reflect.DeepEqual(now[0], all[0]) || now[1].Name != "Candide" || now[1].Problem != nil || own(second) != "" {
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
	// What it wrote down for itself goes with it, and what that keeps in the storage.
	if _, err := pool.Exec(ctx, `WITH f AS (INSERT INTO files (id, name, state, created_at) VALUES (gen_random_uuid(), 'SKILL.md', 'kept', now()) RETURNING id),
			s AS (INSERT INTO skills VALUES ($1, 'bake-bread', 1, 'x', false, now()))
		INSERT INTO skill_files SELECT $1, 'bake-bread', 1, 'SKILL.md', id, 420, 1 FROM f`, second); err != nil {
		t.Fatal(err)
	}
	if err := s.Withdraw(ctx, second); err != nil {
		t.Fatal(err)
	}
	var left string
	if err := pool.QueryRow(ctx, "SELECT state FROM files").Scan(&left); err != nil || left != "gone" {
		t.Errorf("its file is %s, %v", left, err)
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

// No two agents are called the same, whoever names them, letter case aside.
func TestNamesAndHandlesAreTaken(t *testing.T) {
	s, pool, clk := store(t)
	ctx, ada, bea, old := t.Context(), uuid.New(), uuid.New(), uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	want := func(what string, got, want error) {
		t.Helper()
		if !errors.Is(got, want) || want == nil && got != nil {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	find := func(id uuid.UUID) agents.Agent {
		t.Helper()
		for _, a := range list(t, s) {
			if a.ID == id {
				return a
			}
		}
		t.Fatal("nobody")
		return agents.Agent{}
	}
	handle := func(id uuid.UUID, handle string) error {
		var a agents.Agent
		for _, one := range list(t, s) {
			if one.ID == id {
				a = one
			}
		}
		return s.Change(ctx, id, agents.Self{Name: cmp.Or(a.Name, "Nobody"), About: a.About, UserName: a.UserName}, &handle, a.Version)
	}
	want("Ada", s.Write(ctx, letter(ada, "Ada", "")), nil)
	want("a handle before she has woken", handle(ada, "ada"), agents.ErrNobody)
	want("another Ada", s.Write(ctx, letter(bea, " aDA ", "")), agents.ErrTaken)
	want("Bea", s.Write(ctx, letter(bea, "Bea", "")), nil)
	if _, err := s.Fail(ctx, find(bea).Member, agents.Problem{Kind: llm.KindLimit}, time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	want("Bea anew, as Ada", s.Write(ctx, letter(bea, "ada", "")), agents.ErrTaken)
	want("Bea anew", s.Write(ctx, letter(bea, "Bea", "")), nil)

	// Those the user has parted from count.
	exec("UPDATE agents SET awake_at = $1, dormant_since = CASE WHEN person_id = $2 THEN $1::timestamptz END, goodbye_at = CASE WHEN person_id = $2 THEN $1::timestamptz END", clk.Now(), ada)
	want("Bea as Ada", s.Change(ctx, bea, agents.Self{Name: "ADA"}, nil, 1), agents.ErrTaken)
	want("Bea in capitals", s.Change(ctx, bea, agents.Self{Name: "BEA"}, nil, 1), nil)

	want("a handle", handle(bea, " Xiao-Bei7 "), nil)
	want("the same", handle(bea, "xiao-bei7"), nil)
	if a := find(bea); a.Handle != "xiao-bei7" || a.Version != 2 {
		t.Errorf("Bea is %+v", a)
	}
	want("another's handle", handle(ada, "XIAO-BEI7"), agents.ErrTaken)
	want("another's name", handle(ada, "bea"), agents.ErrTaken)
	want("her own name", handle(ada, "ada"), nil)
	want("a name that is a handle", s.Write(ctx, letter(uuid.New(), "Xiao-Bei7", "")), agents.ErrTaken)
	for _, bad := range []string{"xiao bei", "xiao_bei", "小贝", "é", strings.Repeat("x", 33), "a\nb"} {
		want(bad, handle(bea, bad), agents.ErrInvalid)
	}
	for _, bad := range []string{"new", "User", "all", "letterati", "codex", "claude", "claude-code", "pi"} {
		want(bad, handle(bea, bad), agents.ErrReserved)
	}
	want("nobody", handle(uuid.New(), "nobody"), agents.ErrNobody)

	// Two from before names had to differ stay as they are until one gets another.
	want("a third", s.Write(ctx, letter(old, "Old", "")), nil)
	exec("UPDATE agents SET awake_at = $1 WHERE person_id = $2", clk.Now(), old)
	exec("UPDATE persons SET name = 'BEA' WHERE id = $1", old)
	want("only its words", s.Change(ctx, old, agents.Self{Name: "BEA", About: "Dry wit."}, nil, 1), nil)
	want("another way to write it", s.Change(ctx, old, agents.Self{Name: "Bea", About: "Dry wit."}, nil, 2), agents.ErrTaken)

	// She is told, does not wake, and hears of her programs where she has any.
	exec("DELETE FROM pending_wakes")
	exec("INSERT INTO spaces (id, name, kind, config, private_key, created_at) VALUES ($1, 'Laptop', 'ssh', '{}', '', $2)", old, clk.Now())
	exec("INSERT INTO space_grants (space_id, agent_id, mode, note, main, created_at) VALUES ($1, $2, 'authorized', '', false, $3)", old, bea, clk.Now())
	want("another handle", handle(bea, "beatrix"), nil)
	want("none", handle(bea, ""), nil)
	want("a first one", handle(bea, "bella"), nil)
	want("another name", s.Change(ctx, bea, agents.Self{Name: "Beatrix"}, nil, 2), nil)
	want("no handle", handle(bea, ""), nil)
	want("yet another name", s.Change(ctx, bea, agents.Self{Name: "Trixie"}, nil, 3), nil)
	// Both at once, or neither.
	bad, good := "ada", "bix"
	want("a name with another's handle", s.Change(ctx, bea, agents.Self{Name: "Bix"}, &bad, 4), agents.ErrTaken)
	if a := find(bea); a.Name != "Trixie" || a.Handle != "" || a.Version != 4 {
		t.Errorf("half done: %+v", a)
	}
	want("a name and a handle", s.Change(ctx, bea, agents.Self{Name: "Bix"}, &good, 4), nil)
	want("a handle by one who missed that", s.Change(ctx, bea, agents.Self{Name: "Trixie"}, &bad, 4), agents.ErrMoved)
	want("words by one who does not know the handle", s.Change(ctx, bea, agents.Self{Name: "Bix", About: "Kind."}, nil, 5), nil)
	if a := find(bea); a.Name != "Bix" || a.Handle != "bix" || a.Version != 6 {
		t.Errorf("Bea is %+v", a)
	}
	rows, err := pool.Query(ctx, `SELECT concat_ws('|', e.payload->>'old_handle', e.payload->>'handle', e.payload->>'to', e.payload->>'stale') FROM deliveries d JOIN events e ON e.id = d.event_id
		WHERE e.kind = 'changed' AND d.member_id = $1 AND NOT d.wakes ORDER BY e.id`, find(bea).Member)
	if err != nil {
		t.Fatal(err)
	}
	told, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if got := strings.Join(told, "\n"); err != nil || got != "BEA\nxiao-bei7\nxiao-bei7|beatrix|true\nbeatrix||true\nbella\nBeatrix\nbella||true\nTrixie|true\nbix|Bix|true\n" {
		t.Errorf("Bea is told %q %v", got, err)
	}
	var wakes int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pending_wakes").Scan(&wakes); err != nil || wakes != 0 {
		t.Errorf("%d wakes, %v", wakes, err)
	}
}

// Of many that name an agent so at the same moment, one gets the name.
func TestANameIsTakenOnce(t *testing.T) {
	s, _, _ := store(t)
	var all sync.WaitGroup
	got := make([]error, 8)
	for i := range got {
		all.Go(func() { got[i] = s.Write(t.Context(), letter(uuid.New(), "Ferney", "")) })
	}
	all.Wait()
	written := 0
	for _, err := range got {
		if err == nil {
			written++
		} else if !errors.Is(err, agents.ErrTaken) {
			t.Error(err)
		}
	}
	if written != 1 {
		t.Errorf("written %d times", written)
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

// Only the user pauses an agent, and only one that has woken. What was in
// its way is not there any more, and what fails for it meanwhile is not either.
func TestPausingAnAgent(t *testing.T) {
	s, pool, clk := store(t)
	ctx, id := t.Context(), uuid.New()
	if err := s.Write(ctx, letter(id, "Ferney", "Kim")); err != nil {
		t.Fatal(err)
	}
	for _, who := range []uuid.UUID{id, uuid.New()} {
		if err := errors.Join(s.Pause(ctx, who), s.Resume(ctx, who)); !errors.Is(err, agents.ErrNobody) {
			t.Errorf("before it has woken: %v", err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE agents SET awake_at = $1", clk.Now())
	exec(`UPDATE members SET problem = '{"kind":"limit"}' WHERE person_id = $1`, id)
	exec("UPDATE pending_wakes SET due_at = $1", clk.Now().Add(time.Hour))
	if a := list(t, s)[0]; a.Problem == nil {
		t.Fatalf("it has no problem: %+v", a)
	}
	since := clk.Now()
	if err := s.Pause(ctx, id); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	if err := s.Pause(ctx, id); err != nil {
		t.Errorf("once more: %v", err)
	}
	a := list(t, s)[0]
	if !a.DormantSince.Equal(since) || a.Problem != nil {
		t.Errorf("it is %+v", a)
	}
	none := func(pgx.Tx, agents.Agent) (bool, error) { t.Error("somebody hears of it"); return false, nil }
	if again, err := s.Fail(ctx, a.Member, agents.Problem{Kind: llm.KindLimit}, time.Minute, none); err != nil || !again || list(t, s)[0].Problem != nil {
		t.Errorf("a wake that fails then: %v %v %+v", again, err, list(t, s)[0].Problem)
	}
	count := func(kind string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM events WHERE kind = $1", kind).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for range 2 {
		if err := s.Resume(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if a := list(t, s)[0]; !a.DormantSince.IsZero() || count(events.KindPaused) != 1 || count(events.KindResumed) != 1 {
		t.Errorf("it is %+v, with %d and %d events", a, count(events.KindPaused), count(events.KindResumed))
	}
	// What was in its way does not keep it waiting.
	var due time.Time
	if err := pool.QueryRow(ctx, "SELECT max(due_at) FROM pending_wakes").Scan(&due); err != nil || due.After(clk.Now()) {
		t.Errorf("it wakes at %s, %v", due, err)
	}
}

// A goodbye goes from here or a pause to its end, and back. Anything else that is
// asked meanwhile does nothing.
func TestSayingGoodbye(t *testing.T) {
	s, pool, clk := store(t)
	ctx, id := t.Context(), uuid.New()
	if err := s.Write(ctx, letter(id, "Ferney", "Kim")); err != nil {
		t.Fatal(err)
	}
	for _, who := range []uuid.UUID{id, uuid.New()} {
		for _, err := range []error{s.SayGoodbye(ctx, who, "", ""), s.Meet(ctx, who)} {
			if !errors.Is(err, agents.ErrNobody) {
				t.Errorf("before it has woken: %v", err)
			}
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE agents SET awake_at = $1", clk.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SayGoodbye(ctx, id, strings.Repeat("a", 50_001), ""); !errors.Is(err, agents.ErrInvalid) {
		t.Errorf("too much to say: %v", err)
	}
	do := func(what string, err error, state string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		a, got := list(t, s)[0], "here"
		switch {
		case !a.DormantSince.IsZero() && !a.GoodbyeAt.IsZero():
			got = "parted"
		case !a.DormantSince.IsZero():
			got = "paused"
		case !a.GoodbyeAt.IsZero():
			got = "leaving"
		}
		if got != state {
			t.Fatalf("%s: it is %s, not %s", what, got, state)
		}
	}
	end := func(what string, why agents.Over, over bool, state string) {
		t.Helper()
		done, err := s.EndGoodbye(ctx, id, why)
		do(what, err, state)
		if done != over {
			t.Errorf("%s: over %v", what, done)
		}
	}
	words := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM events WHERE kind = 'message'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	do("met without a goodbye", s.Meet(ctx, id), "here")
	end("a rest without a goodbye", agents.Rested, false, "here")
	do("goodbye", s.SayGoodbye(ctx, id, " Farewell. ", "Asia/Shanghai"), "leaving")
	do("once more", s.SayGoodbye(ctx, id, "And again.", ""), "leaving")
	if n := words(); n != 1 {
		t.Errorf("the user said %d things", n)
	}
	do("paused meanwhile", s.Pause(ctx, id), "leaving")
	do("going on meanwhile", s.Resume(ctx, id), "leaving")
	do("met meanwhile", s.Meet(ctx, id), "leaving")
	clk.Advance(14 * time.Minute)
	end("too early", agents.Late, false, "leaving")
	end("it rests before it has read of it", agents.Rested, false, "leaving")
	clk.Advance(time.Minute)
	end("its time is up", agents.Late, true, "parted")
	end("that is so already", agents.Late, false, "parted")
	do("paused then", s.Pause(ctx, id), "parted")
	do("going on then", s.Resume(ctx, id), "parted")
	do("goodbye then", s.SayGoodbye(ctx, id, "Hello?", ""), "parted")
	do("met", s.Meet(ctx, id), "here")
	do("paused", s.Pause(ctx, id), "paused")
	do("met without a goodbye", s.Meet(ctx, id), "paused")
	end("a pause is none", agents.Late, false, "paused")
	do("goodbye to one that is paused", s.SayGoodbye(ctx, id, "", ""), "parted")
	do("met", s.Meet(ctx, id), "here")
	do("goodbye", s.SayGoodbye(ctx, id, "", ""), "leaving")
	end("no model", agents.Unable, true, "parted")
	if n := words(); n != 1 {
		t.Errorf("the user said %d things", n)
	}
}
