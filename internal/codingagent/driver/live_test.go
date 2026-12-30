package driver_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/live"
)

func playLive(t *testing.T, d driver.Driver, o driver.Open, setup told, steps []string, check func(step int, items []live.Item)) {
	t.Helper()
	o.Phrases = phrases
	asked, count := map[string]string{}, map[string]int{}
	record := func(r driver.Result) {
		for line := range strings.Lines(string(r.Write)) {
			var w struct {
				ID, Method, Type string
				RequestID        string `json:"request_id"`
				Request          struct{ Subtype string }
			}
			_ = json.Unmarshal([]byte(line), &w)
			if w.Request.Subtype != "" || w.Type == "extension_ui_response" {
				w.Type = ""
			}
			if w.ID+w.RequestID != "" && w.Method+w.Request.Subtype+w.Type != "" {
				id, method := w.ID+w.RequestID, w.Method+w.Request.Subtype+w.Type
				count[method]++
				asked["<"+method+">"], asked[fmt.Sprintf("<%s/%d>", method, count[method])] = id, id
			}
		}
	}
	sub := func(s string) string {
		return name.ReplaceAllStringFunc(s, func(n string) string { return asked[n] })
	}
	s, r := d.Begin(o)
	record(r)
	for _, step := range setup {
		switch step := step.(type) {
		case string:
			if step[0] == '#' {
				continue
			}
			record(s.Line([]byte(sub(step))))
		case act:
			record(step(s))
		case func(driver.Session) driver.Result:
			record(step(s))
		}
	}
	hub := live.New(clock.NewFake(time.Date(2027, 1, 18, 9, 0, 0, 0, time.UTC)))
	conv, author := uuid.New(), uuid.New()
	uid := func(name string) uuid.UUID {
		if id, err := uuid.Parse(name); err == nil {
			return id
		}
		return uuid.NewSHA1(author, []byte(name))
	}
	for i, line := range steps {
		r := s.Line([]byte(sub(line)))
		record(r)
		for _, l := range r.Live {
			var turn uuid.UUID
			if l.Turn != "" {
				turn = uid(l.Turn)
			}
			hub.Apply(live.Update{
				Conversation: conv, Author: author, Turn: turn, Parent: l.Parent, Key: l.Key,
				Kind: live.Kind(l.Kind), Part: l.Part, Text: l.Text, Replace: l.Replace, Clear: l.Clear, AllParents: l.AllParents,
			})
		}
		items, _ := hub.Snapshot()
		check(i, items)
	}
}

func TestCodexLiveStreaming(t *testing.T) {
	t.Parallel()
	playLive(t, driver.Codex(), driver.Open{Directory: "/w"}, runs(), []string{
		began("T", "V", `"type":"reasoning","id":"r1","summary":[],"content":[]`),
		`{"method":"item/reasoning/summaryTextDelta","params":{"threadId":"T","turnId":"V","itemId":"r1","summaryIndex":0,"delta":"**Check**"}}`,
		`{"method":"item/reasoning/summaryTextDelta","params":{"threadId":"T","turnId":"V","itemId":"r1","summaryIndex":1,"delta":"**Plan**"}}`,
		over("T", "V", `"type":"reasoning","id":"r1","summary":["**Check**","**Plan**"]`),
		began("T", "V", `"type":"agentMessage","id":"m1","text":"","phase":"commentary"`),
		`{"method":"item/agentMessage/delta","params":{"threadId":"T","turnId":"V","itemId":"m1","delta":"Working..."}}`,
		over("T", "V", `"type":"agentMessage","id":"m1","text":"Working...","phase":"commentary"`),
		began("T", "V", command("c1", "1", "make")),
		`{"method":"item/commandExecution/outputDelta","params":{"threadId":"T","turnId":"V","itemId":"c1","delta":"ok\n"}}`,
		over("T", "V", command("c1", "1", "make")+`,"status":"completed","exitCode":0,"aggregatedOutput":"ok\n"`),
		began("T", "V", `"type":"agentMessage","id":"m2","text":"","phase":"final_answer"`),
		`{"method":"item/agentMessage/delta","params":{"threadId":"T","turnId":"V","itemId":"m2","delta":"Done."}}`,
		over("T", "V", `"type":"agentMessage","id":"m2","text":"Done.","phase":"final_answer"`),
		turnOver("T", "V", `"status":"completed"`),
	}, func(step int, items []live.Item) {
		switch step {
		case 1:
			if len(items) != 1 || items[0].Kind != live.Thought || items[0].Key != "r1" || items[0].Text != "**Check**" {
				t.Errorf("step %d: %+v", step, items)
			}
		case 2:
			if len(items) != 1 || items[0].Text != "**Check**\n\n**Plan**" {
				t.Errorf("step %d: %+v", step, items)
			}
		case 3:
			if len(items) != 0 {
				t.Errorf("step %d: reasoning did not clear: %+v", step, items)
			}
		case 5:
			if len(items) != 1 || items[0].Kind != live.Words || items[0].Text != "Working..." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 6:
			if len(items) != 0 {
				t.Errorf("step %d: commentary did not clear: %+v", step, items)
			}
		case 8:
			if len(items) != 1 || items[0].Kind != live.Output || items[0].Key != "c1" || items[0].Text != "ok\n" {
				t.Errorf("step %d: %+v", step, items)
			}
		case 9:
			if len(items) != 0 {
				t.Errorf("step %d: command output did not clear: %+v", step, items)
			}
		case 11, 12:
			// Final answer stays visible between item/completed and turn/completed.
			if len(items) != 1 || items[0].Kind != live.Reply || items[0].Text != "Done." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 13:
			if len(items) != 0 {
				t.Errorf("step %d: turn end did not clear: %+v", step, items)
			}
		}
	})
}

