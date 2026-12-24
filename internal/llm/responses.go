package llm

import (
	"cmp"
	"context"
)

// The Responses API: ChatGPT with the owner's access token, OpenAI with a key.
// Nothing is stored on their side: every request carries the whole
// conversation, and sealed reasoning goes back as it came. ChatGPT refuses
// many members OpenAI takes, such as max_output_tokens, temperature,
// metadata and truncation, so none of those is sent to either.

const formatResponses = "openai-responses-v1"

func responsesBody(t Target, req Request, turns []turn) object {
	input := []object{}
	if req.System != "" {
		// Not instructions: GPT-6.2 and later put those after the input and
		// never cache them. A developer message at the head of the input is
		// part of the cached prefix.
		input = append(input, object{"role": "developer", "content": []object{{"type": "input_text", "text": req.System}}})
	}
	for _, m := range turns {
		switch m.Role {
		case RoleUser:
			input = append(input, object{"role": "user", "content": responsesContent(m.Text, m.Pictures)})
		case RoleDeveloper:
			input = append(input, object{"role": "developer", "content": m.Text})
		case RoleAssistant:
			for _, r := range m.reasoning {
				sealed := r.Metadata["openai"]["reasoningEncryptedContent"]
				if sealed == "" {
					// Only an id is left, and they kept nothing under it.
					continue
				}
				summary := []object{}
				if r.Text != "" {
					summary = append(summary, object{"type": "summary_text", "text": r.Text})
				}
				input = append(input, object{
					"type": "reasoning", "id": cmp.Or(r.Metadata["openai"]["itemId"], r.ID), "summary": summary, "encrypted_content": sealed,
				})
			}
			if m.Text != "" {
				input = append(input, object{"role": "assistant", "content": []object{{"type": "output_text", "text": m.Text}}})
			}
			for _, c := range m.ToolCalls {
				input = append(input, object{
					"type": "function_call", "call_id": c.ID, "name": c.Name, "arguments": string(c.object()),
				})
			}
		case RoleTool:
			var output any = m.Result.Text
			if len(m.Pictures) > 0 {
				output = responsesContent(m.Result.Text, m.Pictures)
			}
			input = append(input, object{"type": "function_call_output", "call_id": m.Result.CallID, "output": output})
		}
	}
	body := object{
		"model": t.Model, "input": input, "stream": true, "store": false,
		"include": []string{"reasoning.encrypted_content"},
	}
	if req.CacheKey != "" {
		body["prompt_cache_key"] = req.CacheKey
	}
	if t.Effort != "" {
		body["reasoning"] = object{"effort": t.Effort}
	}
	if tools := functionTools(req.Tools); len(tools) > 0 {
		for _, f := range tools {
			f["type"] = "function"
		}
		body["tools"] = tools
		if req.NoTools {
			body["tool_choice"] = "none"
		}
	}
	if req.Search {
		body["tools"] = []object{{"type": "web_search"}}
	}
	return body
}

func responsesContent(text string, pictures []Picture) []object {
	var out []object
	if text != "" {
		out = append(out, object{"type": "input_text", "text": text})
	}
	for _, p := range pictures {
		out = append(out, object{"type": "input_image", "image_url": p.url()})
	}
	return out
}

func (e endpoint) responses(ctx context.Context, t Target, req Request, turns []turn) (Result, error) {
	var (
		res       Result
		reasoning []reasoningPart
		model     string
		args      = map[int]string{} // by output index
		done      bool
	)
	err := e.stream(ctx, responsesBody(t, req, turns), func(data []byte) (bool, error) {
		var kind struct {
			Type string `json:"type"`
		}
		if err := e.decode(data, &kind); err != nil {
			return false, err
		}
		switch kind.Type {
		case "response.created":
			var ev struct {
				Response struct {
					Model string `json:"model"`
				} `json:"response"`
			}
			if err := e.decode(data, &ev); err != nil {
				return false, err
			}
			model = ev.Response.Model
		case "response.output_text.delta":
			var ev struct {
				Delta string `json:"delta"`
			}
			if err := e.decode(data, &ev); err != nil {
				return false, err
			}
			res.Text += ev.Delta
			req.delta(ev.Delta)
		case "response.output_text.annotation.added":
			var ev struct {
				Annotation struct {
					Type  string `json:"type"`
					URL   string `json:"url"`
					Title string `json:"title"`
				} `json:"annotation"`
			}
			if err := e.decode(data, &ev); err != nil {
				return false, err
			}
			if a := ev.Annotation; a.Type == "url_citation" {
				res.source(a.Title, a.URL)
			}
		case "response.function_call_arguments.delta":
			var ev struct {
				Index int    `json:"output_index"`
				Delta string `json:"delta"`
			}
			if err := e.decode(data, &ev); err != nil {
				return false, err
			}
			args[ev.Index] += ev.Delta
		case "response.output_item.done":
			// The encrypted reasoning comes only with the finished item.
			var ev struct {
				Index int `json:"output_index"`
				Item  struct {
					Type      string `json:"type"`
					ID        string `json:"id"`
					CallID    string `json:"call_id"`
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
					Encrypted string `json:"encrypted_content"`
					Summary   []struct {
						Text string `json:"text"`
					} `json:"summary"`
				} `json:"item"`
			}
			if err := e.decode(data, &ev); err != nil {
				return false, err
			}
			switch it := ev.Item; it.Type {
			case "function_call":
				res.ToolCalls = append(res.ToolCalls, newToolCall(cmp.Or(it.CallID, newCallID()), it.Name, cmp.Or(it.Arguments, args[ev.Index])))
			case "reasoning":
				p := reasoningPart{ID: it.ID, Format: formatResponses, Model: model, Metadata: map[string]map[string]string{
					"openai": {"itemId": it.ID, "reasoningEncryptedContent": it.Encrypted},
				}}
				for _, s := range it.Summary {
					p.Text += s.Text
				}
				reasoning = append(reasoning, p)
			}
		case "response.completed", "response.incomplete":
			var ev struct {
				Response struct {
					Incomplete struct {
						Reason string `json:"reason"`
					} `json:"incomplete_details"`
					Usage struct {
						Input   int64 `json:"input_tokens"`
						Output  int64 `json:"output_tokens"`
						Details struct {
							Cached  count `json:"cached_tokens"`
							Written count `json:"cache_write_tokens"`
						} `json:"input_tokens_details"`
						OutputDetails struct {
							Reasoning int64 `json:"reasoning_tokens"`
						} `json:"output_tokens_details"`
					} `json:"usage"`
				} `json:"response"`
			}
			if err := e.decode(data, &ev); err != nil {
				return false, err
			}
			u := ev.Response.Usage
			read, written := u.Details.Cached, u.Details.Written
			res.Usage = Usage{
				Input: u.Input, Cached: read.n, CachedUnreported: !read.reported, Written: written.n,
				// ChatGPT's 0 is not a count: what it did not write is read later.
				WrittenReported: written.reported && (t.Provider != ProviderChatGPT || written.n > 0),
				Output:          u.Output, Reasoning: u.OutputDetails.Reasoning,
			}
			res.Truncated = ev.Response.Incomplete.Reason == "max_output_tokens"
			done = true
			return true, nil
		case "response.failed", "error":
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
