package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// server is an MCP server it was given, which it started. nil has no tools.
type server struct {
	name  string
	tools []string
	// eager are those that say themselves that they are to be there from the
	// start, which is Antigravity's way.
	eager []string

	mu      sync.Mutex
	in      io.Writer
	asked   int
	waiting map[int]chan serverAnswer
	gone    bool
}

type serverAnswer struct {
	Result struct {
		Tools []struct {
			Name string `json:"name"`
			Meta struct {
				Always bool `json:"antigravity/alwaysLoad"`
			} `json:"_meta"`
		} `json:"tools"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Failed bool `json:"isError"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// serverConfig is one as the programs are told of it.
type serverConfig struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	// Always is Claude Code's, Omit and Approval are Codex's way to have the
	// tools there from the start and without being asked.
	Always   bool     `json:"alwaysLoad"`
	Omit     []string `json:"omit_tools_from"`
	Approval string   `json:"default_tools_approval_mode"`
}

// serve starts the first of the servers, and says hello as the programs do.
// One that does not answer soon has no tools for as long as it lives.
func serve(all map[string]serverConfig) *server {
	for name, c := range all {
		cmd := exec.CommandContext(context.Background(), c.Command, c.Args...) //nolint:gosec // it is told to
		cmd.Stderr = os.Stderr
		in, err := cmd.StdinPipe()
		if err != nil {
			return nil
		}
		out, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			return nil
		}
		s := &server{name: name, in: in, waiting: map[int]chan serverAnswer{}}
		go s.read(out)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := s.ask(ctx, "initialize", obj{"protocolVersion": "2025-06-18", "capabilities": obj{}, "clientInfo": obj{"name": "fake", "version": "1"}}); err != nil {
			return nil
		}
		s.write(obj{"jsonrpc": "2.0", "method": "notifications/initialized"})
		list, err := s.ask(ctx, "tools/list", obj{})
		if err != nil {
			return nil
		}
		for _, t := range list.Result.Tools {
			s.tools = append(s.tools, t.Name)
			if t.Meta.Always {
				s.eager = append(s.eager, t.Name)
			}
		}
		return s
	}
	return nil
}

func (s *server) read(out io.Reader) {
	r := bufio.NewReader(out)
	for {
		line, err := r.ReadBytes('\n')
		var a struct {
			ID int `json:"id"`
			serverAnswer
		}
		s.mu.Lock()
		if json.Unmarshal(line, &a) == nil && s.waiting[a.ID] != nil {
			s.waiting[a.ID] <- a.serverAnswer
			delete(s.waiting, a.ID)
		}
		if err != nil {
			s.gone = true
			for _, ch := range s.waiting {
				close(ch)
			}
			s.waiting = nil
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}
}

func (s *server) write(line obj) {
	b, _ := json.Marshal(line)
	_, _ = s.in.Write(append(b, '\n'))
}

func (s *server) ask(ctx context.Context, method string, params obj) (serverAnswer, error) {
	s.mu.Lock()
	if s.gone {
		s.mu.Unlock()
		return serverAnswer{}, errors.New("the server has ended")
	}
	s.asked++
	id, ch := s.asked, make(chan serverAnswer, 1)
	s.waiting[id] = ch
	s.write(obj{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	s.mu.Unlock()
	select {
	case a, ok := <-ch:
		if !ok {
			return a, errors.New("the server has ended")
		}
		if a.Error != nil {
			return a, errors.New(a.Error.Message)
		}
		return a, nil
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.waiting, id)
		s.write(obj{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": obj{"requestId": id}})
		s.mu.Unlock()
		return serverAnswer{}, ctx.Err()
	}
}

// call uses a tool, and returns what it says and whether it failed.
func (s *server) call(ctx context.Context, name string, arguments json.RawMessage) (string, bool) {
	if s == nil {
		return "there is no tool " + name, true
	}
	a, err := s.ask(ctx, "tools/call", obj{"name": name, "arguments": arguments})
	if err != nil {
		return err.Error(), true
	}
	var text strings.Builder
	for _, c := range a.Result.Content {
		text.WriteString(c.Text)
	}
	return text.String(), a.Result.Failed
}

// has are the names of its tools.
func (s *server) has() string {
	if s == nil || len(s.tools) == 0 {
		return "no tools"
	}
	return strings.Join(s.tools, ", ")
}

// arguments are those written in an instruction; none is an empty object.
func arguments(text string) json.RawMessage {
	if !json.Valid([]byte(text)) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(text)
}
