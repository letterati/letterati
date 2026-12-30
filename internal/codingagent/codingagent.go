// Package codingagent works with coding agents: programs such as Codex,
// Claude Code, Antigravity and Pi that run in a Space, each in a room with the user.
//
// The program runs there as an ordinary process with its input kept open, and
// what it prints is appended to a file. The Host follows that file, has a
// driver (package driver) make sense of each line, and writes down in one
// transaction what came of it, how far it has read and what the driver knows.
// So a core that is killed reads on where it was, and the program never
// notices. What is written to the program comes after the transaction. It may
// get lost there, and then the driver finds it unanswered: the Host ends the
// process and begins another, which goes on with the same session and is told
// again what the first did not take.
//
// It has tools of the core's for its room, which come to the Host by way of the
// Space's daemon (tools.go).
//
// What a program prints is cleaned and cut before it is kept (step.go), and
// never logged.
package codingagent

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

const (
	// lookEvery is how often it looks for something to do though nothing rang,
	// in case a ring got lost with the database.
	lookEvery = 30 * time.Second
	// pause comes before trying again what failed.
	pause = 5 * time.Second
)

// Options configures a Host.
type Options struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Log    *slog.Logger
	Bell   *bell.Bell
	Spaces *space.Manager
	Rooms  *rooms.Store
	// Files keeps what is sent along with messages.
	Files *files.Store
	// Live receives ephemeral streaming updates while a program thinks, speaks
	// or runs commands; nil disables live previews.
	Live *live.Hub
	// Drivers are the programs there are, by vendor, as in the database.
	Drivers map[string]driver.Driver
}

// Host looks after the coding agents.
type Host struct {
	Options
	looks    looks
	accounts accounts
	codes    codes
	// self tells this core from the ones before it.
	self uuid.UUID
}

// New returns a Host; Run does what there is to do.
func New(o Options) *Host {
	h := &Host{Options: o, self: uuid.New()}
	o.Spaces.OnCall(h.call)
	return h
}

// Run gives each coding agent that has anything to do a goroutine of its own
// until ctx ends. The programs go on without it.
func (h *Host) Run(ctx context.Context) {
	var (
		all   sync.WaitGroup
		mu    sync.Mutex
		doing = map[uuid.UUID]bool{}
		// rested has something in it when one had nothing left to do. Something
		// may have come for it right then.
		rested = make(chan struct{}, 1)
	)
	defer all.Wait()
	for ctx.Err() == nil {
		ring := h.Bell.Next()
		due, err := dbq.New(h.Pool).ListCodingDue(ctx)
		if err != nil && ctx.Err() == nil {
			h.Log.Error("list the coding agents with something to do", "err", err)
		}
		for _, id := range due {
			mu.Lock()
			found := doing[id]
			doing[id] = true
			mu.Unlock()
			if found {
				continue
			}
			all.Go(func() {
				h.insist(ctx, id)
				mu.Lock()
				delete(doing, id)
				mu.Unlock()
				tick(rested)
			})
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-rested:
		case <-h.Clock.After(lookEvery):
		}
	}
}

// insist looks after one until it has nothing to do. Whatever fails, it begins
// again with what the database says.
func (h *Host) insist(ctx context.Context, id uuid.UUID) {
	for ctx.Err() == nil {
		err := h.safely(ctx, id)
		if err == nil || ctx.Err() != nil {
			return
		}
		h.Log.Error("look after a coding agent", "coding_agent", id, "err", err)
		_ = clock.Sleep(ctx, h.Clock, pause)
	}
}

func (h *Host) safely(ctx context.Context, id uuid.UUID) (err error) {
	defer func() {
		if p := recover(); p != nil {
			// p may hold some of what the program printed.
			err = fmt.Errorf("panic: %T\n%s", p, debug.Stack())
		}
	}()
	w := &worker{Host: h, id: id, as: h.Spaces.ForCoding(id)}
	defer h.Live.ClearAuthor(id)
	defer w.detach()
	ctx, over := context.WithCancel(ctx)
	defer w.moving.Wait()
	defer over()
	return w.run(ctx)
}
