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
