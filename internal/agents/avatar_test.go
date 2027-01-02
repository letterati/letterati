package agents_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/rooms"
)

// Every change is a version with whoever made it, and none is lost. The agent is told of
// what the user does, and does not wake for it.
func TestAvatars(t *testing.T) {
	s, pool, clk := store(t)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	ada, bea, asleep := uuid.New(), uuid.New(), uuid.New()
	names := map[uuid.UUID]string{ada: "Ada", bea: "Bea", asleep: "Cy"}
	for id, name := range names {
		if err := s.Write(ctx, letter(id, name, "Kim")); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE agents SET awake_at = $1 WHERE person_id <> $2", clk.Now(), asleep)
	exec("DELETE FROM pending_wakes")
	picture := func(state string) *uuid.UUID {
		t.Helper()
		id := uuid.New()
		exec("INSERT INTO files (id, name, type, size, state, created_at) VALUES ($1, 'avatar.jpg', 'image/jpeg', 9, $2, $3)", id, state, clk.Now())
		return &id
	}
	is := func(whose uuid.UUID, want ...string) {
		t.Helper()
		all, err := s.Avatars(ctx, whose)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range all {
			one := "user"
			if a.BySelf {
				one = "self"
			}
			if a.RestoredFrom > 0 {
				one += " back"
			}
			if a.File == nil {
				one += " none"
			}
			got = append(got, one)
		}
		if strings.Join(got, ", ") != strings.Join(want, ", ") {
			t.Errorf("it had %q", got)
		}
	}

	// What an agent does itself is part of what its call writes down.
	itself := func(whose uuid.UUID, file *uuid.UUID, version int) (a agents.Avatar, err error) {
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) (err error) {
			a, err = agents.ChangeAvatar(ctx, tx, whose, file, version, clk.Now())
			return err
		})
		return a, err
	}
	first, second := picture("ready"), picture("ready")
	if a, err := itself(ada, first, 0); err != nil || a.Version != 1 {
		t.Fatal(a, err)
	}
	if a, err := s.SetAvatar(ctx, ada, second); err != nil || a.Version != 2 {
		t.Fatal(a, err)
	}
	if a, err := s.RestoreAvatar(ctx, ada, 1); err != nil || a.Version != 3 || a.RestoredFrom != 1 || *a.File != *first {
		t.Fatal(a, err)
	}
	for what, no := range map[string]struct {
		err, want error
	}{
		"a version that never was": {outcome(itself(ada, nil, 9)), agents.ErrNoAvatar},
		"one of nobody's":          {outcome(itself(bea, nil, 1)), agents.ErrNoAvatar},
		"none for an agent":        {outcome(s.SetAvatar(ctx, ada, nil)), agents.ErrInvalid},
		"a file that went away":    {outcome(s.SetAvatar(ctx, ada, picture("gone"))), rooms.ErrFiles},
		"one that has not woken":   {outcome(s.SetAvatar(ctx, asleep, second)), agents.ErrNobody},
		"nobody":                   {outcome(s.SetAvatar(ctx, uuid.New(), second)), agents.ErrNobody},
	} {
		if !errors.Is(no.err, no.want) {
			t.Errorf("%s: %v", what, no.err)
		}
	}
	is(ada, "user back", "user", "self")
	is(bea)
	for _, a := range list(t, s) {
		if a.ID == ada && a.Avatar != *first || a.ID != ada && a.Avatar != uuid.Nil {
			t.Errorf("%s is shown with %s", a.Name, a.Avatar)
		}
	}

	is(agents.TheUser)
	if _, err := s.SetAvatar(ctx, agents.TheUser, picture("ready")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAvatar(ctx, agents.TheUser, nil); err != nil {
		t.Fatal(err)
	}
	is(agents.TheUser, "user none", "user")

	rows, err := pool.Query(ctx, `SELECT concat_ws(' ', p.name, e.payload->>'of_user', e.payload->>'version', e.payload->>'restored_from', e.payload->'file' IS NOT NULL)
		FROM deliveries d JOIN events e ON e.id = d.event_id JOIN members m ON m.id = d.member_id JOIN persons p ON p.id = m.person_id
		WHERE e.kind = 'avatar' AND NOT d.wakes ORDER BY e.id, p.name`)
	if err != nil {
		t.Fatal(err)
	}
	told, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	// Each of those awake hears of the user's on its own.
	want := map[string]bool{"Ada 2 t": true, "Ada 3 1 t": true, "Ada true 1 t": true, "Bea true 1 t": true, "Ada true 2 f": true, "Bea true 2 f": true}
	for _, one := range told {
		if !want[one] {
			t.Errorf("told %q", one)
		}
		delete(want, one)
	}
	if len(want) > 0 {
		t.Errorf("not told %v", want)
	}
	var wakes int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pending_wakes").Scan(&wakes); err != nil || wakes != 0 {
		t.Errorf("%d wakes, %v", wakes, err)
	}
}

func outcome(_ agents.Avatar, err error) error { return err }
