package db_test

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3/lock"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/testpg"
)

func TestMigrateTwice(t *testing.T) {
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
