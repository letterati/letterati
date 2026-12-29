package events_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/testpg"
)

func TestAWakeWaitsForQuietButNotForEver(t *testing.T) {
	t.Parallel()
	ctx, pool, start := t.Context(), testpg.Pool(t), time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	q := dbq.New(pool)
	if _, err := q.EnsureInstallation(ctx, start); err != nil {
		t.Fatal(err)
	}
	store := agents.New(pool, clock.NewFake(start), &bell.Bell{})
	if err := store.Write(ctx, agents.First{Agent: uuid.New(), Letter: events.Letter{To: "Ferney", Text: "Hello."}, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	list, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a := list[0]
	if _, err := q.ShelveDeliveries(ctx, dbq.ShelveDeliveriesParams{MemberID: a.Member}); err != nil { // the letter
		t.Fatal(err)
	}
	if err := q.DropWake(ctx, a.Member); err != nil {
		t.Fatal(err)
	}
	send := func(id string, after time.Duration) (due time.Duration) {
		t.Helper()
		now := start.Add(after)
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			event, isNew, err := events.Record(ctx, tx, events.New{RequestID: id, Kind: events.KindMessage, Conversation: a.Conversation, Author: a.Member, Payload: events.Message{Text: id}, At: now})
			if err != nil || !isNew {
				t.Errorf("%s: %v %v", id, isNew, err)
				return err
			}
			return events.Bring(ctx, tx, event, a.Member, events.Waking{How: events.WakeQuiet, Quiet: 3 * time.Second}, now, now, 0)
		}); err != nil {
			t.Fatal(err)
		}
		rows, err := q.ListWakes(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("wakes %+v %v", rows, err)
		}
		return rows[0].PendingWake.DueAt.Sub(start)
	}
	for _, tt := range []struct{ at, due time.Duration }{{0, 3}, {2, 5}, {4, 7}, {6, 9}, {8, 11}, {10, 13}, {12, 15}, {14, 15}} {
		if got := send(tt.at.String(), tt.at*time.Second); got != tt.due*time.Second {
			t.Errorf("a message after %d s: due after %s", tt.at, got)
		}
	}
	// The wake is on, and is not put off. What comes now is a reason for another,
	// which the end of this one must not take away.
	if _, err := pool.Exec(ctx, "UPDATE deliveries SET state = 'seen'"); err != nil {
		t.Fatal(err)
	}
	if got := send("during", 15*time.Second); got != 15*time.Second {
		t.Errorf("during the wake: due after %s", got)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return rooms.Rest(ctx, tx, a.Member, start.Add(15*time.Second)) }); err != nil {
		t.Fatal(err)
	}
	if rows, err := q.ListWakes(ctx); err != nil || len(rows) != 1 || !rows[0].PendingWake.DueAt.Equal(start.Add(18*time.Second)) {
		t.Errorf("after the wake: %+v %v", rows, err)
	}
}

func TestQuotes(t *testing.T) {
	for text, want := range map[string]string{
		"Plain.":                                   "[ Plain.] true",
		"<quote>message_7</quote>Blue.":            "[message_7 Blue.] true",
		"One. <quote> 7 </quote>Two.":              "[ One. ][7 Two.] true",
		"<quote>7</quote>":                         "[7 ] true",
		"<quote>7</quote><quote>8</quote>Two.":     "[7 ][8 Two.] true",
		"In `<quote>7</quote>` it is code.":        "[ In `<quote>7</quote>` it is code.] true",
		"```\n<quote>7</quote>\n<quote>\n```\nSo.": "[ ```\n<quote>7</quote>\n<quote>\n```\nSo.] true",
		"` <quote>7</quote>A tick.":                "[ ` ][7 A tick.] true",
		"<quote>Which colour?\nBlue.":              "[ <quote>Which colour?\nBlue.] false",
		"<quote></quote>Blue.":                     "[ Blue.] false",
	} {
		parts, ok := events.Quotes(text)
		got := ""
		for _, p := range parts {
			got += fmt.Sprintf("[%s %s]", p.Of, p.Text)
		}
		if got += fmt.Sprintf(" %t", ok); got != want {
			t.Errorf("%q is %q, not %q", text, got, want)
		}
	}
}
