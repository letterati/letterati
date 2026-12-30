package script

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// tools are functions for a program, with what was called.
type tools struct {
	mu   sync.Mutex
	made []string
}

func (t *tools) do(_ context.Context, c Call) (Answer, error) {
	t.mu.Lock()
	t.made = append(t.made, c.Name+string(c.Args))
	t.mu.Unlock()
	switch {
	case c.Name == "breaks":
		return Answer{}, errors.New("the database is gone")
	case strings.Contains(string(c.Args), "none"):
		return Answer{Value: json.RawMessage(`{"error":"room_not_found","room":"none"}`), Failed: true}, nil
	}
	return Answer{Value: json.RawMessage(`{"rooms":[{"id":"room_1","topic":"Moving"},{"id":"room_2","topic":"Tea"}],"before":null}`)}, nil
}

func (t *tools) run(code string) (Result, error) {
	return Run(context.Background(), Program{Code: code, Do: t.do, Functions: []Function{
		{Name: "rooms"}, {Name: "archive", Params: []string{"room"}, Alone: true}, {Name: "breaks"},
	}})
}

func TestRun(t *testing.T) {
	const missing = `{"error":"room_not_found","room":"none"}`
	for name, c := range map[string]struct {
		code, returned, printed string
		problem                 *Problem
		made                    []string
	}{
		"each of many": {
			code:     "const { rooms: all } = await rooms();\nfor (const r of all.filter((r) => r.topic !== 'Tea')) await archive({ room: r.id });\nreturn all.map((r) => r.topic)",
			returned: `["Moving","Tea"]`, made: []string{"rooms{}", `archive{"room":"room_1"}`},
		},
		"TypeScript, printed, and nothing returned": {code: "const n: number = 2 as number;\nconsole.log('n', n, { n }, new Set([n]))", printed: `n 2 {"n":2} [2]`},
		"a failure that it sees to":                 {code: "try { await archive({ room: 'none' }) } catch (e) { return e.error + e.room }", returned: "room_not_foundnone", made: []string{`archive{"room":"none"}`}},
		"a failure that it does not": {
			code:    "await archive({ room: 'room_1' });\nawait archive({ room: 'none' });\nawait archive({ room: 'room_2' });",
			made:    []string{`archive{"room":"room_1"}`, `archive{"room":"none"}`},
			problem: &Problem{Kind: Failed, Line: 2, Function: "archive", Answer: json.RawMessage(missing), Message: "Error: archive: " + missing},
		},
		"nothing waited for, in order": {
			code: "['room_1', 'room_2', 'room_3'].forEach(async (room) => { await archive({ room }); await archive({ room: room + ' again' }); });\nreturn 1", returned: "1",
			made: []string{`archive{"room":"room_1"}`, `archive{"room":"room_2"}`, `archive{"room":"room_3"}`,
				`archive{"room":"room_1 again"}`, `archive{"room":"room_2 again"}`, `archive{"room":"room_3 again"}`},
		},
		"a failure that nobody waited for": {
			code: "archive({ room: 'none' });\nreturn 'done'", made: []string{`archive{"room":"none"}`},
			problem: &Problem{Kind: Failed, Line: 1, Function: "archive", Answer: json.RawMessage(missing), Message: "Error: archive: " + missing},
		},
		"a parameter that there is not": {code: "await archive({ id: 'room_1' })", problem: &Problem{Kind: Exception, Line: 1, Message: "TypeError: archive takes one object, { room }, and no id"}},
		"a field that there is not": {
			code: "const all = await rooms();\nreturn all.rooms[0].name", made: []string{"rooms{}"},
			problem: &Problem{Kind: Exception, Line: 2, Message: "TypeError: one of rooms has no name, but id, topic"},
		},
		"a function that there is not": {code: "await say({ text: 'Hello' })", problem: &Problem{Kind: Exception, Line: 1, Unknown: true, Message: "ReferenceError: say is not defined"}},
		"what cannot be read":          {code: "return 1;\nconst = 2", problem: &Problem{Kind: Syntax, Line: 2, Message: "Unexpected token '='"}},
		"nothing outside":              {code: "return [typeof fetch, typeof require, typeof process, typeof call].join()", returned: "undefined,undefined,undefined,undefined"},
		"what never comes":             {code: "await new Promise(() => {})", problem: &Problem{Kind: Unending}},
		"too much memory":              {code: "const all = []; for (;;) all.push('x'.repeat(1000) + all.length)", problem: &Problem{Kind: Memory}},
	} {
		t.Run(name, func(t *testing.T) {
			var has tools
			got, err := has.run(c.code)
			if err != nil {
				t.Fatal(err)
			}
			returned := ""
			if got.Returned != nil {
				returned = *got.Returned
			}
			if returned != c.returned || got.Printed != c.printed {
				t.Errorf("returned %q and printed %q, want %q and %q", returned, got.Printed, c.returned, c.printed)
			}
			if a, b := fmt.Sprintf("%+v", got.Problem), fmt.Sprintf("%+v", c.problem); a != b {
				if got.Problem == nil || c.problem == nil || fmt.Sprintf("%+v", *got.Problem) != fmt.Sprintf("%+v", *c.problem) {
					t.Errorf("problem %+v, want %+v", got.Problem, c.problem)
				}
			}
			if !slices.Equal(has.made, c.made) {
				t.Errorf("called %q, want %q", has.made, c.made)
			}
		})
	}
}

// What breaks a call is no failure for the program to see to.
func TestBroken(t *testing.T) {
	var has tools
	if _, err := has.run("try { await breaks() } catch {}\nawait archive({ room: 'room_1' })"); err == nil || len(has.made) != 1 {
		t.Errorf("got %v after %q", err, has.made)
	}
}

func TestLimits(t *testing.T) {
	t.Run("computing", func(t *testing.T) {
		t.Parallel()
		var has tools
		got, err := has.run("for (;;);")
		if err != nil || got.Problem == nil || got.Problem.Kind != Computed {
			t.Errorf("got %+v, %v", got.Problem, err)
		}
	})
	// What it has called by then comes to its end, and it calls nothing more.
	t.Run("waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ended := 0
			got, err := Run(context.Background(), Program{
				Code: "for (;;) await waits()", Functions: []Function{{Name: "waits"}},
				Do: func(context.Context, Call) (Answer, error) {
					time.Sleep(Within * 2 / 3)
					ended++
					return Answer{Value: json.RawMessage(`{}`)}, nil
				},
			})
			if err != nil || got.Problem == nil || got.Problem.Kind != Late || ended != 2 {
				t.Errorf("got %+v, %v after %d", got.Problem, err, ended)
			}
		})
	})
}
