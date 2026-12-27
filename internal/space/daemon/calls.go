package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	mcpv1 "github.com/letterati/letterati/rpc/letterati/space/mcp/v1"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// Tools is what `letterati-spaced mcp` knows of the tools it has, in the file
// beside the command that starts it. It is all there from the start: a program
// asks for the list once, right when it starts, and would do without the tools
// if the core was away just then. A later build may read what an earlier one
// was given, so it is only ever added to.
type Tools struct {
	// Credential shows the core whose calls these are.
	Credential string `json:"credential"`
	// List is the answer to tools/list: an array of tools as MCP has them.
	List json.RawMessage `json:"list"`
	// Unreached is what a call is answered with that the core never had,
	// Unknown when nobody can say whether it was done, and TooLong when it was
	// not even tried.
	Unreached string `json:"unreached"`
	Unknown   string `json:"unknown"`
	TooLong   string `json:"too_long"`
	// WaitMS is how long a call may take, and FilesWaitMS the same for one that
	// sends files: they are fetched first. So long it only waits for a core that
	// has the call.
	WaitMS      int64 `json:"wait_ms"`
	FilesWaitMS int64 `json:"files_wait_ms"`
}

// SendsFiles reports whether a call does, by its arguments.
func SendsFiles(arguments []byte) bool {
	var a struct {
		Files []json.RawMessage `json:"files"`
	}
	return json.Unmarshal(arguments, &a) == nil && len(a.Files) > 0
}

const (
	// maxCalls is how many calls may wait at once.
	maxCalls = 32
	// MaxArguments is how much one may bring, in bytes.
	MaxArguments = 512 << 10
	// maxUnheard is the longest that one waits here for the core to take it, and
	// maxWait for the answer.
	maxUnheard = 30 * time.Second
	maxWait    = 15 * time.Minute
	// askUnheard is the same for what `letterati` asks: long enough for a daemon
	// that has just been replaced to be found again, and no longer, since whoever
	// asked decides whether to try once more.
	askUnheard = 2 * time.Second
)

// ToolsCommand is the program that has the tools of a process, for whatever
// that starts, and its arguments. home is the home directory there. It stays
// right when the daemon is replaced: the program's file is a link to the
// latest.
func ToolsCommand(home, id string) []string {
	l := layout{home: home, root: filepath.Join(home, Directory)}
	return []string{l.program(), "mcp", string(l.process(id))}
}

// calls are those that wait for the core.
type calls struct {
	mu      sync.Mutex
	waiting []*call // as they came
	taker   int     // the latest stream
	changed chan struct{}
}

type call struct {
	*spacev1.TakeCallsResponse
	taken  int // by which stream it was sent last; 0 for none
	answer chan *spacev1.AnswerCallRequest
	// lost is for one that is sent once at most, as what `letterati` asks for is:
	// it is closed when the stream that was sent it is over. It is nil for others.
	lost chan struct{}
}

func newCalls() *calls { return &calls{changed: make(chan struct{})} }

// change is called with mu held.
func (c *calls) change() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *calls) add(one *call) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.waiting) >= maxCalls {
		return false
	}
	c.waiting = append(c.waiting, one)
	c.change()
	return true
}

// remove makes sure that a call is not sent from now on, and says whether it
// has been.
func (c *calls) remove(one *call) (taken bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waiting = slices.DeleteFunc(c.waiting, func(o *call) bool { return o == one })
	return one.taken != 0
}

func (c *calls) heard(one *call) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return one.taken != 0
}

// next is a call that the stream has not been sent, or nil. last says that
// another stream has taken over.
func (c *calls) next(taker int) (one *call, changed <-chan struct{}, last bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taker != taker {
		return nil, nil, true
	}
	for _, o := range c.waiting {
		if o.taken == 0 || o.taken != taker && o.lost == nil {
			o.taken = taker
			return o, nil, false
		}
	}
	return nil, c.changed, false
}

// lose ends what a stream was sent that is sent once, now that the stream is over.
func (c *calls) lose(taker int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waiting = slices.DeleteFunc(c.waiting, func(o *call) bool {
		if o.lost == nil || o.taken != taker {
			return false
		}
		close(o.lost)
		return true
	})
}

