package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"

	mcpv1 "github.com/letterati/letterati/rpc/letterati/space/mcp/v1"
	"github.com/letterati/letterati/rpc/letterati/space/mcp/v1/mcpv1connect"
)

// protocols are the versions of MCP in which what is used here is the same,
// the latest first. A program that wants another is offered that one. The one of
// 2025-03-26 is left out: with it, several requests may come in one.
var protocols = []string{"2025-11-25", "2025-06-18", "2024-11-05"}

const (
	// maxLine is how long one line of a program's may be.
	maxLine = 16 << 20
	// spare is what is left of a call's time for the daemon's answer.
	spare = time.Second
	// tryAgain comes before looking for a daemon that is away: it is being
	// replaced, or the core starts it again.
	tryAgain = 100 * time.Millisecond
)

// The errors JSON-RPC has numbers for.
const (
	rpcParse   = -32700
	rpcMethod  = -32601
	rpcInvalid = -32602
)

// mcp is an MCP server for the program that started it, until its input ends.
// It has no words of its own: the core has written them in the file in dir.
type mcp struct {
	tools  Tools
	client mcpv1connect.CallServiceClient

	mu  sync.Mutex // for what follows
	out io.Writer
	// under way are the calls, by the program's own id.
	underWay map[string]context.CancelFunc
}

// errAway means that no daemon listens: what was to be said was not.
var errAway = errors.New("the daemon does not listen")

func serveMCP(dir processDir, in io.Reader, out io.Writer) error {
	s := &mcp{out: out, underWay: map[string]context.CancelFunc{}}
	if ok, err := readJSON(dir.tools(), &s.tools); err != nil || !ok {
		return fmt.Errorf("read the tools: %w", errors.Join(err, errors.New("missing or broken")))
	}
	// The daemon that kept the process keeps its socket beside it.
	root := filepath.Dir(filepath.Dir(string(dir)))
	socket := layout{root: root}.socket()
	s.client = mcpv1connect.NewCallServiceClient(&http.Client{Transport: &http.Transport{
		// A connection for each call: one from before may lead to a daemon that
		// is gone, and then nobody knows whether it had the call.
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", errAway, err)
			}
			return c, nil
		},
	}}, "http://space")

	ctx, cancel := context.WithCancel(context.Background())
	var calls sync.WaitGroup
	defer calls.Wait()
	defer cancel()
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, maxLine)
	for lines.Scan() {
		if len(bytes.TrimSpace(lines.Bytes())) > 0 {
			s.line(ctx, &calls, lines.Bytes())
		}
	}
	return lines.Err()
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		ProtocolVersion string          `json:"protocolVersion"`
		Name            string          `json:"name"`
		Arguments       json.RawMessage `json:"arguments"`
		RequestID       json.RawMessage `json:"requestId"`
	} `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *mcp) line(ctx context.Context, calls *sync.WaitGroup, line []byte) {
	var m rpcRequest
	if err := json.Unmarshal(line, &m); err != nil {
		code := rpcParse
		if json.Valid(line) {
			code = rpcInvalid
		}
		s.refuse(m.ID, code, "not understood")
		return
	}
	switch m.Method {
	case "initialize":
		version := m.Params.ProtocolVersion
		if !slices.Contains(protocols, version) {
			version = protocols[0]
		}
		s.answer(m.ID, map[string]any{
			"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "letterati", "version": "1"},
		})
	case "ping":
		s.answer(m.ID, map[string]any{})
	case "tools/list":
		s.answer(m.ID, map[string]any{"tools": s.tools.List})
	case "tools/call":
		if m.ID == nil {
			return
		}
		ctx, cancel := context.WithCancel(ctx)
		key := string(m.ID)
		s.mu.Lock()
		s.underWay[key] = cancel
		s.mu.Unlock()
		calls.Go(func() {
			defer cancel()
			text, failed := s.call(ctx, m.Params.Name, m.Params.Arguments)
			s.mu.Lock()
			delete(s.underWay, key)
			s.mu.Unlock()
			if ctx.Err() == nil { // else nobody wants to know
				s.answer(m.ID, map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": failed})
			}
		})
	case "notifications/cancelled":
		s.mu.Lock()
		defer s.mu.Unlock()
		if cancel := s.underWay[string(m.Params.RequestID)]; cancel != nil {
			cancel()
		}
	default:
		s.refuse(m.ID, rpcMethod, "no such method")
	}
}

// call has the core do something, and returns what came of it. While there is
// time it is tried again, under the same id, so that it is done once at most.
func (s *mcp) call(ctx context.Context, tool string, arguments json.RawMessage) (text string, failed bool) {
	if len(arguments) > MaxArguments {
		return s.tools.TooLong, true
	}
	wait := time.Duration(s.tools.WaitMS) * time.Millisecond
	unheard := time.Now().Add(wait)
	if SendsFiles(arguments) {
		wait = max(wait, time.Duration(s.tools.FilesWaitMS)*time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	id, sent := uuid.NewString(), false
	for {
		until, _ := ctx.Deadline()
		res, err := s.client.Call(ctx, connect.NewRequest(&mcpv1.CallRequest{
			Credential: s.tools.Credential, Id: id, Tool: tool, Arguments: arguments, Wait: durationpb.New(max(time.Until(until)-spare, time.Millisecond)),
		}))
		if err == nil {
			return res.Msg.GetText(), res.Msg.GetFailed()
		}
		over := false
		if connect.IsWireError(err) {
			// The daemon has said how it ended.
			over = true
			code := connect.CodeOf(err)
			sent = sent || code != connect.CodeUnavailable && code != connect.CodeResourceExhausted
		} else if !errors.Is(err, errAway) {
			sent = true
		}
		select {
		case <-ctx.Done():
		case <-time.After(tryAgain):
		}
		over = over || ctx.Err() != nil || !sent && time.Now().After(unheard)
		if over && sent {
			return s.tools.Unknown, true
		}
		if over {
			return s.tools.Unreached, true
		}
	}
}

func (s *mcp) answer(id json.RawMessage, result any) {
	if id != nil { // a notification has none and wants no answer
		s.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
}

func (s *mcp) refuse(id json.RawMessage, code int, why string) {
	if id != nil || code == rpcParse {
		s.write(map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{code, why}})
	}
}

func (s *mcp) write(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return // the list in the file is broken, which the core wrote
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.out.Write(append(b, '\n'))
}
