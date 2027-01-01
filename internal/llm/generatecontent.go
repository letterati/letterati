package llm

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
)

// Gemini's streamGenerateContent.

const formatGemini = "google-v1"

// unsignedCall stands in for the signature of a call another model made:
// the value Google gives for history that Gemini did not write.
const unsignedCall = "skip_thought_signature_validator"

func geminiBody(t Target, req Request, turns []turn) object {
	contents := []object{}
	var system []object
	if req.System != "" {
		system = append(system, object{"text": req.System})
	}
	var notes []string
	var shown []turn // the results so far that have pictures
	for i, m := range turns {
		switch m.Role {
		case RoleUser:
			contents = append(contents, object{"role": "user", "parts": geminiParts(m.Text, m.Pictures)})
		case RoleDeveloper:
			// Gemini has no role for a note, and as a plain user message it
			// would read as the owner's words: before the conversation it
			// joins the system prompt, later it is marked.
			if len(contents) == 0 {
				notes = append(notes, m.Text)
				continue
			}
			contents = append(contents, object{"role": "user", "parts": []object{{"text": "<system>\n" + m.Text + "\n</system>"}}})
		case RoleAssistant:
			if m.empty() {
				continue
			}
			contents = append(contents, object{"role": "model", "parts": geminiTurn(m)})
		case RoleTool:
			key := "output"
			if m.Result.IsError {
				key = "error"
			}
			answer := object{"id": m.Result.CallID, "name": m.Result.Name, "response": object{key: m.Result.Text}}
			part := object{"functionResponse": answer}
			if i > 0 && turns[i-1].Role == RoleTool {
				// The answers to one step's calls belong in one content.
				last := contents[len(contents)-1]
				last["parts"] = append(last["parts"].([]object), part)
			} else {
				contents = append(contents, object{"role": "user", "parts": []object{part}})
			}
			// Only the newest models take pictures within an answer; behind all of
			// them they are parts like any other.
			if len(m.Pictures) > 0 {
				shown = append(shown, m)
			}
			if len(shown) > 0 && (i+1 == len(turns) || turns[i+1].Role != RoleTool) {
				last := contents[len(contents)-1]
				for _, p := range apart(req.PicturesLead, shown) {
					last["parts"] = append(last["parts"].([]object), geminiParts(p.Text, p.Pictures)...)
				}
				shown = nil
			}
		}
	}
	if len(contents) == 0 && len(notes) > 0 {
		// A request of notes alone still needs a user message.
		contents = append(contents, object{"role": "user", "parts": []object{{"text": strings.Join(notes, "\n\n")}}})
		notes = nil
	}
	for _, n := range notes {
		system = append(system, object{"text": n})
	}

	body := object{"contents": contents}
	if len(system) > 0 {
		body["systemInstruction"] = object{"parts": system}
	}
	if t.Effort != "" {
		// The levels are an enum in capitals.
		body["generationConfig"] = object{"thinkingConfig": object{"thinkingLevel": strings.ToUpper(t.Effort), "includeThoughts": true}}
	}
	if len(req.Tools) > 0 {
		var decls []object
		for _, tool := range req.Tools {
			decls = append(decls, object{"name": tool.Name, "description": tool.Description, "parametersJsonSchema": tool.Parameters})
		}
		body["tools"] = []object{{"functionDeclarations": decls}}
		if req.NoTools {
			body["toolConfig"] = object{"functionCallingConfig": object{"mode": "NONE"}}
		}
	}
	if req.Search {
		body["tools"] = []object{{"google_search": object{}}}
	}
	return body
}

func geminiParts(text string, pictures []Picture) []object {
	var out []object
	if text != "" {
		out = append(out, object{"text": text})
	}
	for _, p := range pictures {
		out = append(out, object{"inlineData": object{"mimeType": p.Type, "data": p.base64()}})
	}
	return out
}