func TestAntigravityLiveStreamingAndSubagentThoughtIsolation(t *testing.T) {
	t.Parallel()
	thought := func(text string) string {
		return agyTold(`"sessionUpdate":"agent_thought_chunk","messageId":"t1","content":{"type":"text","text":"` + text + `"}`)
	}
	playLive(t, driver.Antigravity(), driver.Open{Directory: "/w"}, agyReady(
		agyUses(`"toolCallId":"S","name":"invoke_subagent","kind":"other","title":"Run it","rawInput":{"Role":"Looker","TypeName":"self","Prompt":"Look."}`),
	), []string{
		thought("First half "),
		// A subagent's tool call must not split or clear the main agent's thought.
		agyUses(agyRuns("s2:A", "make", "")),
		thought("second half."),
		agySays("m1", "Answer."),
		agyRest,
	}, func(step int, items []live.Item) {
		switch step {
		case 0:
			if len(items) != 1 || items[0].Kind != live.Thought || items[0].Text != "First half " {
				t.Errorf("step %d: %+v", step, items)
			}
		case 1:
			if len(items) != 1 || items[0].Kind != live.Thought || items[0].Text != "First half " {
				t.Errorf("step %d: subagent tool split main thought: %+v", step, items)
			}
		case 2:
			if len(items) != 1 || items[0].Kind != live.Thought || items[0].Text != "First half second half." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 3:
			if len(items) != 1 || items[0].Kind != live.Reply || items[0].Text != "Answer." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 4:
			if len(items) != 0 {
				t.Errorf("step %d: turn end did not clear: %+v", step, items)
			}
		}
	})
}

func TestClaudeLiveStreaming(t *testing.T) {
	t.Parallel()
	playLive(t, driver.Claude(), driver.Open{Directory: "/w"}, ready(), []string{
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_1"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Hm."}}}`,
		`{"type":"assistant","uuid":"u1","message":{"id":"msg_1","content":[{"type":"thinking","thinking":"Hm."}]}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"All good."}}}`,
		`{"type":"assistant","uuid":"u2","message":{"id":"msg_1","content":[{"type":"text","text":"All good."}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"num_turns":1,"terminal_reason":"completed","user_message_uuids":["a"]}`,
	}, func(step int, items []live.Item) {
		switch step {
		case 2:
			if len(items) != 1 || items[0].Kind != live.Thought || items[0].Text != "Hm." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 3:
			if len(items) != 0 {
				t.Errorf("step %d: thinking did not clear: %+v", step, items)
			}
		case 5, 6:
			if len(items) != 1 || items[0].Kind != live.Reply || items[0].Text != "All good." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 7:
			if len(items) != 0 {
				t.Errorf("step %d: result did not clear: %+v", step, items)
			}
		}
	})
}

func TestPiLiveStreaming(t *testing.T) {
	t.Parallel()
	playLive(t, driver.Pi(), driver.Open{Directory: "/w"}, piReady(), []string{
		`{"type":"agent_start"}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"Let me check."}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"Hi."}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Let me check."},{"type":"text","text":"Hi."}]}}`,
		`{"type":"agent_settled","aborted":false}`,
	}, func(step int, items []live.Item) {
		switch step {
		case 1:
			if len(items) != 1 || items[0].Kind != live.Thought || items[0].Text != "Let me check." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 2:
			if len(items) != 2 || items[1].Kind != live.Reply || items[1].Text != "Hi." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 3:
			if len(items) != 1 || items[0].Kind != live.Reply || items[0].Text != "Hi." {
				t.Errorf("step %d: %+v", step, items)
			}
		case 4:
			if len(items) != 0 {
				t.Errorf("step %d: agent_settled did not clear: %+v", step, items)
			}
		}
	})
}
