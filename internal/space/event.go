package space

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// settleWait is how long the core has to write down one event and to say so.
const settleWait = 30 * time.Second

// ProgramEvent is what a program in a Space left for an agent with
// `letterati event`. As with Asked, only the Space is certain.
type ProgramEvent struct {
	Space uuid.UUID
	// ID is the same when the event comes again, since nobody knew whether it had been
	// taken.
	ID                  string
	Agent, Conversation string
	Text                string
	// At is when it was left. Where the core was away then, Kept is set, and At is what
	// the machine's clock said.
	At   time.Time
	Kept bool
}

// OnEvent says who writes the events down. The text it returns says why the agent does
// not get one, for whoever left it. After an error the event comes again; the error is
// logged, and must hold nothing of what was said.
func (m *Manager) OnEvent(f func(context.Context, ProgramEvent) (refused string, err error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onEvent = f
}

// collect takes the events that programs leave in a Space, one after another, for as
// long as it is connected. Each stays there until the core has it.
func (m *Manager) collect(ctx context.Context, id uuid.UUID, c *connection) {
	for ctx.Err() == nil {
		err := m.follow(ctx, id, c)
		select {
		case <-ctx.Done():
			return
		case <-c.access.done():
			return
		default:
		}
		if broken(err) {
			c.check()
		} else {
			m.o.Log.Warn("take the events of a space", "space", id, "err", err)
		}
		_ = clock.Sleep(ctx, m.o.Clock, firstRetry)
	}
}

func (m *Manager) follow(ctx context.Context, id uuid.UUID, c *connection) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.client.FollowEvents(ctx, connect.NewRequest(&spacev1.FollowEventsRequest{}))
	if err != nil {
		return err
	}
	defer func() { _ = stream.Close() }()
	for stream.Receive() {
		if e := stream.Msg().GetEvent(); e != nil {
			if err := m.settle(ctx, id, c, e); err != nil {
				return err
			}
		}
	}
	if err := stream.Err(); err != nil {
		return err
	}
	return errCutOff
}

func (m *Manager) settle(ctx context.Context, id uuid.UUID, c *connection, e *spacev1.ProgramEvent) error {
	ctx, cancel := context.WithTimeout(ctx, settleWait)
	defer cancel()
	m.mu.Lock()
	f := m.onEvent
	m.mu.Unlock()
	if f == nil {
		return errors.New("nobody takes the events")
	}
	one := ProgramEvent{
		Space: id, ID: e.GetId(), Agent: say(e.GetAgent(), maxWord), Conversation: say(e.GetConversation(), maxWord),
		Text: strings.TrimSpace(Clean(e.GetText())), At: m.o.Clock.Now(), Kept: e.GetKept(),
	}
	if !idPattern.MatchString(one.ID) || one.Text == "" || len(e.GetText()) > daemon.MaxEvent {
		return errors.New("an event that makes no sense") // the daemon sends none
	}
	if at := e.GetOccurredAt(); one.Kept && at.IsValid() && at.AsTime().Before(one.At) {
		one.At = at.AsTime()
	}
	refused, err := func() (refused string, err error) {
		defer func() {
			if p := recover(); p != nil {
				// p may hold some of what was said.
				err = fmt.Errorf("panic: %T\n%s", p, debug.Stack())
			}
		}()
		return f(ctx, one)
	}()
	if err != nil {
		return err
	}
	_, err = c.client.SettleEvent(ctx, connect.NewRequest(&spacev1.SettleEventRequest{Id: one.ID, Refused: refused}))
	return err
}