// geminiTurn is one of the model's messages. Gemini signs the function call itself,
// not only its thoughts, and may refuse one that comes back unsigned (its
// API names the error MISSING_THOUGHT_SIGNATURE), so the transcript keeps a
// call's signature beside the thoughts, under the call's id.
func geminiTurn(m turn) []object {
	var parts []object
	signed := map[string]string{}
	for _, r := range m.reasoning {
		meta := r.Metadata["google"]
		if id := meta["callId"]; id != "" {
			signed[id] = meta["thoughtSignature"]
			continue
		}
		p := object{"text": r.Text, "thought": true}
		if sig := meta["thoughtSignature"]; sig != "" {
			p["thoughtSignature"] = sig
		}
		parts = append(parts, p)
	}
	if m.Text != "" {
		parts = append(parts, object{"text": m.Text})
	}
	for i, c := range m.ToolCalls {
		p := object{"functionCall": object{"id": c.ID, "name": c.Name, "args": c.object()}}
		sig := signed[c.ID]
		if i == 0 {
			// Of several calls at once Gemini signs only the first, which may
			// be missing here: a call without a result is not sent again.
			sig = cmp.Or(sig, unsignedCall)
		}
		if sig != "" {
			p["thoughtSignature"] = sig
		}
		parts = append(parts, p)
	}
	return parts
}

func (e endpoint) generateContent(ctx context.Context, t Target, req Request, turns []turn) (Result, error) {
	var (
		res       Result
		reasoning []reasoningPart
		// open is a thought still streaming: its pieces join until a
		// signature or something else ends it.
		open, done bool
	)
	err := e.stream(ctx, geminiBody(t, req, turns), func(data []byte) (bool, error) {
		var chunk struct {
			Error      json.RawMessage `json:"error"`
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text      string `json:"text"`
						Thought   bool   `json:"thought"`
						Signature string `json:"thoughtSignature"`
						Call      *struct {
							ID   string          `json:"id"`
							Name string          `json:"name"`
							Args json.RawMessage `json:"args"`
						} `json:"functionCall"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
				// The addresses are Google's own, and lead on to the pages.
				Grounding struct {
					Chunks []struct {
						Web struct {
							URI   string `json:"uri"`
							Title string `json:"title"`
						} `json:"web"`
					} `json:"groundingChunks"`
				} `json:"groundingMetadata"`
			} `json:"candidates"`
			Feedback struct {
				BlockReason string `json:"blockReason"`
			} `json:"promptFeedback"`
			Usage *struct {
				Prompt   int64 `json:"promptTokenCount"`
				Cached   int64 `json:"cachedContentTokenCount"`
				Output   int64 `json:"candidatesTokenCount"`
				Thoughts int64 `json:"thoughtsTokenCount"`
			} `json:"usageMetadata"`
			Model string `json:"modelVersion"`
		}
		if err := e.decode(data, &chunk); err != nil {
			return false, err
		}
		if len(chunk.Error) > 0 {
			return false, decodeError(0, nil, data)
		}
		if u := chunk.Usage; u != nil {
			res.Usage = Usage{Input: u.Prompt, Cached: u.Cached, Output: u.Output + u.Thoughts, Reasoning: u.Thoughts}
		}
		// A blocked prompt gets no candidate: the empty reply is the end.
		done = done || chunk.Feedback.BlockReason != ""
		if len(chunk.Candidates) == 0 {
			return false, nil
		}
		c := chunk.Candidates[0]
		for _, p := range c.Content.Parts {
			sign := func(callID string) map[string]map[string]string {
				if p.Signature == "" {
					return nil
				}
				m := map[string]string{"thoughtSignature": p.Signature}
				if callID != "" {
					m["callId"] = callID
				}
				return map[string]map[string]string{"google": m}
			}
			switch {
			case p.Call != nil:
				open = false
				call := newToolCall(cmp.Or(p.Call.ID, newCallID()), p.Call.Name, string(p.Call.Args))
				res.ToolCalls = append(res.ToolCalls, call)
				if p.Signature != "" {
					reasoning = append(reasoning, reasoningPart{Format: formatGemini, Model: chunk.Model, Metadata: sign(call.ID)})
				}
			case p.Thought:
				if !open {
					reasoning = append(reasoning, reasoningPart{Format: formatGemini, Model: chunk.Model})
				}
				last := &reasoning[len(reasoning)-1]
				last.Text += p.Text
				last.Metadata = sign("")
				open = p.Signature == ""
			case p.Text != "":
				open = false
				res.Text += p.Text
				req.delta(p.Text)
			}
		}
		for _, g := range c.Grounding.Chunks {
			res.source(g.Web.Title, g.Web.URI)
		}
		if c.FinishReason != "" {
			res.Truncated, done = c.FinishReason == "MAX_TOKENS", true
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
