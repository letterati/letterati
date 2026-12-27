package space

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

const (
	// callsAtOnce is how many calls from one Space are dealt with at a time.
	// The daemon holds the others, up to a number of its own.
	callsAtOnce = 8
	// CallWait is how long a call may take, all in all, and FilesCallWait how
	// long one that sends files.
	CallWait      = 30 * time.Second
	FilesCallWait = 10 * time.Minute
	// maxCredential and maxCallID bound what comes with a call.
	maxCredential = 200
	maxCallID     = 64
)

// Call is a call of a tool by a program in a Space that was given one with
// ToolsCommand. The daemon only passes it on, and nothing of it is to be
// trusted: whoever deals with it finds out by the credential whose it is.
type Call struct {
	Space      uuid.UUID
	Credential string
	// ID is the same when the same call comes again: its answer was lost.
	ID        string
	Tool      string
	Arguments json.RawMessage
}

// Answer is what the program is told. Failed says that nothing was done.
type Answer struct {
	Text   string
	Failed bool
	// Paths are the files that were written for `letterati`, as it and whoever deals with
	// the subcommand have settled. Nobody else is told of them.
	Paths []string
}

// Asked is what an agent or a program of its asks for with the command
// `letterati`. The Space is the one the connection leads to. All the rest is what
// was said there, and nothing of it is to be trusted: whoever deals with it finds
// out whether that agent may use the Space at all (internal/command).
type Asked struct {
	Space uuid.UUID
	// ID is another one each time.
	ID string
	// Agent is a handle or a name, and Conversation an id; both may be empty.
	Agent, Conversation string
	// Command is the subcommand, and Arguments are JSON, if it kept to that.
	Command   string
	Arguments json.RawMessage
}

// ToolsCommand is a program that gives the tools described in Command.Tools to
// whatever starts it, over MCP on its standard input and output, and its
// arguments. It is for the command with this id, for as long as that runs.
func (a Agent) ToolsCommand(ctx context.Context, space uuid.UUID, process string) ([]string, error) {
	if err := a.check(ctx, space, ""); err != nil {
		return nil, err
	}
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	if mc := a.m.machines[space]; mc != nil && mc.live.info != nil {
		return daemon.ToolsCommand(mc.live.info.Home, process), nil
	}
	return nil, ErrNotConnected
}

// Tools describes them for Command.Tools.
func Tools(t daemon.Tools) ([]byte, error) {
	t.WaitMS, t.FilesWaitMS = CallWait.Milliseconds(), FilesCallWait.Milliseconds()
	return json.Marshal(t)
}

// OnCall says who deals with the calls. An error is not told to the program: it
// hears that nobody knows what came of the call. It is logged, and must hold
// nothing of what was said.
func (m *Manager) OnCall(f func(context.Context, Call) (Answer, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onCall = f
}

// OnAsked says who deals with what `letterati` asks for. It is given each of these
// once at most. With an error, the command hears that nobody knows whether it was
// done; the error is logged, and must hold nothing of what was said.
func (m *Manager) OnAsked(f func(context.Context, Asked) (Answer, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onAsked = f
}

// listen takes the calls that come from a Space for as long as it is
// connected.
func (m *Manager) listen(ctx context.Context, id uuid.UUID, c *connection) {
	var all sync.WaitGroup
	defer all.Wait()
	room := make(chan struct{}, callsAtOnce)
	for ctx.Err() == nil {
		stream, err := c.client.TakeCalls(ctx, connect.NewRequest(&spacev1.TakeCallsRequest{}))
		if err == nil {
			for stream.Receive() {
				call := stream.Msg()
				select {
				case room <- struct{}{}:
				case <-ctx.Done():
					continue
				}
				all.Go(func() {
					defer func() { <-room }()
					m.answer(ctx, id, c, call)
				})
			}
			err = stream.Err()
			_ = stream.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-c.access.done():
			return
		default:
		}
		// The daemon is gone, or somebody else there took the calls. What is
		// waiting comes again.
		if broken(err) {
			c.check()
		}
		_ = clock.Sleep(ctx, m.o.Clock, firstRetry)
	}
}

// answer deals with one call. Whoever broke in there could ask anything, but
// not have the core fail for others.
func (m *Manager) answer(ctx context.Context, id uuid.UUID, c *connection, call *spacev1.TakeCallsResponse) {
	asked := call.GetCommand() != ""
	wait := CallWait
	if asked {
		wait = daemon.AskWait(call.GetCommand())
	} else if len(call.GetArguments()) <= daemon.MaxArguments && daemon.SendsFiles(call.GetArguments()) {
		wait = FilesCallWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	m.mu.Lock()
	onCall, onAsked := m.onCall, m.onAsked
	m.mu.Unlock()
	if len(call.GetCredential()) > maxCredential || len(call.GetId()) > maxCallID || len(call.GetArguments()) > daemon.MaxArguments ||
		asked && onAsked == nil || !asked && onCall == nil {
		return
	}
	a, err := func() (a Answer, err error) {
		defer func() {
			if p := recover(); p != nil {
				// p may hold some of what was said.
				err = fmt.Errorf("panic: %T\n%s", p, debug.Stack())
			}
		}()
		if asked {
			return onAsked(ctx, Asked{
				Space: id, ID: call.GetId(), Agent: say(call.GetAgent(), maxWord), Conversation: say(call.GetConversation(), maxWord),
				Command: say(call.GetCommand(), maxWord), Arguments: call.GetArguments(),
			})
		}
		return onCall(ctx, Call{Space: id, Credential: call.GetCredential(), ID: call.GetId(), Tool: call.GetTool(), Arguments: call.GetArguments()})
	}()
	answer := &spacev1.AnswerCallRequest{Ref: call.GetRef(), Text: a.Text, Failed: a.Failed, Paths: a.Paths}
	if err != nil {
		if ctx.Err() == nil {
			m.o.Log.Warn("a call from a space was not answered", "space", id, "err", err)
		}
		if !asked {
			return
		}
		answer.Text, answer.Failed, answer.Paths, answer.Unknown = "", false, nil, true
	}
	if _, err := c.client.AnswerCall(ctx, connect.NewRequest(answer)); err != nil && ctx.Err() == nil {
		m.o.Log.Warn("a call from a space was not answered", "space", id, "err", err)
	}
}
