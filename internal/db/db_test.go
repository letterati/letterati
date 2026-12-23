package db_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/testpg"
)

func TestMigrateTwiceAndDown(t *testing.T) {
	pool := testpg.EmptyPool(t)
	log := slog.New(slog.DiscardHandler)
	for range 2 {
		if err := db.Migrate(t.Context(), pool, log); err != nil {
			t.Fatal(err)
		}
	}
	m, closeDB, err := db.NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = closeDB() }()
	if _, err := m.DownTo(t.Context(), 0); err != nil {
		t.Fatalf("migrate down: %v", err)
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
	if err := db.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	list, err := dbq.New(pool).ListAgents(ctx, "chat")
	if err != nil || len(list) != 1 || list[0].Unread != 0 || list[0].OwnModel != nil || list[0].Person.Name != "Ferney" {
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
