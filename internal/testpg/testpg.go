// Package testpg gives each test its own empty Postgres database.
//
// Tests that need Postgres read the admin connection URL from
// LETTERATI_TEST_DATABASE_URL and fail when it is missing, so a skipped database
// never passes for a green run. `go test -short` skips them explicitly.
//
// Applying every migration takes far longer than copying a database, so the
// migrations run once per server, into a template the tests' databases are
// copied from.
package testpg

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/db"
)

// EnvURL names the environment variable with the admin connection URL.
const EnvURL = "LETTERATI_TEST_DATABASE_URL"

const (
	templatePrefix = "letterati_template_"
	// keepTemplates is how many templates stay on a server: worktrees with
	// different migrations share one.
	keepTemplates = 8
	// templateLock is the advisory lock on the admin database. Copying a
	// template holds it shared, making and dropping templates exclusively.
	templateLock = 7880_0001
)

// Pool creates a database with every migration applied and returns a pool
// connected to it. The database is dropped when the test ends.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return open(t, true)
}

// EmptyPool is Pool without the migrations, for the tests of the migrations
// themselves.
func EmptyPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return open(t, false)
}

func open(t testing.TB, migrated bool) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Postgres; skipped with -short")
	}
	admin := os.Getenv(EnvURL)
	if admin == "" {
		t.Fatalf("%s is not set; start a test Postgres (see AGENTS.md) or run with -short", EnvURL)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connect to test postgres: %v", err)
	}
	// Closing the connection also releases its advisory locks.
	defer func() { _ = conn.Close(ctx) }()

	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "letterati_test_" + hex.EncodeToString(suffix)
	create := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if migrated {
		template, err := lockTemplate(ctx, conn, admin)
		if err != nil {
			t.Fatalf("prepare the template database: %v", err)
		}
		create += " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	}
	if _, err := conn.Exec(ctx, create); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), admin)
		if err != nil {
			t.Errorf("drop test database: %v", err)
			return
		}
		defer func() { _ = conn.Close(context.Background()) }()
		if _, err := conn.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})

	pool, err := connect(ctx, admin, name)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// connect opens a pool on the named database of the admin URL's server.
func connect(ctx context.Context, admin, name string) (*pgxpool.Pool, error) {
	u, err := url.Parse(admin)
	if err != nil {
		return nil, err
	}
	u.Path = "/" + name
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return nil, err
	}
	// All packages share one server: the connections a burst left idle go
	// back soon.
	cfg.MaxConnIdleTime, cfg.HealthCheckPeriod = time.Second, time.Second
	return pgxpool.NewWithConfig(ctx, cfg)
}

// lockTemplate returns the template for the embedded migrations, making it
// when the server has none. conn holds the shared lock afterwards, so the
// template stays until conn closes.
func lockTemplate(ctx context.Context, conn *pgx.Conn, admin string) (string, error) {
	name, err := templateName()
	if err != nil {
		return "", err
	}
	for {
		if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock_shared($1)", templateLock); err != nil {
			return "", err
		}
		ok, err := exists(ctx, conn, name)
		if err != nil || ok {
			return name, err
		}
		if _, err := conn.Exec(ctx, "SELECT pg_advisory_unlock_shared($1)", templateLock); err != nil {
			return "", err
		}
		if err := makeTemplate(ctx, conn, admin, name); err != nil {
			return "", err
		}
	}
}

// templateName depends on the migrations' names and contents, so a changed
// migration gets a template of its own.
func templateName() (string, error) {
	files, err := fs.Glob(db.Migrations(), "*.sql")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, f := range files {
		body, err := fs.ReadFile(db.Migrations(), f)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(body)
		h.Write([]byte(f + "\x00"))
		h.Write(sum[:])
	}
	return templatePrefix + hex.EncodeToString(h.Sum(nil)[:8]), nil
}

func exists(ctx context.Context, conn *pgx.Conn, name string) (bool, error) {
	var ok bool
	err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&ok)
	return ok, err
}

// makeTemplate migrates a database under another name and renames it when it
// is complete, so an interrupted run leaves no half-made template.
func makeTemplate(ctx context.Context, conn *pgx.Conn, admin, name string) (err error) {
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", templateLock); err != nil {
		return err
	}
	defer func() {
		_, unlockErr := conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", templateLock)
		err = errors.Join(err, unlockErr)
	}()
	// Another process may have made it while this one waited for the lock.
	if ok, err := exists(ctx, conn, name); err != nil || ok {
		return err
	}
	const draft = "letterati_draft_template"
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+draft+" WITH (FORCE)"); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+draft); err != nil {
		return err
	}
	pool, err := connect(ctx, admin, draft)
	if err != nil {
		return err
	}
	_, err = db.Migrate(ctx, pool, slog.New(slog.DiscardHandler))
	pool.Close()
	if err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "ALTER DATABASE "+draft+" RENAME TO "+pgx.Identifier{name}.Sanitize()); err != nil {
		return err
	}
	return dropOldTemplates(ctx, conn)
}

// dropOldTemplates keeps the newest templates. A run that still needs a
// dropped one makes it again.
func dropOldTemplates(ctx context.Context, conn *pgx.Conn) error {
	rows, err := conn.Query(ctx,
		"SELECT datname FROM pg_database WHERE starts_with(datname, $1) ORDER BY oid DESC OFFSET $2", templatePrefix, keepTemplates)
	if err != nil {
		return err
	}
	old, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, name := range old {
		if _, err := conn.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
			return err
		}
	}
	return nil
}
