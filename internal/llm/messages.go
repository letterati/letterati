package llm

import (
	"context"
	"fmt"
	"strings"
)

// Anthropic's Messages API, as Anthropic speaks it and, with what is said of a
// compatible one here and in compatible.go, every other server that does.

const (
	formatMessages = "anthropic-v1"
	// anthropicVersion is the API version header every request carries.
	anthropicVersion = "2023-06-01"
	// anthropicMaxTokens is the cap the API wants on every reply, thinking
	// included.
	anthropicMaxTokens = 32000
)

// claudeMessages builds the messages and the system prompt.
//
// The API takes a mid-conversation system message only right after a user
// message (a tool result counts) and only as the last entry or right before
// an assistant message. Developer notes wait for such a slot and go out
// together as one system message: before the conversation they join the
// system prompt. With no slot left, the transcript ending with the model's own
// message or holding no message at all, they go as a user message behind
// the note lead.
//
// To a compatible server they always go like that: few of them say what they make of a
// system message there. They wait all the same, since nothing may come between a
// call and its result.
type claudeMessages struct {
	// other is a compatible server, and noteLead goes before what it is told as the user.
	other    bool
	noteLead string

	system  []object
	msgs    []object
	pending []string
}

func (c *claudeMessages) lastRole() string {
	if len(c.msgs) == 0 {
		return ""
	}
	return c.msgs[len(c.msgs)-1]["role"].(string)
}

// add appends blocks to the conversation. A user message right after
// another joins it, so the results of one step's calls are one message.
func (c *claudeMessages) add(role string, blocks ...object) {
	if last := c.lastRole(); last == "" || last != role || role != "user" {
		c.msgs = append(c.msgs, object{"role": role, "content": blocks})
		return
	}
	m := c.msgs[len(c.msgs)-1]
	m["content"] = append(m["content"].([]object), blocks...)
}

// flush sends the waiting notes, which the caller knows have a slot here.
func (c *claudeMessages) flush() {
	if len(c.pending) == 0 {
		return
	}
	note := object{"type": "text", "text": strings.Join(c.pending, "\n\n")}
	c.pending = nil
	if len(c.msgs) == 0 {
		c.system = append(c.system, note)
		return
	}
	if c.other {
		note["text"] = strings.TrimSpace(c.noteLead + "\n" + note["text"].(string))
		c.add("user", note)
		return
	}
	c.add("system", note)
}

func messagesBody(t Target, req Request, turns []turn) object {
	c := claudeMessages{other: IsCompatible(t.Provider), noteLead: req.NoteLead}
	if req.System != "" {
		// Breakpoint A: the stable prefix, kept an hour.
		c.system = append(c.system, object{"type": "text", "text": req.System, "cache_control": object{"type": "ephemeral", "ttl": "1h"}})
	}
	for i, m := range turns {
		switch m.Role {
		case RoleUser:
			if len(c.msgs) == 0 {
				c.flush()
			}
			c.add("user", messagesContent(m.Text, m.Pictures)...)
		case RoleDeveloper:
			// The API has no developer role.
			c.pending = append(c.pending, m.Text)
		case RoleAssistant:
			if m.Text == "" && len(m.ToolCalls) == 0 {
				break // the API wants more than a thought
			}
			if c.lastRole() != "assistant" {
				c.flush()
			}
			blocks := thoughts(t, m)
			if m.Text != "" {
				blocks = append(blocks, object{"type": "text", "text": m.Text})
			}
			for _, call := range m.ToolCalls {
				blocks = append(blocks, object{"type": "tool_use", "id": call.ID, "name": call.Name, "input": call.object()})
			}
			c.add("assistant", blocks...)
		case RoleTool:
			if len(c.msgs) == 0 {
				c.flush()
			}
			block := object{"type": "tool_result", "tool_use_id": m.Result.CallID, "content": m.Result.Text}
			if len(m.Pictures) > 0 {
				block["content"] = messagesContent(m.Result.Text, m.Pictures)
			}
			if m.Result.IsError {
				block["is_error"] = true
			}
			c.add("user", block)
		}
		if i == req.History-1 && len(c.msgs) > 0 {
			// Breakpoint B: the last message of the transcript, before the
			// tail, so the next turn finds this turn's history cached. A
			// note still pending here is sent later; the breakpoint goes on
			// what was sent.
			blocks := c.msgs[len(c.msgs)-1]["content"].([]object)
			blocks[len(blocks)-1]["cache_control"] = object{"type": "ephemeral"}
		}
	}
	if len(c.pending) > 0 && c.lastRole() != "user" {
		c.add("user", object{"type": "text", "text": req.NoteLead + "\n" + strings.Join(c.pending, "\n\n")})
	} else {
		c.flush()
	}

	body := object{
		"model": t.Model, "messages": c.msgs, "max_tokens": anthropicMaxTokens, "stream": true,
		// Thinking stays adaptive: the 5.5 generation cannot turn it off,
		// and the depth is the target's effort.
		"thinking": object{"type": "adaptive"},
	}
	if c.other {
		body["max_tokens"] = t.Reply()
	}
	if len(c.system) > 0 {
		body["system"] = c.system
	}
	if t.Effort != "" {
		body["output_config"] = object{"effort": t.Effort}
		if !c.other && (t.Effort == "xhigh" || t.Effort == "max") {
			// Anthropic's advice for these, or the thinking takes all there is. Every model
			// that has them can write as much.
			body["max_tokens"] = 2 * anthropicMaxTokens
		}
	}
	if len(req.Tools) > 0 {
		var tools []object
		for _, tool := range req.Tools {
			d := object{"name": tool.Name, "input_schema": tool.Parameters}
			if tool.Description != "" {
				d["description"] = tool.Description
			}
			tools = append(tools, d)
		}
		body["tools"] = tools
		if req.NoTools {
			body["tool_choice"] = object{"type": "none"}
		}
	}
	return body
}

