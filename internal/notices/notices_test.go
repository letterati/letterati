package notices_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/testpg"
)

// The same thing is one notice for six hours, whoever writes it down, and at the moment
// these are over too.
func TestTheSameThingIsCounted(t *testing.T) {
	t.Parallel()
	pool, clk := testpg.Pool(t), clock.NewFake(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC))
	box := notices.New(pool, clk, slog.New(slog.NewTextHandler(t.Output(), nil)), &bell.Bell{})
	space := uuid.New()
	left := func(status int) notices.Notice {
		return notices.Notice{Kind: notices.Machine, Space: space, Details: notices.Details{What: notices.Stopping, Status: status}}
	}
	many := func() {
		var all sync.WaitGroup
		for range 20 {
			all.Go(func() { box.Post(t.Context(), left(500)) })
		}
		all.Wait()
	}
	list := func() []notices.Listed {
		t.Helper()
		l, err := box.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	many()
	clk.Advance(notices.Window - time.Second)
	box.Post(t.Context(), left(503))
	if l := list(); len(l) != 1 || l[0].Notice.Count != 21 || l[0].Details.Status != 503 || l[0].Notice.LastAt.Sub(l[0].Notice.FirstAt) != notices.Window-time.Second {
		t.Fatalf("there are %+v", l)
	}
	clk.Advance(time.Second)
	many()
	l := list()
	if len(l) != 2 || l[0].Notice.Count != 20 || l[1].Notice.Count != 21 {
		t.Fatalf("later there are %+v", l)
	}
	// What was seen stays so while it is only counted.
	before, unseen, err := box.Standing(t.Context())
	if err != nil || !unseen {
		t.Fatalf("nothing is new: %v", err)
	}
	if err := box.See(t.Context(), []uuid.UUID{l[0].Notice.ID}); err != nil {
		t.Fatal(err)
	}
	box.Post(t.Context(), left(500))
	if after, unseen, err := box.Standing(t.Context()); err != nil || unseen || after == before {
		t.Errorf("unseen: %v, from %d to %d, %v", unseen, before, after, err)
	}

	// What it is written down with goes on without it.
	err = pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		box.PostIn(t.Context(), tx, notices.Notice{Kind: "no such kind"})
		_, err := tx.Exec(t.Context(), "UPDATE notices SET seen = true")
		return err
	})
	if err != nil {
		t.Errorf("a notice that cannot be written: %v", err)
	}
}

// Nothing of an error's own words is kept.
func TestDetailsHaveNoWords(t *testing.T) {
	t.Parallel()
	const secret = "hunter2"
	says := errors.New("run `cat diary.txt` at https://x.example/?token=" + secret)
	panics := func() (err error) {
		defer func() { err = notices.Recovered(recover()) }()
		panic(says)
	}
	for what, c := range map[string]struct {
		err  error
		want string
	}{
		"a model's": {fmt.Errorf("think: %w", &llm.Error{Kind: llm.KindLimit, Provider: "openai", Status: 429, Code: "the key " + secret, RequestID: "req_1", Err: says}),
			`{"error":"limit","provider":"openai","status":429,"request":"req_1"}`},
		"the database's": {fmt.Errorf("say: %w", &pgconn.PgError{Code: "23505", Message: secret, Detail: secret}), `{"error":"pgconn.PgError","code":"23505"}`},
		"any":            {errors.Join(fmt.Errorf("%s: %w", secret, context.DeadlineExceeded), says), `{"error":"context.deadlineExceededError"}`},
		"nobody's":       {says, `{"error":"internal"}`},
		"a panic":        {panics(), "notices_test.TestDetailsHaveNoWords.func1 (notices_test.go:"},
	} {
		raw, err := json.Marshal(notices.Of(c.err))
		if err != nil {
			t.Fatal(err)
		}
		if got := string(raw); !strings.Contains(got, c.want) || strings.Contains(got, secret) || strings.Contains(got, "diary") {
			t.Errorf("%s has %s", what, got)
		}
	}
}
