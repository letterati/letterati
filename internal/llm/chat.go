package llm

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
)

// Chat Completions, as OpenRouter speaks it; compatible.go has what is different
// for other servers. Reasoning comes and goes back
// in reasoning_details, the only member that carries signatures and
// encrypted parts.

const formatChat = "openai-chat-v1"

func chatBody(t Target, req Request, turns []turn) object {
	msgs := []object{}
	if req.System != "" {
		msgs = append(msgs, object{"role": "system", "content": req.System})
	}
	var shown []turn // the results so far that have pictures
	for i, m := range turns {
		switch m.Role {
		case RoleUser:
			msgs = append(msgs, object{"role": "user", "content": chatContent(m.Text, m.Pictures)})
		case RoleDeveloper:
			msgs = append(msgs, object{"role": "developer", "content": m.Text})
		case RoleAssistant:
			if m.empty() {
				continue
			}
			msg := object{"role": "assistant", "content": nil}
			if m.Text != "" {
				msg["content"] = m.Text
			}
			var details []json.RawMessage
			for _, r := range m.reasoning {
				var d []json.RawMessage
				if json.Unmarshal([]byte(r.Metadata["openai-chat"]["reasoning_details"]), &d) == nil {
					details = append(details, d...)
				}
			}
			if len(details) > 0 {
				msg["reasoning_details"] = details
			}
			if len(m.ToolCalls) > 0 {
				msg["tool_calls"] = chatCalls(m.ToolCalls)
			}
			msgs = append(msgs, msg)
		case RoleTool:
			msgs = append(msgs, object{"role": "tool", "tool_call_id": m.Result.CallID, "content": m.Result.Text})
			// A result is text only, and nothing comes between those of one step.
			if len(m.Pictures) > 0 {
				shown = append(shown, m)
			}
			if len(shown) > 0 && (i+1 == len(turns) || turns[i+1].Role != RoleTool) {
				var parts []object
				for _, p := range apart(req.PicturesLead, shown) {
					parts = append(parts, chatParts(p.Text, p.Pictures)...)
				}
				msgs = append(msgs, object{"role": "user", "content": parts})
				shown = nil
			}
		}
	}
	body := object{
		"model": t.Model, "messages": msgs, "max_tokens": MaxReply,
		"stream": true, "stream_options": object{"include_usage": true}, "usage": object{"include": true},
	}
	chatTools(body, req)
	if t.Effort != "" {
		// OpenRouter's own member for it, which has every level and turns it into what the
		// model's host knows. reasoning_effort there is OpenAI's, and lacks the highest.
		body["reasoning"] = object{"effort": t.Effort}
	}
	if req.Search {
		// It searches before the model is asked, and gives it what was found.
		body["plugins"] = []object{{"id": "web"}}
	}
	if req.CacheKey != "" {
		// Keeps one conversation with the host that has it cached.
		body["session_id"] = req.CacheKey
	}
	return body
}

func chatTools(body object, req Request) {
	tools := functionTools(req.Tools)
	if len(tools) == 0 {
		return
	}
	wrapped := make([]object, 0, len(tools))
	for _, f := range tools {
		wrapped = append(wrapped, object{"type": "function", "function": f})
	}
	body["tools"] = wrapped
	if req.NoTools {
		body["tool_choice"] = "none"
	}
}

func chatCalls(calls []ToolCall) []object {
	var out []object
	for _, c := range calls {
		out = append(out, object{"id": c.ID, "type": "function", "function": object{"name": c.Name, "arguments": string(c.object())}})
	}
	return out
}

// chatContent is only text where there is nothing else: not every host takes
// parts.
func chatContent(text string, pictures []Picture) any {
	if len(pictures) == 0 {
		return text
	}
	return chatParts(text, pictures)
}

func chatParts(text string, pictures []Picture) []object {
	var out []object
	if text != "" {
		out = append(out, object{"type": "text", "text": text})
	}
	for _, p := range pictures {
		out = append(out, object{"type": "image_url", "image_url": object{"url": p.url()}})
	}
	return out
}