// Call implements CallService, for `letterati-spaced mcp`.
func (s *service) Call(ctx context.Context, req *connect.Request[mcpv1.CallRequest]) (*connect.Response[mcpv1.CallResponse], error) {
	m := req.Msg
	a, err := s.await(ctx, &call{TakeCallsResponse: &spacev1.TakeCallsResponse{
		Credential: m.GetCredential(), Id: m.GetId(), Tool: m.GetTool(), Arguments: m.GetArguments(),
	}}, maxUnheard, m.GetWait().AsDuration())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&mcpv1.CallResponse{Text: a.GetText(), Failed: a.GetFailed()}), nil
}

// Ask implements CallService, for `letterati`.
func (s *service) Ask(ctx context.Context, req *connect.Request[mcpv1.AskRequest]) (*connect.Response[mcpv1.AskResponse], error) {
	m := req.Msg
	if m.GetCommand() == "" {
		return nil, invalid("no subcommand")
	}
	a, err := s.await(ctx, &call{TakeCallsResponse: &spacev1.TakeCallsResponse{
		Id: m.GetId(), Command: m.GetCommand(), Arguments: m.GetArguments(), Agent: m.GetAgent(), Conversation: m.GetConversation(),
	}, lost: make(chan struct{})}, askUnheard, m.GetWait().AsDuration())
	if err != nil {
		return nil, err
	}
	res := &mcpv1.AskResponse{Outcome: mcpv1.AskResponse_OUTCOME_DONE, Text: a.GetText(), Paths: a.GetPaths()}
	switch {
	case a.GetUnknown():
		res.Outcome = mcpv1.AskResponse_OUTCOME_UNSPECIFIED
	case a.GetFailed():
		res.Outcome = mcpv1.AskResponse_OUTCOME_NOT_DONE
	}
	return connect.NewResponse(res), nil
}

// await hands a call to the core and waits for the answer. A core has until
// unheard to take it.
func (s *service) await(ctx context.Context, one *call, unheard, wait time.Duration) (*spacev1.AnswerCallRequest, error) {
	if wait <= 0 || wait > maxWait {
		wait = maxWait
	}
	one.Ref, one.answer = uuid.NewString(), make(chan *spacev1.AnswerCallRequest, 1)
	if !s.calls.add(one) {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("too many calls wait already"))
	}
	defer s.calls.remove(one)
	unheard = min(wait, unheard)
	for _, wait := range []time.Duration{unheard, wait - unheard} {
		select {
		case a := <-one.answer:
			return a, nil
		case <-one.lost:
			select {
			case a := <-one.answer: // it came first
				return a, nil
			default:
			}
			return nil, connect.NewError(connect.CodeAborted, errors.New("the connection broke before the core answered"))
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		if !s.calls.heard(one) {
			break
		}
	}
	if !s.calls.remove(one) {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the core does not listen"))
	}
	select {
	case a := <-one.answer:
		return a, nil
	default:
		return nil, connect.NewError(connect.CodeDeadlineExceeded, errors.New("the core did not answer"))
	}
}

func (s *service) TakeCalls(ctx context.Context, _ *connect.Request[spacev1.TakeCallsRequest], stream *connect.ServerStream[spacev1.TakeCallsResponse]) error {
	c := s.calls
	c.mu.Lock()
	c.taker++
	me := c.taker
	c.change()
	c.mu.Unlock()
	defer c.lose(me)
	for {
		one, changed, last := c.next(me)
		switch {
		case last:
			return connect.NewError(connect.CodeAborted, errors.New("another stream takes the calls"))
		case one != nil:
			if err := stream.Send(one.TakeCallsResponse); err != nil {
				return err
			}
		default:
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-changed:
			}
		}
	}
}

func (s *service) AnswerCall(_ context.Context, req *connect.Request[spacev1.AnswerCallRequest]) (*connect.Response[spacev1.AnswerCallResponse], error) {
	s.calls.mu.Lock()
	defer s.calls.mu.Unlock()
	for _, o := range s.calls.waiting {
		if o.GetRef() == req.Msg.GetRef() {
			select {
			case o.answer <- req.Msg:
			default: // it has one: the core was given it twice
			}
		}
	}
	return connect.NewResponse(&spacev1.AnswerCallResponse{}), nil
}
