package db_test

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3/lock"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/testpg"
)

func TestMigrateTwiceAndDown(t *testing.T) {
	pool := testpg.EmptyPool(t)
	log := slog.New(slog.DiscardHandler)
	var reached []int64
	for range 2 {
		at, err := db.Migrate(t.Context(), pool, log)
		if err != nil {
			t.Fatal(err)
		}
		reached = append(reached, at)
	}
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	files := m.ListSources()
	if last := files[len(files)-1].Version; !slices.Equal(reached, []int64{last, last}) {
		t.Errorf("the database is at %v, and the last migration is %d", reached, last)
	}
	if _, err := m.DownTo(t.Context(), 0); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
}

// Every connection is read-only here, so that it fails otherwise if anything at
// all is written.
func TestANewerDatabaseIsLeftAlone(t *testing.T) {
	pool, ctx := testpg.Pool(t), t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO goose_db_version (version_id, is_applied) SELECT max(version_id) + 1, true FROM goose_db_version`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET default_transaction_read_only = on', current_database()); END $$`); err != nil {
		t.Fatal(err)
	}
	pool.Reset()
	if _, err := db.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err == nil || !strings.HasPrefix(err.Error(), "a newer version of Letterati has upgraded this database") {
		t.Errorf("an older core says: %v", err)
	}
}

// The test holds the lock that a core has while it migrates.
func TestTwoCoresDoNotMigrateAtOnce(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	other, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	if _, err := other.Exec(ctx, "SELECT pg_advisory_lock($1)", lock.DefaultLockID); err != nil {
		t.Fatal(err)
	}
	// Several times as long as all the migrations take.
	waits, giveUp := context.WithTimeout(ctx, 3*time.Second)
	defer giveUp()
	if at, err := db.Migrate(waits, pool, slog.New(slog.DiscardHandler)); err == nil {
		t.Errorf("migrated to %d while another core did", at)
	}
	// goose makes the table it counts in without the lock, and two may do that.
	var tables int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version'").Scan(&tables); err != nil || tables != 0 {
		t.Errorf("it made %d tables, %v", tables, err)
	}
	if _, err := other.Exec(ctx, "SELECT pg_advisory_unlock($1)", lock.DefaultLockID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Errorf("once the other one is done: %v", err)
	}
}