func (e endpoint) chat(ctx context.Context, t Target, req Request, body object) (Result, error) {
	type call struct {
		index          int
		id, name, args string
	}
	var (
		res     Result
		part    = reasoningPart{Format: formatChat}
		details []object
		calls   []*call
		done    bool
	)
	err := e.stream(ctx, body, func(data []byte) (bool, error) {
		if bytes.Equal(data, []byte("[DONE]")) {
			done = true
			return true, nil
		}
		var chunk struct {
			ID    string          `json:"id"`
			Model string          `json:"model"`
			Error json.RawMessage `json:"error"`
			Usage *struct {
				Prompt     int64 `json:"prompt_tokens"`
				Completion int64 `json:"completion_tokens"`
				Details    struct {
					Cached count `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
				CompletionDetails struct {
					Reasoning int64 `json:"reasoning_tokens"`
				} `json:"completion_tokens_details"`
			} `json:"usage"`
			Choices []struct {
				Delta struct {
					Content   string   `json:"content"`
					Reasoning string   `json:"reasoning"`
					Plain     string   `json:"reasoning_content"`
					Details   []object `json:"reasoning_details"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string          `json:"name"`
							Arguments json.RawMessage `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
					Annotations []struct {
						Type     string `json:"type"`
						Citation struct {
							URL   string `json:"url"`
							Title string `json:"title"`
						} `json:"url_citation"`
					} `json:"annotations"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := e.decode(data, &chunk); err != nil {
			return false, err
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			// Once the stream began, a host's failure comes in it, even
			// before the first word.
			return false, decodeError(0, nil, data)
		}
		part.ID, part.Model = cmp.Or(part.ID, chunk.ID), cmp.Or(part.Model, chunk.Model)
		if u := chunk.Usage; u != nil {
			res.Usage = Usage{
				Input: u.Prompt, Cached: u.Details.Cached.n, CachedUnreported: !u.Details.Cached.reported,
				Output: u.Completion, Reasoning: u.CompletionDetails.Reasoning,
			}
		}
		if len(chunk.Choices) == 0 {
			return false, nil
		}
		c := chunk.Choices[0]
		if IsCompatible(t.Provider) {
			part.Text += c.Delta.Plain // the only one of them that goes back
		} else {
			part.Text += cmp.Or(detailText(c.Delta.Details), c.Delta.Plain, c.Delta.Reasoning)
			details = mergeDetails(details, c.Delta.Details)
		}
		res.Text += c.Delta.Content
		req.delta(c.Delta.Content)
		for _, a := range c.Delta.Annotations {
			if a.Type == "url_citation" {
				res.source(a.Citation.Title, a.Citation.URL)
			}
		}
		for _, tc := range c.Delta.ToolCalls {
			// Some servers give all calls the same index, and tell them apart by
			// their ids alone; and some send the arguments as an object.
			var got *call
			for _, have := range slices.Backward(calls) {
				if have.index == tc.Index {
					got = have
					break
				}
			}
			if got == nil || tc.ID != "" && got.id != "" && tc.ID != got.id {
				got = &call{index: tc.Index}
				calls = append(calls, got)
			}
			got.id, got.name = cmp.Or(got.id, tc.ID), cmp.Or(got.name, tc.Function.Name)
			got.args += plain(tc.Function.Arguments)
		}
		if c.FinishReason != "" {
			// The usage may come in a later chunk, so reading goes on.
			res.Truncated, done = c.FinishReason == "length", true
		}
		return false, nil
	})
	if err != nil {
		return Result{}, err
	}
	if !done {
		return Result{}, errCut
	}
	slices.SortStableFunc(calls, func(a, b *call) int { return cmp.Compare(a.index, b.index) })
	for _, c := range calls {
		res.ToolCalls = append(res.ToolCalls, newToolCall(cmp.Or(c.id, newCallID()), c.name, c.args))
	}
	if len(details) > 0 {
		raw, err := json.Marshal(details)
		if err != nil {
			return Result{}, err
		}
		part.Metadata = map[string]map[string]string{"openai-chat": {"reasoning_details": string(raw)}}
	}
	if part.Text == "" && part.Metadata == nil {
		return res, nil
	}
	res.Reasoning, err = sealReasoning(t, []reasoningPart{part})
	return res, err
}

// detailMember is the member a type of detail streams in pieces.
var detailMember = map[string]string{"reasoning.text": "text", "reasoning.summary": "summary"}

// mergeDetails puts streamed reasoning_details back together in the order
// they came. OpenRouter's index does not tell entries apart, so only
// neighbours of the same type, text or summary, are pieces of one entry; an
// encrypted one always stands alone. Every member is kept: a signature
// comes with a late piece.
func mergeDetails(all, more []object) []object {
	for _, d := range more {
		typ, _ := d["type"].(string)
		member := detailMember[typ]
		if member == "" || len(all) == 0 || all[len(all)-1]["type"] != typ {
			all = append(all, d)
			continue
		}
		last := all[len(all)-1]
		for k, v := range d {
			s, isText := v.(string)
			_, had := last[k]
			switch {
			case k == member && isText:
				before, _ := last[k].(string)
				last[k] = before + s
			case isText && s == "" && had:
				// An empty piece does not clear what an earlier one set.
			default:
				last[k] = v
			}
		}
	}
	return all
}

// detailText is the readable text of a chunk's details.
func detailText(details []object) string {
	var b strings.Builder
	for _, d := range details {
		typ, _ := d["type"].(string)
		s, _ := d[detailMember[typ]].(string)
		b.WriteString(s)
	}
	return b.String()
}