// thoughts are the blocks of thinking that go back with one of the model's messages. A
// server may refuse calls that come without what was thought before them, as DeepSeek
// does. So whoever sends that gets it back, and a DeepSeek model gets an empty one with
// what another model wrote. Claude gets none (Takes).
func thoughts(t Target, m turn) []object {
	var blocks []object
	for _, r := range m.reasoning {
		meta := r.Metadata["anthropic"]
		if data := meta["redactedData"]; data != "" {
			blocks = append(blocks, object{"type": "redacted_thinking", "data": data})
			continue
		}
		blocks = append(blocks, object{"type": "thinking", "thinking": r.Text, "signature": meta["signature"]})
	}
	if len(blocks) == 0 && IsCompatible(t.Provider) && isDeepSeek(t.Model) {
		blocks = append(blocks, object{"type": "thinking", "thinking": "", "signature": ""})
	}
	return blocks
}

func messagesContent(text string, pictures []Picture) []object {
	var out []object
	if text != "" {
		out = append(out, object{"type": "text", "text": text})
	}
	for _, p := range pictures {
		out = append(out, object{"type": "image", "source": object{"type": "base64", "media_type": p.Type, "data": p.base64()}})
	}
	return out
}

// messagesInput is what a reply says of the tokens that went in.
type messagesInput struct {
	Input   int64 `json:"input_tokens"`
	Read    int64 `json:"cache_read_input_tokens"`
	Written int64 `json:"cache_creation_input_tokens"`
	// Written by lifetime: the System Prompt's breakpoint keeps an hour, the
	// history's five minutes.
	Creation struct {
		Hour int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func (e endpoint) messages(ctx context.Context, t Target, req Request, body object) (Result, error) {
	type block struct {
		kind, id, name string
		// text is the thinking, or the arguments of a call as they stream.
		text, signature, redacted string
	}
	var (
		res       Result
		id, model string
		blocks    = map[int]*block{}
		reasoning []reasoningPart
		done      bool
	)
	// The input counts what came from the cache and went into it, as OpenAI's does.
	took := func(u messagesInput) {
		res.Usage.Input, res.Usage.Cached = u.Input+u.Read+u.Written, u.Read
		res.Usage.Written, res.Usage.WrittenHour = u.Written, min(u.Creation.Hour, u.Written)
		// Some compatible servers keep a cache and always say that nothing was written.
		res.Usage.WrittenReported = !IsCompatible(t.Provider) || u.Written > 0
	}
	err := e.stream(ctx, body, func(data []byte) (bool, error) {
		var ev struct {
			Type    string `json:"type"`
			Index   int    `json:"index"`
			Message struct {
				ID    string        `json:"id"`
				Model string        `json:"model"`
				Usage messagesInput `json:"usage"`
			} `json:"message"`
			Block struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Name string `json:"name"`
				Data string `json:"data"`
			} `json:"content_block"`
			Delta struct {
				Type       string `json:"type"`
				Text       string `json:"text"`
				Thinking   string `json:"thinking"`
				JSON       string `json:"partial_json"`
				Signature  string `json:"signature"`
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			Usage struct {
				messagesInput
				Output        int64 `json:"output_tokens"`
				OutputDetails struct {
					Thinking int64 `json:"thinking_tokens"`
				} `json:"output_tokens_details"`
			} `json:"usage"`
		}
		if err := e.decode(data, &ev); err != nil {
			return false, err
		}
		switch b := blocks[ev.Index]; ev.Type {
		case "message_start":
			id, model = ev.Message.ID, ev.Message.Model
			took(ev.Message.Usage)
		case "content_block_start":
			blocks[ev.Index] = &block{kind: ev.Block.Type, id: ev.Block.ID, name: ev.Block.Name, redacted: ev.Block.Data}
		case "content_block_delta":
			res.Text += ev.Delta.Text
			req.delta(ev.Delta.Text)
			if b != nil {
				b.text += ev.Delta.Thinking + ev.Delta.JSON
				b.signature += ev.Delta.Signature
			}
		case "content_block_stop":
			if b == nil {
				break
			}
			part := reasoningPart{ID: fmt.Sprintf("%s:%d", id, ev.Index), Text: b.text, Format: formatMessages, Model: model}
			switch b.kind {
			case "tool_use":
				res.ToolCalls = append(res.ToolCalls, newToolCall(b.id, b.name, b.text))
			case "thinking":
				part.Metadata = map[string]map[string]string{"anthropic": {"signature": b.signature}}
				reasoning = append(reasoning, part)
			case "redacted_thinking":
				part.Metadata = map[string]map[string]string{"anthropic": {"redactedData": b.redacted}}
				reasoning = append(reasoning, part)
			}
		case "message_delta":
			if res.Usage.Input == 0 {
				took(ev.Usage.messagesInput) // a server may know it only at the end
			}
			res.Usage.Output, res.Usage.Reasoning = ev.Usage.Output, ev.Usage.OutputDetails.Thinking
			res.Truncated = ev.Delta.StopReason == "max_tokens" || ev.Delta.StopReason == "model_context_window_exceeded"
		case "message_stop":
			done = true
			return true, nil
		case "error":
			return false, decodeError(0, nil, data)
		}
		return false, nil
	})
	if err != nil {
		return Result{}, err
	}
	if !done {
		return Result{}, errCut
	}
	res.Reasoning, err = sealReasoning(t, reasoning)
	return res, err
}