func TestInstallationIsMadeOnce(t *testing.T) {
	q := dbq.New(testpg.Pool(t))
	start := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	first, err := q.EnsureInstallation(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	again, err := q.EnsureInstallation(t.Context(), start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if again.InstallID != first.InstallID || !again.CreatedAt.Equal(start) {
		t.Errorf("second start changed the installation: %+v then %+v", first, again)
	}
}

// What was said before the core kept count of what is read is not news.
func TestAnAgentFromBeforeThereWereSeveral(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	const user, agent, room, wrote, member = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000003", "00000000-0000-0000-0000-000000000004", "00000000-0000-0000-0000-000000000005"
	for _, q := range []string{
		"INSERT INTO persons VALUES ('" + user + "', 'user', 'Kim', now()), ('" + agent + "', 'agent', 'Ferney', now())",
		"INSERT INTO conversations VALUES ('" + room + "', now())",
		"INSERT INTO members VALUES ('" + wrote + "', '" + room + "', '" + user + "', now()), ('" + member + "', '" + room + "', '" + agent + "', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ('" + agent + "', '" + room + "', '', 'Kim', 'en', now())",
		`INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES
			('1', 'letter', '` + room + "', '" + wrote + `', '{"to":"Ferney"}', now(), ''),
			('2', 'message', '` + room + "', '" + member + `', '{"text":"Hello."}', now(), '')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	list, err := dbq.New(pool).ListAgents(ctx)
	if err != nil || len(list) != 1 || list[0].Unread != 0 || list[0].Person.Name != "Ferney" {
		t.Errorf("agents %+v %v", list, err)
	}
	var read int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM members WHERE read_event_id = 2 AND id = $1", wrote).Scan(&read); err != nil || read != 1 {
		t.Errorf("the user has read %d, %v", read, err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(read_event_id) FROM members").Scan(&read); err != nil || read != 1 {
		t.Errorf("%d have read something, %v", read, err)
	}
	if _, err := m.DownTo(ctx, 5); err != nil {
		t.Errorf("and back: %v", err)
	}
}

// Contexts from before there was a list go on without one.
func TestAContextFromBeforeThereWasMemory(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 6); err != nil {
		t.Fatal(err)
	}
	const agent, room, member, thinks = "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000005", "00000000-0000-0000-0000-000000000006"
	exec := func(queries ...string) {
		t.Helper()
		for _, q := range queries {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec("INSERT INTO persons VALUES ('"+agent+"', 'agent', 'Ferney', now())",
		"INSERT INTO conversations VALUES ('"+room+"', now())",
		"INSERT INTO members VALUES ('"+member+"', '"+room+"', '"+agent+"', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ('"+agent+"', '"+room+"', '', 'Kim', 'en', now())",
		"INSERT INTO contexts (id, member_id, system, tools, created_at) VALUES ('"+thinks+"', '"+member+"', 'You are Ferney.', '[]', now())",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id) VALUES ('"+agent+"', 1, 'step', now(), '"+thinks+"')",
		"INSERT INTO context_items VALUES ('"+thinks+"', 1, '"+agent+"', 1)")
	if _, err := db.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	c, err := dbq.New(pool).OpenContext(ctx, uuid.MustParse(member))
	if err != nil || c.Memory != "" || c.System != "You are Ferney." {
		t.Errorf("context %+v %v", c, err)
	}
	exec("INSERT INTO memories VALUES ('"+agent+"', '', 1, 'a', 1, now())",
		`INSERT INTO events (request_id, kind, payload, occurred_at, tz) VALUES ('nap', 'nap', '{"text":"Rest."}', now(), '')`,
		"INSERT INTO deliveries SELECT id, '"+member+"', 'handled', true FROM events",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id) SELECT '"+agent+"', 2, 'heard', now(), '"+thinks+"', id FROM events",
		"INSERT INTO context_items VALUES ('"+thinks+"', 2, '"+agent+"', 2)")
	if _, err := m.DownTo(ctx, 6); err != nil {
		t.Fatalf("and back: %v", err)
	}
	var left int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM context_items").Scan(&left); err != nil || left != 1 {
		t.Errorf("%d entries left, %v", left, err)
	}
}

// A problem stays with the conversation it came up in, and going back takes
// the rooms away and leaves the rest.
func TestRoomsComeAndGo(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	const user, agent, home, room, wrote, member, there, inside, thinks, talks = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000003", "00000000-0000-0000-0000-000000000004", "00000000-0000-0000-0000-000000000005", "00000000-0000-0000-0000-000000000006",
		"00000000-0000-0000-0000-000000000007", "00000000-0000-0000-0000-000000000008", "00000000-0000-0000-0000-000000000009", "00000000-0000-0000-0000-000000000010"
	exec := func(queries ...string) {
		t.Helper()
		for _, q := range queries {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	exec("INSERT INTO persons VALUES ('"+user+"', 'user', 'Kim', now()), ('"+agent+"', 'agent', 'Ferney', now())",
		"INSERT INTO conversations VALUES ('"+home+"', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('"+wrote+"', '"+home+"', '"+user+"', now()), ('"+member+"', '"+home+"', '"+agent+"', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at, problem) VALUES ('"+agent+"', '"+home+"', '', 'Kim', 'en', now(), '{\"kind\":\"limit\"}')",
		"INSERT INTO contexts (id, member_id, system, memory, tools, created_at) VALUES ('"+thinks+"', '"+member+"', '', '', '[]', now())",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id) VALUES ('"+agent+"', 1, 'step', now(), '"+thinks+"')",
		"INSERT INTO context_items VALUES ('"+thinks+"', 1, '"+agent+"', 1)")
	if _, err := db.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	list, err := dbq.New(pool).ListAgents(ctx)
	if err != nil || len(list) != 1 || string(list[0].Problem) != `{"kind": "limit"}` {
		t.Errorf("agents %+v %v", list, err)
	}
	exec("INSERT INTO conversations (id, topic, created_at) VALUES ('"+room+"', 'Paint', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('"+there+"', '"+room+"', '"+user+"', now()), ('"+inside+"', '"+room+"', '"+agent+"', now())",
		"INSERT INTO contexts (id, member_id, system, room, memory, tools, created_at) VALUES ('"+talks+"', '"+inside+"', '', 'Paint', '', '[]', now())",
		`INSERT INTO events (id, request_id, kind, conversation_id, author_id, payload, occurred_at, tz) OVERRIDING SYSTEM VALUE VALUES
			(101, '1', 'message', '`+room+`', '`+there+`', '{"text":"Hello."}', now(), ''), (102, '2', 'pass', '`+room+`', '`+inside+`', '{"text":"Blue.","to_main":true}', now(), '')`,
		"INSERT INTO deliveries VALUES (101, '"+inside+"', 'pending', true), (102, '"+member+"', 'handled', true)",
		"INSERT INTO wakes VALUES ('"+inside+"', now(), now())",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id) VALUES ('"+agent+"', 2, 'heard', now(), '"+talks+"', 101), ('"+agent+"', 3, 'heard', now(), '"+thinks+"', 102)",
		"INSERT INTO context_items VALUES ('"+talks+"', 1, '"+agent+"', 2), ('"+thinks+"', 2, '"+agent+"', 3)")
	if _, err := m.DownTo(ctx, 8); err != nil {
		t.Fatalf("and back: %v", err)
	}
	for table, want := range map[string]int{"conversations": 1, "members": 2, "contexts": 1, "timeline": 1, "context_items": 1, "events": 0, "deliveries": 0, "wakes": 0, "agents WHERE problem IS NOT NULL": 1} {
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != want {
			t.Errorf("%d left in %s, %v", n, table, err)
		}
	}
}

// Commands that ended in a Space are forgotten on the way back, with whatever
// showed them.
func TestCommandsOnTheWayBack(t *testing.T) {
	pool, ctx := testpg.Pool(t), t.Context()
	const agent, room, member, thinks = "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000005", "00000000-0000-0000-0000-000000000006"
	for _, q := range []string{
		"INSERT INTO persons (id, kind, name, created_at) VALUES ('" + agent + "', 'agent', 'Ferney', now())",
		"INSERT INTO conversations (id, created_at) VALUES ('" + room + "', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('" + member + "', '" + room + "', '" + agent + "', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ('" + agent + "', '" + room + "', '', 'Kim', 'en', now())",
		"INSERT INTO contexts (id, member_id, system, tools, created_at) VALUES ('" + thinks + "', '" + member + "', 'You are Ferney.', '[]', now())",
		"INSERT INTO background_commands VALUES ('abcdefgh', gen_random_uuid(), 'Laptop', 'make', '" + member + "', now())",
		"INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) SELECT k, k, '" + room + "', '" + member + "', '{}', now(), '' FROM unnest(ARRAY['message', 'command']) k",
		"INSERT INTO deliveries (event_id, member_id, state, wakes) SELECT id, '" + member + "', 'handled', true FROM events",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id) SELECT '" + agent + "', id, 'heard', now(), '" + thinks + "', id FROM events",
		"INSERT INTO context_items SELECT '" + thinks + "', seq, agent_id, seq FROM timeline",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.DownTo(ctx, 9); err != nil {
		t.Fatalf("back: %v", err)
	}
	var left string
	if err := pool.QueryRow(ctx, "SELECT concat_ws(' ', (SELECT string_agg(kind, ',') FROM events), (SELECT count(*) FROM deliveries), (SELECT count(*) FROM timeline), (SELECT count(*) FROM context_items))").Scan(&left); err != nil || left != "message 1 1 1" {
		t.Errorf("left: %s, %v", left, err)
	}
}

// Coding agents come and go with their rooms, and nothing of an agent's
// changes.
func TestCodingAgentsComeAndGo(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 11); err != nil {
		t.Fatal(err)
	}
	const user, agent, home, wrote, member, thinks, machine = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000003", "00000000-0000-0000-0000-000000000004", "00000000-0000-0000-0000-000000000005",
		"00000000-0000-0000-0000-000000000006", "00000000-0000-0000-0000-000000000007"
	const coding, room, there, inside, turn, asked = "00000000-0000-0000-0000-000000000011", "00000000-0000-0000-0000-000000000012",
		"00000000-0000-0000-0000-000000000013", "00000000-0000-0000-0000-000000000014", "00000000-0000-0000-0000-000000000015", "00000000-0000-0000-0000-000000000016"
	exec := func(queries ...string) {
		t.Helper()
		for _, q := range queries {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	exec("INSERT INTO persons VALUES ('"+user+"', 'user', 'Kim', now()), ('"+agent+"', 'agent', 'Ferney', now())",
		"INSERT INTO conversations (id, created_at) VALUES ('"+home+"', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('"+wrote+"', '"+home+"', '"+user+"', now()), ('"+member+"', '"+home+"', '"+agent+"', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ('"+agent+"', '"+home+"', '', 'Kim', 'en', now())",
		"INSERT INTO spaces (id, name, kind, config, private_key, created_at) VALUES ('"+machine+"', 'Laptop', 'ssh', '{}', '', now())",
		"INSERT INTO space_grants (space_id, agent_id, mode, note, main, created_at) VALUES ('"+machine+"', '"+agent+"', 'authorized', '', false, now())",
		"INSERT INTO space_processes (space_id, process_id, agent_id, started_at) VALUES ('"+machine+"', 'theirs', '"+agent+"', now())",
		"INSERT INTO contexts (id, member_id, system, memory, tools, created_at) VALUES ('"+thinks+"', '"+member+"', '', '', '[]', now())",
		`INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES ('1', 'message', '`+home+`', '`+wrote+`', '{"text":"Hello."}', now(), '')`,
		"INSERT INTO deliveries SELECT id, '"+member+"', 'handled', true FROM events",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id) SELECT '"+agent+"', 1, 'heard', now(), '"+thinks+"', id FROM events",
		"INSERT INTO context_items VALUES ('"+thinks+"', 1, '"+agent+"', 1)")
	tables := []string{"persons", "conversations", "members", "agents", "spaces", "space_grants", "space_processes", "contexts", "events", "deliveries", "timeline", "context_items"}
	all := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, table := range tables {
			var rows string
			if err := pool.QueryRow(ctx, "SELECT COALESCE(string_agg(to_jsonb(t)::text, chr(10) ORDER BY to_jsonb(t)::text), '') FROM "+table+" t").Scan(&rows); err != nil || rows == "" {
				t.Fatalf("%s: %q %v", table, rows, err)
			}
			out[table] = rows
		}
		return out
	}
	before := all()
	if _, err := db.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO coding_agents (id, vendor, space_id, space_name, directory, model, effort, permission, language, created_at) VALUES ('"+coding+"', 'pi', '"+machine+"', 'Laptop', '/', '', '', 'config', 'en', now())",
		"INSERT INTO conversations (id, topic, created_at) VALUES ('"+room+"', 'Paint', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('"+there+"', '"+room+"', '"+user+"', now())",
		"INSERT INTO members (id, conversation_id, coding_agent_id, joined_at) VALUES ('"+inside+"', '"+room+"', '"+coding+"', now())",
		`INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES ('2', 'message', '`+room+`', '`+there+`', '{"text":"Paint it."}', now(), ''), ('3', 'message', '`+room+`', '`+inside+`', '{"text":"Done."}', now(), '')`,
		"INSERT INTO deliveries SELECT id, '"+inside+"', 'handled', true FROM events WHERE request_id = '2'",
		"INSERT INTO coding_turns (id, coding_agent_id, model, effort, permission, state, started_at, ended_at, after_event_id) SELECT '"+turn+"', '"+coding+"', '', '', 'config', 'done', now(), now(), id FROM events WHERE request_id = '2'",
		"INSERT INTO coding_steps (turn_id, key, parent, kind, state, body, brief, started_at) VALUES ('"+turn+"', 'a', '', 'words', 'done', '{}', '{}', now())",
		"INSERT INTO coding_requests (id, coding_agent_id, turn_id, body, asked_at) VALUES ('"+asked+"', '"+coding+"', '"+turn+"', '{}', now())",
		"INSERT INTO space_processes (space_id, process_id, by_user, started_at) VALUES ('"+machine+"', 'coding', true, now())")
	for name, q := range map[string]string{
		"a member who is nobody": "INSERT INTO members (id, conversation_id, joined_at) VALUES (gen_random_uuid(), '" + room + "', now())",
		"a member who is both":   "UPDATE members SET person_id = '" + user + "' WHERE id = '" + inside + "'",
		"a process of both":      "UPDATE space_processes SET by_user = true WHERE process_id = 'theirs'",
	} {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Errorf("there is %s", name)
		}
	}
	if _, err := m.DownTo(ctx, 11); err != nil {
		t.Fatalf("and back: %v", err)
	}
	// Nobody has it now, so it is ended.
	if tag, err := pool.Exec(ctx, "DELETE FROM space_processes WHERE process_id = 'coding' AND agent_id IS NULL"); err != nil || tag.RowsAffected() != 1 {
		t.Errorf("the process of the coding agent: %v %v", tag, err)
	}
	after := all()
	for _, table := range tables {
		if before[table] != after[table] {
			t.Errorf("%s was %s\nand is %s", table, before[table], after[table])
		}
	}
}

// Those that were there before the tools get credentials, each its own.
func TestCodingAgentsGetCredentials(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	const add = `INSERT INTO coding_agents (id, vendor, space_name, directory, model, effort, permission, language, created_at)
		SELECT gen_random_uuid(), 'codex', '', '/', '', '', 'config', 'en', now() FROM generate_series(1, 3)`
	if _, err := pool.Exec(ctx, add); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := m.UpTo(ctx, 13); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, add); err != nil {
			t.Fatal(err)
		}
		var all, own int
		if err := pool.QueryRow(ctx, "SELECT count(*), count(DISTINCT credential) FROM coding_agents").Scan(&all, &own); err != nil || all != own || own < 6 {
			t.Errorf("%d credentials for %d: %v", own, all, err)
		}
		if _, err := m.DownTo(ctx, 12); err != nil {
			t.Fatalf("and back: %v", err)
		}
	}
}

// Reminders are forgotten on the way back, with whatever showed them, and what
// was read before stays read.
func TestRemindersOnTheWayBack(t *testing.T) {
	pool, ctx := testpg.Pool(t), t.Context()
	const user, agent, room, wrote, member, thinks = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000004", "00000000-0000-0000-0000-000000000005", "00000000-0000-0000-0000-000000000006"
	for _, q := range []string{
		"INSERT INTO persons (id, kind, name, created_at) VALUES ('" + user + "', 'user', 'Kim', now()), ('" + agent + "', 'agent', 'Ferney', now())",
		"INSERT INTO conversations (id, created_at) VALUES ('" + room + "', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('" + wrote + "', '" + room + "', '" + user + "', now()), ('" + member + "', '" + room + "', '" + agent + "', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ('" + agent + "', '" + room + "', '', 'Kim', 'en', now())",
		"INSERT INTO contexts (id, member_id, system, tools, created_at) VALUES ('" + thinks + "', '" + member + "', 'You are Ferney.', '[]', now())",
		"INSERT INTO reminders (agent_id, number, member_id, preset, text, repeat, first_at, time_zone, due_at, set_at) VALUES ('" + agent + "', 1, '" + member + "', true, '', 'daily', now(), '', now(), now())",
		"INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) SELECT k, k, '" + room + "', '" + member + "', '{}', now(), '' FROM unnest(ARRAY['message', 'daily', 'reminder']) k",
		"INSERT INTO deliveries (event_id, member_id, state, wakes) SELECT id, '" + member + "', 'handled', true FROM events WHERE kind <> 'daily'",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id) SELECT '" + agent + "', id, 'heard', now(), '" + thinks + "', id FROM events WHERE kind <> 'daily'",
		"INSERT INTO context_items SELECT '" + thinks + "', seq, agent_id, seq FROM timeline",
		"UPDATE members SET read_event_id = (SELECT id FROM events WHERE kind = 'daily') WHERE id = '" + wrote + "'",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.DownTo(ctx, 14); err != nil {
		t.Fatalf("back: %v", err)
	}
	var left string
	if err := pool.QueryRow(ctx, "SELECT concat_ws(' ', (SELECT string_agg(kind, ',') FROM events), (SELECT count(*) FROM deliveries), (SELECT count(*) FROM timeline), (SELECT count(*) FROM context_items), (SELECT e.kind FROM events e JOIN members m ON m.read_event_id = e.id))").Scan(&left); err != nil || left != "message 1 1 1 message" {
		t.Errorf("left: %s, %v", left, err)
	}
}

// What agents were told of their messaging accounts is forgotten on the way
// back, and what was said on a platform stays said.
func TestMessagingOnTheWayBack(t *testing.T) {
	pool, ctx := testpg.Pool(t), t.Context()
	const agent, home, member, thinks, account = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000004", "00000000-0000-0000-0000-000000000005"
	for _, q := range []string{
		"INSERT INTO persons (id, kind, name, created_at) VALUES ('" + agent + "', 'agent', 'Ferney', now())",
		"INSERT INTO conversations (id, created_at) VALUES ('" + home + "', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('" + member + "', '" + home + "', '" + agent + "', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ('" + agent + "', '" + home + "', '', 'Kim', 'en', now())",
		"INSERT INTO contexts (id, member_id, system, tools, created_at) VALUES ('" + thinks + "', '" + member + "', 'You are Ferney.', '[]', now())",
		"INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) SELECT k, k, '" + home + "', '" + member + "', '{}', now(), '' FROM unnest(ARRAY['message', 'im']) k",
		"INSERT INTO deliveries (event_id, member_id, state, wakes) SELECT id, '" + member + "', 'handled', false FROM events",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id) SELECT '" + agent + "', id, 'heard', now(), '" + thinks + "', id FROM events",
		"INSERT INTO context_items SELECT '" + thinks + "', seq, agent_id, seq FROM timeline",
		"INSERT INTO im_accounts (id, agent_id, platform, account, name, handle, credential, connected_at) VALUES ('" + account + "', '" + agent + "', 'carrier', '1', '', '', '', now())",
		"INSERT INTO im_links VALUES ('x', '" + account + "', now())",
		"INSERT INTO im_outgoing (account_id, event_id, key, text, created_at, due_at) SELECT '" + account + "', id, id::text, 'Hello.', now(), now() FROM events",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.DownTo(ctx, 16); err != nil {
		t.Fatalf("back: %v", err)
	}
	var left string
	if err := pool.QueryRow(ctx, "SELECT concat_ws(' ', (SELECT string_agg(kind, ',') FROM events), (SELECT count(*) FROM deliveries), (SELECT count(*) FROM timeline), (SELECT count(*) FROM context_items))").Scan(&left); err != nil || left != "message 1 1 1" {
		t.Errorf("left: %s, %v", left, err)
	}
	if _, err := m.Up(ctx); err != nil {
		t.Errorf("and on again: %v", err)
	}
}

// Before there were containers there is no word for one, nor for what agents were
// told of it. The rooms of coding agents that were there stay, with its name.
func TestContainersOnTheWayBack(t *testing.T) {
	pool, ctx := testpg.Pool(t), t.Context()
	const agent, home, member, thinks, room, box, coding = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000004", "00000000-0000-0000-0000-000000000005", "00000000-0000-0000-0000-000000000006", "00000000-0000-0000-0000-000000000007"
	for _, q := range []string{
		"INSERT INTO persons (id, kind, name, created_at) VALUES ('" + agent + "', 'agent', 'Ferney', now())",
		"INSERT INTO conversations (id, created_at) VALUES ('" + home + "', now()), ('" + room + "', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('" + member + "', '" + home + "', '" + agent + "', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ('" + agent + "', '" + home + "', '', 'Kim', 'en', now())",
		"INSERT INTO contexts (id, member_id, system, tools, created_at) VALUES ('" + thinks + "', '" + member + "', 'You are Ferney.', '[]', now())",
		"INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) SELECT k, k, '" + home + "', '" + member + "', '{}', now(), '' FROM unnest(ARRAY['message', 'rebuilt']) k",
		"INSERT INTO deliveries (event_id, member_id, state, wakes) SELECT id, '" + member + "', 'handled', false FROM events",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id) SELECT '" + agent + "', id, 'heard', now(), '" + thinks + "', id FROM events",
		"INSERT INTO context_items SELECT '" + thinks + "', seq, agent_id, seq FROM timeline",
		"INSERT INTO spaces (id, name, kind, config, private_key, created_at) VALUES (gen_random_uuid(), 'Laptop', 'ssh', '{}', 'x', now()), ('" + box + "', 'Atelier', 'container', '{}', NULL, now())",
		"INSERT INTO space_grants (space_id, agent_id, mode, note, main, created_at) VALUES ('" + box + "', '" + agent + "', 'authorized', '', false, now())",
		"INSERT INTO coding_agents (id, vendor, space_id, space_name, directory, model, effort, permission, language, created_at) VALUES ('" + coding + "', 'codex', '" + box + "', '', '/work', '', '', 'config', 'en', now())",
		"INSERT INTO leaving_containers VALUES (gen_random_uuid(), now())",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE spaces SET private_key = NULL WHERE kind = 'ssh'"); err == nil {
		t.Error("a machine over SSH without a key was taken")
	}
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.DownTo(ctx, 20); err != nil {
		t.Fatalf("back: %v", err)
	}
	var left string
	if err := pool.QueryRow(ctx, "SELECT concat_ws(' ', (SELECT string_agg(kind, ',') FROM events), (SELECT count(*) FROM deliveries), (SELECT count(*) FROM timeline), (SELECT count(*) FROM context_items), (SELECT string_agg(name, ',') FROM spaces), (SELECT count(*) FROM space_grants), (SELECT space_name FROM coding_agents WHERE space_id IS NULL))").Scan(&left); err != nil || left != "message 1 1 1 Laptop 0 Atelier" {
		t.Errorf("left: %s, %v", left, err)
	}
	if _, err := m.Up(ctx); err != nil {
		t.Errorf("and on again: %v", err)
	}
}

func TestKibotosOnTheWayBack(t *testing.T) {
	pool, ctx := testpg.Pool(t), t.Context()
	const box, coding = "00000000-0000-0000-0000-000000000006", "00000000-0000-0000-0000-000000000007"
	for _, q := range []string{
		"INSERT INTO installation (created_at, first_machine) VALUES (now(), 'kibotos')",
		"INSERT INTO kibotos_account (id, api_key, created_at) VALUES (gen_random_uuid(), 'x', now())",
		"INSERT INTO leaving_workspaces VALUES (gen_random_uuid(), 'wks_1', gen_random_uuid(), now())",
		"INSERT INTO spaces (id, name, kind, config, private_key, used_at, created_at) VALUES (gen_random_uuid(), 'Laptop', 'ssh', '{}', 'x', NULL, now()), ('" + box + "', 'Cloud', 'kibotos', '{}', NULL, now(), now())",
		"INSERT INTO coding_agents (id, vendor, space_id, space_name, directory, model, effort, permission, language, created_at) VALUES ('" + coding + "', 'codex', '" + box + "', '', '/work', '', '', 'config', 'en', now())",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.DownTo(ctx, 28); err != nil {
		t.Fatalf("back: %v", err)
	}
	var left string
	if err := pool.QueryRow(ctx, "SELECT concat_ws(' ', (SELECT string_agg(name, ',') FROM spaces), (SELECT space_name FROM coding_agents WHERE space_id IS NULL), (SELECT count(*) FROM installation))").Scan(&left); err != nil || left != "Laptop Cloud 1" {
		t.Errorf("left: %s, %v", left, err)
	}
	if _, err := m.Up(ctx); err != nil {
		t.Errorf("and on again: %v", err)
	}
}

func TestChangedAgentsOnTheWayBack(t *testing.T) {
	pool, ctx := testpg.Pool(t), t.Context()
	const agent, home, member = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003"
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.DownTo(ctx, 22); err != nil {
		t.Fatal(err)
	}
	do := func(all ...string) {
		t.Helper()
		for _, q := range all {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	do(
		"INSERT INTO persons (id, kind, name, created_at) VALUES ('"+agent+"', 'agent', 'Ferney', now())",
		"INSERT INTO conversations (id, created_at) VALUES ('"+home+"', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('"+member+"', '"+home+"', '"+agent+"', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ('"+agent+"', '"+home+"', 'Dry wit.', 'Kim', 'en', now())",
	)
	if _, err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var first string
	if err := pool.QueryRow(ctx, "SELECT concat_ws(' ', version, name, about, user_name, by_self) FROM agent_versions").Scan(&first); err != nil || first != "1 Ferney Dry wit. Kim f" {
		t.Errorf("one from before begins with %q, %v", first, err)
	}
	do(
		"INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) SELECT k, k, '"+home+"', '"+member+"', '{}', now(), '' FROM unnest(ARRAY['message', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met']) k",
		"INSERT INTO deliveries (event_id, member_id, wakes) SELECT id, '"+member+"', false FROM events",
		"UPDATE members SET read_event_id = (SELECT id FROM events WHERE kind = 'met')",
	)
	if _, err := m.DownTo(ctx, 22); err != nil {
		t.Fatalf("back: %v", err)
	}
	var left string
	if err := pool.QueryRow(ctx, "SELECT concat_ws(' ', string_agg(kind, ','), (SELECT count(*) FROM deliveries), (SELECT kind FROM events e JOIN members m ON m.read_event_id = e.id)) FROM events").Scan(&left); err != nil || left != "message 1 message" {
		t.Errorf("left: %s, %v", left, err)
	}
	if _, err := m.Up(ctx); err != nil {
		t.Errorf("and on again: %v", err)
	}
}

// How much a provider's models take was said once for all of them, and goes to
// those in use.
func TestLengthsGoToTheModelsInUse(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 24); err != nil {
		t.Fatal(err)
	}
	const agent, other = "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003"
	for _, q := range []string{
		"INSERT INTO providers (id, credential, connected_at, context_length) VALUES ('said', '', now(), 64000), ('unsaid', '', now(), 0), ('unused', '', now(), 32000)",
		"INSERT INTO persons (id, kind, name, created_at) VALUES ('" + agent + "', 'agent', 'Ferney', now()), ('" + other + "', 'agent', 'Ada', now())",
		"INSERT INTO conversations (id, created_at) SELECT id, now() FROM persons",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language) SELECT id, id, '', 'Kim', 'en' FROM persons",
		"INSERT INTO usages (usage, provider, model) VALUES ('chat', 'said', 'a'), ('search', 'unsaid', 'c')",
		"INSERT INTO agent_usages (agent_id, usage, provider, model) VALUES ('" + agent + "', 'chat', 'said', 'a'), ('" + other + "', 'chat', 'said', 'b')",
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := m.UpTo(ctx, 25); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := pool.QueryRow(ctx, "SELECT string_agg(concat_ws(' ', provider, model, listed, said), ', ' ORDER BY model) FROM model_lengths").Scan(&got); err != nil || got != "said a 0 64000, said b 0 64000" {
		t.Errorf("lengths %q %v", got, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE model_lengths SET said = 48000 WHERE model = 'b'"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DownTo(ctx, 24); err != nil {
		t.Fatalf("and back: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT string_agg(concat_ws(' ', id, context_length), ', ' ORDER BY id) FROM providers").Scan(&got); err != nil || got != "said 48000, unsaid 0, unused 0" {
		t.Errorf("providers %q %v", got, err)
	}
}

// Whoever the user had parted from for a time is paused from then on, and on the
// way back whoever is saying goodbye is as good as gone.
func TestPausesAndGoodbyesOnBothWays(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 27); err != nil {
		t.Fatal(err)
	}
	do := func(all ...string) {
		t.Helper()
		for _, q := range all {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	is := func(what, q, want string) {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, q).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %s, not %s; %v", what, got, want, err)
		}
	}
	const (
		id     = "('00000000-0000-0000-0000-00000000000' || n)::uuid"
		states = `SELECT string_agg(p.name || ' ' || COALESCE(EXTRACT(day FROM a.dormant_since AT TIME ZONE 'UTC')::text, '-') || ' ' || %s, ', ' ORDER BY p.name) FROM agents a JOIN persons p ON p.id = a.person_id`
		kinds  = "SELECT string_agg(kind, ' ' ORDER BY id) FROM events"
	)
	goodbye := "COALESCE(EXTRACT(day FROM a.goodbye_at AT TIME ZONE 'UTC')::text, '-')"
	do(
		"INSERT INTO persons (id, kind, name, created_at) SELECT "+id+", 'agent', (ARRAY['Ada', 'Bea', 'Cy', 'Dora'])[n], now() FROM generate_series(1, 4) n",
		"INSERT INTO conversations (id, created_at) SELECT id, now() FROM persons",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) SELECT id, id, id, now() FROM persons",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) SELECT id, id, '', 'Kim', 'en', CASE name WHEN 'Dora' THEN NULL ELSE now() END FROM persons",
		"UPDATE agents a SET dormant_since = '2026-12-02T00:00:00Z' FROM persons p WHERE p.id = a.person_id AND p.name = 'Bea'",
		`INSERT INTO events (request_id, kind, conversation_id, payload, occurred_at, tz) SELECT 'e' || i, k, p.id, jsonb_build_object('agent', p.id), now(), '' FROM persons p, unnest(ARRAY['parted', 'met', 'parted']) WITH ORDINALITY e (k, i) WHERE p.name = 'Bea' ORDER BY i`,
	)
	if _, err := m.UpTo(ctx, 28); err != nil {
		t.Fatal(err)
	}
	is("then", fmt.Sprintf(states, goodbye), "Ada - -, Bea 2 -, Cy - -, Dora - -")
	is("what happened", kinds, "paused resumed paused")
	for _, column := range []string{"dormant_since", "goodbye_at"} {
		if _, err := pool.Exec(ctx, "UPDATE agents SET "+column+" = now() WHERE awake_at IS NULL"); err == nil {
			t.Errorf("one that never woke has %s", column)
		}
	}
	do(
		"UPDATE agents a SET goodbye_at = '2026-12-03T00:00:00Z' FROM persons p WHERE p.id = a.person_id AND p.name IN ('Bea', 'Cy')",
		`INSERT INTO events (request_id, kind, conversation_id, payload, occurred_at, tz) SELECT 'f' || i, k, p.id, jsonb_build_object('agent', p.id), now(), '' FROM persons p, unnest(ARRAY['message', 'goodbye', 'parted']) WITH ORDINALITY e (k, i) WHERE p.name = 'Bea' ORDER BY i`,
		"INSERT INTO deliveries (event_id, member_id, wakes, state) SELECT id, conversation_id, true, 'unheard' FROM events WHERE kind IN ('message', 'goodbye')",
		"UPDATE members SET read_event_id = (SELECT id FROM events WHERE kind = 'goodbye') WHERE id = (SELECT id FROM persons WHERE name = 'Bea')",
	)
	if _, err := m.DownTo(ctx, 27); err != nil {
		t.Fatalf("back: %v", err)
	}
	is("back", fmt.Sprintf(states, "''"), "Ada - , Bea 2 , Cy 3 , Dora - ")
	is("what happened", kinds, "parted met parted message parted")
	is("what was not heard", "SELECT string_agg(state, ' ') FROM deliveries", "handled")
	is("what was read", "SELECT e.kind FROM members m JOIN events e ON e.id = m.read_event_id", "message")
	if _, err := m.Up(ctx); err != nil {
		t.Errorf("and on again: %v", err)
	}
	is("on again", fmt.Sprintf(states, goodbye), "Ada - -, Bea 2 -, Cy 3 -, Dora - -")
}

// Rooms of every kind learn whom the user speaks to, and lose it on the way back,
// with every trace of a nudge.
func TestWhomTheUserSpeaksToOnBothWays(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 33); err != nil {
		t.Fatal(err)
	}
	do := func(all ...string) {
		t.Helper()
		for _, q := range all {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	is := func(what, q, want string) {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, q).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q, not %q; %v", what, got, want, err)
		}
	}
	const who = `SELECT string_agg(c.topic || ': ' || COALESCE(p.name, a.vendor, '-'), ', ' ORDER BY c.topic) FROM conversations c
		LEFT JOIN members m ON m.id = c.recipient_id LEFT JOIN persons p ON p.id = m.person_id LEFT JOIN coding_agents a ON a.id = m.coding_agent_id`
	do(
		"INSERT INTO spaces (id, name, kind, config, private_key, created_at) VALUES (gen_random_uuid(), 'Laptop', 'ssh', '{}', '', now())",
		"INSERT INTO persons (id, kind, name, created_at) SELECT gen_random_uuid(), CASE n WHEN 1 THEN 'user' ELSE 'agent' END, (ARRAY['Kim', 'Ada', 'Bea', 'Cy'])[n], timestamptz '2026-12-01' + n * interval '1 day' FROM generate_series(1, 4) n",
		"INSERT INTO conversations (id, topic, created_at) SELECT gen_random_uuid(), t, now() FROM unnest(ARRAY['all came together', 'both came together', 'codex came first', 'codex has no Space', 'nobody', 'one went', 'only a paused one', 'the first is paused', 'private with Ada', 'zz Ada', 'zz Bea', 'zz Cy']) t",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at, dormant_since) SELECT p.id, c.id, '', 'Kim', 'en', now(), CASE p.name WHEN 'Cy' THEN now() END FROM persons p JOIN conversations c ON c.topic = 'zz ' || p.name",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) SELECT gen_random_uuid(), c.id, p.id, '2026-12-05' FROM conversations c, persons p WHERE p.name = 'Kim' OR c.topic = 'zz ' || p.name",
	)
	for _, one := range []struct{ room, name, joined, left string }{
		{"all came together", "Bea", "2026-12-06", ""}, {"all came together", "Ada", "2026-12-06", ""},
		{"both came together", "Ada", "2026-12-06", ""}, {"codex came first", "Ada", "2026-12-07", ""}, {"codex has no Space", "Ada", "2026-12-07", ""},
		{"one went", "Ada", "2026-12-06", "2026-12-08"}, {"one went", "Bea", "2026-12-07", ""},
		{"only a paused one", "Cy", "2026-12-06", ""}, {"the first is paused", "Cy", "2026-12-06", ""}, {"the first is paused", "Bea", "2026-12-07", ""},
	} {
		do(fmt.Sprintf("INSERT INTO members (id, conversation_id, person_id, joined_at, left_at) SELECT gen_random_uuid(), c.id, p.id, '%s', NULLIF('%s', '')::timestamptz FROM conversations c, persons p WHERE c.topic = '%s' AND p.name = '%s'",
			one.joined, one.left, one.room, one.name))
	}
	do(
		"INSERT INTO coding_agents (id, vendor, space_id, space_name, directory, model, effort, permission, language, created_at) SELECT c.id, 'codex', CASE c.topic WHEN 'codex has no Space' THEN NULL ELSE s.id END, 'Laptop', '/', '', '', 'config', 'en', now() FROM conversations c, spaces s WHERE c.topic IN ('both came together', 'codex came first', 'codex has no Space')",
		"INSERT INTO members (id, conversation_id, coding_agent_id, joined_at) SELECT gen_random_uuid(), id, id, '2026-12-06' FROM coding_agents",
		// Whom somebody from outside writes to is no choice of the user's.
		"INSERT INTO persons (id, kind, name, created_at) VALUES (gen_random_uuid(), 'external', '', '2026-12-05')",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) SELECT gen_random_uuid(), c.id, p.id, '2026-12-06' FROM conversations c, persons p WHERE c.topic = 'private with Ada' AND (p.kind = 'external' OR p.name = 'Ada')",
		"INSERT INTO private_chats (conversation_id, agent_id, person_id, platform, platform_name, peer_id, handle, last_heard_at) SELECT c.id, a.id, p.id, 'carrier', 'Carrier', 'x', '', now() FROM conversations c, persons a, persons p WHERE c.topic = 'private with Ada' AND a.name = 'Ada' AND p.kind = 'external'",
	)
	if _, err := m.UpTo(ctx, 34); err != nil {
		t.Fatal(err)
	}
	const then = "all came together: Ada, both came together: Ada, codex came first: codex, codex has no Space: Ada, nobody: -, one went: Bea, only a paused one: Cy, private with Ada: -, the first is paused: Bea, zz Ada: -, zz Bea: -, zz Cy: -"
	is("then", who, then)

	do(
		"INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) SELECT k, k, c.id, m.id, '{}', now(), '' FROM conversations c JOIN members m ON m.conversation_id = c.id JOIN persons p ON p.id = m.person_id AND p.kind = 'user', unnest(ARRAY['message', 'nudge']) k WHERE c.topic = 'both came together'",
		"INSERT INTO deliveries (event_id, member_id, wakes, state) SELECT e.id, m.id, true, 'handled' FROM events e JOIN members m ON m.conversation_id = e.conversation_id AND m.id <> e.author_id",
		"INSERT INTO contexts (id, member_id, system, tools, created_at) SELECT gen_random_uuid(), m.id, '', '[]', now() FROM members m JOIN persons p ON p.id = m.person_id JOIN conversations c ON c.id = m.conversation_id WHERE p.name = 'Ada' AND c.topic = 'both came together'",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id) SELECT m.person_id, e.id, 'heard', now(), x.id, e.id FROM events e, contexts x JOIN members m ON m.id = x.member_id",
		"INSERT INTO context_items SELECT x.id, t.seq, t.agent_id, t.seq FROM timeline t, contexts x",
		"UPDATE members m SET read_event_id = e.id FROM events e WHERE e.author_id = m.id AND e.kind = 'nudge'",
		"INSERT INTO coding_turns (id, coding_agent_id, model, effort, permission, state, started_at, ended_at, after_event_id) SELECT gen_random_uuid(), a.id, '', '', 'config', 'done', now(), now(), e.id FROM coding_agents a JOIN members m ON m.coding_agent_id = a.id JOIN events e ON e.conversation_id = m.conversation_id AND e.kind = 'nudge'",
	)
	if _, err := m.DownTo(ctx, 33); err != nil {
		t.Fatalf("back: %v", err)
	}
	is("what is left", "SELECT concat_ws(' ', (SELECT string_agg(kind, ',') FROM events), (SELECT count(*) FROM deliveries), (SELECT count(*) FROM timeline), (SELECT count(*) FROM context_items), (SELECT e.kind FROM events e JOIN members m ON m.read_event_id = e.id), (SELECT e.kind FROM events e JOIN coding_turns c ON c.after_event_id = e.id))", "message 2 1 1 message message")
	if _, err := m.Up(ctx); err != nil {
		t.Errorf("and on again: %v", err)
	}
	is("on again", who, then)
}

// Private chats come with nothing decided, and on the way back they go with all that
// was said in them, and nothing else does.
func TestPrivateChatsOnBothWays(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 31); err != nil {
		t.Fatal(err)
	}
	do := func(all ...string) {
		t.Helper()
		for _, q := range all {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	is := func(what, q, want string) {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, "SELECT COALESCE(("+q+")::text, '')").Scan(&got); err != nil || got != want {
			t.Errorf("%s: %s, not %s; %v", what, got, want, err)
		}
	}
	const zero = "'00000000-0000-0000-0000-00000000000"
	do(
		"INSERT INTO persons (id, kind, name, created_at) VALUES ("+zero+"1', 'user', 'Kim', now()), ("+zero+"2', 'agent', 'Ada', now())",
		"INSERT INTO conversations (id, created_at) VALUES ("+zero+"3', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ("+zero+"4', "+zero+"3', "+zero+"1', now()), ("+zero+"5', "+zero+"3', "+zero+"2', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ("+zero+"2', "+zero+"3', '', 'Kim', 'en', now())",
		"INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES ('home', 'message', "+zero+"3', "+zero+"4', '{\"text\":\"Hello.\"}', now(), '')",
		"INSERT INTO im_accounts (id, agent_id, platform, account, name, handle, credential, connected_at) VALUES ("+zero+"9', "+zero+"2', 'carrier', 'c1', 'Ada', '', 'x', now())",
	)
	if _, err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	is("the rules", "SELECT concat(private_open, ' ', private_limit) FROM agents", "f 48")
	do(
		"INSERT INTO persons (id, kind, name, created_at) VALUES ("+zero+"6', 'external', '', now())",
		"INSERT INTO person_accounts VALUES ("+zero+"6', 'carrier', 'mira')",
		"INSERT INTO conversations (id, created_at, topic) VALUES ("+zero+"7', now(), 'Mira')",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) SELECT ('00000000-0000-0000-0000-0000000000a' || right(id::text, 1))::uuid, "+zero+"7', id, now() FROM persons",
		"INSERT INTO private_chats (conversation_id, agent_id, person_id, access, platform, platform_name, peer_id, handle, last_heard_at) VALUES ("+zero+"7', "+zero+"2', "+zero+"6', 'allowed', 'carrier', 'Carrier', 'mira', '', now())",
		"INSERT INTO private_wakes VALUES ("+zero+"7', now())",
		"INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) SELECT 'private ' || right(id::text, 1), 'message', conversation_id, id, '{\"text\":\"Hush.\"}', now(), '' FROM members WHERE conversation_id = "+zero+"7'",
		"INSERT INTO events (request_id, kind, conversation_id, payload, occurred_at, tz) VALUES ('access', 'access', "+zero+"3', '{}', now(), '')",
		"INSERT INTO deliveries (event_id, member_id, wakes, state) SELECT e.id, m.id, true, 'pending' FROM events e JOIN members m ON m.conversation_id = e.conversation_id AND m.person_id = "+zero+"2'",
		"INSERT INTO wakes (member_id, due_at, since) SELECT id, now(), now() FROM members WHERE person_id = "+zero+"2'",
		"UPDATE members SET read_event_id = (SELECT max(e.id) FROM events e WHERE e.conversation_id = members.conversation_id) WHERE person_id = "+zero+"1'",
		"INSERT INTO contexts (id, member_id, system, memory, tools, created_at) SELECT id, id, '', '', '[]', now() FROM members WHERE person_id = "+zero+"2'",
		"INSERT INTO timeline (agent_id, seq, kind, context_id, event_id, known_at) SELECT "+zero+"2', row_number() OVER (ORDER BY e.id), 'heard', m.id, e.id, now() FROM events e JOIN members m ON m.conversation_id = e.conversation_id AND m.person_id = "+zero+"2'",
		"INSERT INTO context_items (context_id, agent_id, seq, position) SELECT context_id, agent_id, seq, seq FROM timeline",
		"INSERT INTO private_notes SELECT "+zero+"2', "+zero+"6', 1, 'Likes tea.', max(seq), now() FROM timeline",
		"INSERT INTO reminders (agent_id, number, member_id, preset, text, due_at, first_at, repeat, time_zone, state, set_at) SELECT person_id, row_number() OVER (), id, false, 'x', now(), now(), '', '', 'pending', now() FROM members WHERE person_id = "+zero+"2'",
		"INSERT INTO files (id, name, state, event_id, created_at) SELECT ('00000000-0000-0000-0000-0000000000b' || right(request_id, 1))::uuid, request_id, 'kept', id, now() FROM events WHERE request_id IN ('home', 'private 6')",
		"INSERT INTO im_outgoing (account_id, event_id, key, peer_id, text, created_at, due_at) SELECT "+zero+"9', id, 'k', 'mira', 'Hush.', now(), now() FROM events WHERE request_id = 'private 2'",
	)
	if _, err := m.DownTo(ctx, 31); err != nil {
		t.Fatalf("back: %v", err)
	}
	is("what was said", "SELECT string_agg(request_id, ' ' ORDER BY id) FROM events", "home")
	is("who there is", "SELECT string_agg(name, ' ' ORDER BY id) FROM persons", "Kim Ada")
	is("what the agent went through", "SELECT string_agg(e.request_id, ' ') FROM timeline t JOIN events e ON e.id = t.event_id", "home")
	is("what it sees", "SELECT count(*) FROM context_items", "1")
	is("what it is to be told", "SELECT string_agg(e.request_id, ' ') FROM deliveries d JOIN events e ON e.id = d.event_id", "home")
	is("what was read", "SELECT e.request_id FROM members m JOIN events e ON e.id = m.read_event_id", "home")
	is("what else", "SELECT concat_ws(' ', (SELECT count(*) FROM conversations), (SELECT count(*) FROM members), (SELECT count(*) FROM wakes), (SELECT count(*) FROM reminders), (SELECT count(*) FROM im_outgoing), (SELECT string_agg(name || ' ' || state, ' ' ORDER BY name) FROM files))", "1 2 1 1 0 home kept private 6 gone")
	if _, err := m.Up(ctx); err != nil {
		t.Errorf("and on again: %v", err)
	}
}

// Whoever had chosen models has them again after the lists have come, in the same order,
// and after they have gone.
func TestWhatWasChosenBecomesLists(t *testing.T) {
	pool, ctx := testpg.EmptyPool(t), t.Context()
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.UpTo(ctx, 34); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	read := func(query string) (got string) {
		t.Helper()
		if err := pool.QueryRow(ctx, query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return got
	}
	agent := func(name string, ownBackups bool) string {
		t.Helper()
		id := uuid.NewString()
		exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', $2, now())", id, name)
		exec("INSERT INTO conversations (id, created_at) VALUES ($1, now())", id)
		exec("INSERT INTO members (id, conversation_id, person_id, joined_at, stand_in) VALUES ($1, $1, $1, now(), '{}')", id)
		exec("INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, own_backups) VALUES ($1, $1, '', '', 'en', $2)", id, ownBackups)
		return id
	}
	exec("INSERT INTO providers (id, credential, connected_at) VALUES ('p', '', now()), ('q', '', now())")
	exec("INSERT INTO usages (usage, provider, model) VALUES ('chat', 'p', 'default'), ('search', 'q', 'finds'), ('outside', 'q', 'other')")
	// One that stood behind itself was never asked twice.
	exec("INSERT INTO backups (place, provider, model) VALUES (0, 'q', 'one'), (1, 'p', 'default'), (2, 'p', 'two')")
	agent("follows", false)
	agent("none", true)
	first, both, behind, searches := agent("first", false), agent("both", true), agent("behind", true), agent("searches", false)
	exec("INSERT INTO agent_usages (agent_id, usage, provider, model) VALUES ($1, 'chat', 'p', 'two'), ($2, 'chat', 'q', 'own'), ($3, 'search', 'p', 'looks')", first, both, searches)
	exec("INSERT INTO backups (agent_id, place, provider, model) VALUES ($1, 4, 'p', 'three'), ($1, 7, 'q', 'own'), ($2, 0, 'q', 'one')", both, behind)
	exec("INSERT INTO hearing (provider, model) VALUES ('q', 'hears')")

	all := `SELECT string_agg(of || ': ' || models, E'\n' ORDER BY of) FROM (
		SELECT COALESCE(p.name || ' ', '') || l.usage AS of, string_agg(COALESCE(l.provider || '/' || l.model, '-'), ', ' ORDER BY l.place) AS models
		FROM model_lists l LEFT JOIN persons p ON p.id = l.agent_id GROUP BY p.name, l.usage) x`
	if _, err := m.UpTo(ctx, 35); err != nil {
		t.Fatal(err)
	}
	want := `behind chat: p/default, q/one
behind outside: -, q/other, q/one
both chat: q/own, p/three
both outside: -, q/other, p/three, q/own
chat: p/default, q/one, p/two
first chat: p/two, q/one, p/default
hearing: -, q/hears
none chat: p/default
none outside: -, q/other
outside: -, q/other, q/one, p/default, p/two
search: -, q/finds
searches search: -, p/looks`
	if got := read(all); got != want {
		t.Errorf("there are\n%s", got)
	}
	if got := read("SELECT string_agg(place::text, ' ' ORDER BY place) FROM model_lists WHERE agent_id IS NULL AND usage = 'chat'"); got != "1 2 3" {
		t.Errorf("at %s", got)
	}

	// What happened of late is gone on the way back, and the lists are what they were.
	// Only what is connected had a place in most of them.
	exec("INSERT INTO model_lists (agent_id, usage, place, provider, model) VALUES (NULL, 'chat', 9, 'gone', 'm'), (NULL, 'hearing', 2, 'gone', 'm'), ($1, 'chat', 1, 'gone', 'm')", searches)
	exec("INSERT INTO events (request_id, kind, conversation_id, payload, occurred_at, tz) VALUES ('1', 'message', $1, '{}', now(), ''), ('2', 'replaced', $1, '{}', now(), '')", first)
	exec("UPDATE members SET read_event_id = (SELECT max(id) FROM events), replaced = '{}' WHERE id = $1", first)
	if _, err := m.DownTo(ctx, 34); err != nil {
		t.Fatalf("and back: %v", err)
	}
	if got := read("SELECT string_agg(kind, ',') || (SELECT count(*) FROM members WHERE read_event_id = (SELECT id FROM events)) FROM events"); got != "message1" {
		t.Errorf("events %s", got)
	}
	if got := read("SELECT concat_ws(' ', (SELECT provider || '/' || model FROM usages WHERE usage = 'search'), (SELECT provider || '/' || model FROM hearing), (SELECT string_agg(p.name, ',' ORDER BY p.name) FROM agents a JOIN persons p ON p.id = a.person_id WHERE own_backups))"); got != "q/finds q/hears behind,both,first,none" {
		t.Errorf("there were %s", got)
	}
	if _, err := m.UpTo(ctx, 35); err != nil {
		t.Fatal(err)
	}
	// What stood behind the first one is kept for "chat" alone.
	exec("DELETE FROM model_lists WHERE usage = 'outside'")
	if got, want := read(all), regexp.MustCompile("(?m)^.*outside: .*\n").ReplaceAllString(want, ""); got != want {
		t.Errorf("once more there are\n%s", got)
	}
}

// What an installation had chosen of little: that nothing transcribes, and nothing at all.
func TestLittleWasChosen(t *testing.T) {
	for name, c := range map[string]struct{ before, want string }{
		"nothing":                       {"SELECT 1", ""},
		"that nobody transcribes":       {"INSERT INTO hearing (provider, model) VALUES ('', '')", "hearing 0 -"},
		"one not connected transcribes": {"INSERT INTO hearing (provider, model) VALUES ('q', 'hears')", "hearing 0 -,hearing 1 q/hears"},
		"one that is gone transcribes":  {"INSERT INTO hearing (provider, model) VALUES ('compatible:1', 'hears')", "hearing 0 -"},
		"no first one":                  {"INSERT INTO backups (place, provider, model) VALUES (3, 'p', 'one')", "chat 1 p/one"},
	} {
		t.Run(name, func(t *testing.T) {
			pool, ctx := testpg.EmptyPool(t), t.Context()
			m, closeDB, err := db.NewMigrator(pool)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = closeDB() }()
			if _, err := m.UpTo(ctx, 34); err != nil {
				t.Fatal(err)
			}
			for _, q := range []string{"INSERT INTO providers (id, credential, connected_at) VALUES ('p', '', now())", c.before} {
				if _, err := pool.Exec(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := m.UpTo(ctx, 35); err != nil {
				t.Fatal(err)
			}
			var got string
			if err := pool.QueryRow(ctx, "SELECT COALESCE(string_agg(concat_ws(' ', usage, place, COALESCE(provider || '/' || model, '-')), ','), '') FROM model_lists").Scan(&got); err != nil || got != c.want {
				t.Errorf("%q %v", got, err)
			}
		})
	}
}
