package llm

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Chat Completions, as any other server speaks it: a model on the user's own
// computer, or a service that says it is compatible with OpenAI. They differ in
// what they take beyond the first few members, and some refuse a whole request for
// one they do not know. So it has as few as possible, and nothing in it needs more
// than the roles every model was trained with. Those that speak as Anthropic does are
// asked as in messages.go.

// optional are the members that a server may refuse, by naming them, and that
// a request can do without: then there is no count of the tokens, and no limit to
// the reply but the server's own.
var optional = []string{"stream_options", "max_tokens"}

func compatibleBody(t Target, req Request, turns []turn) object {
	msgs := []object{}
	if req.System != "" {
		msgs = append(msgs, object{"role": "system", "content": req.System})
	}
	// Many models' templates want user and assistant to take turns, so what comes
	// from anybody else in a row is one message.
	var parts []object
	pictured := false
	say := func(text string, pictures []Picture) {
		if text != "" {
			parts = append(parts, object{"type": "text", "text": text})
		}
		for _, p := range pictures {
			parts, pictured = append(parts, object{"type": "image_url", "image_url": object{"url": p.url()}}), true
		}
	}
	said := func() {
		if len(parts) == 0 {
			return
		}
		var content any = parts
		if !pictured { // not every server takes parts
			var texts []string
			for _, p := range parts {
				texts = append(texts, p["text"].(string))
			}
			content = strings.Join(texts, "\n\n")
		}
		msgs = append(msgs, object{"role": "user", "content": content})
		parts, pictured = nil, false
	}
	var shown []Picture // by the results so far
	for i, m := range turns {
		switch m.Role {
		case RoleUser:
			say(m.Text, m.Pictures)
		case RoleDeveloper:
			// A role that few know, and a system message may only stand first.
			say(strings.TrimSpace(req.NoteLead+"\n"+m.Text), nil)
		case RoleAssistant:
			if m.empty() {
				continue
			}
			said()
			msgs = append(msgs, compatibleTurn(t, m))
		case RoleTool:
			said()
			msgs = append(msgs, object{"role": "tool", "tool_call_id": m.Result.CallID, "content": m.Result.Text})
			shown = append(shown, m.Pictures...)
			if len(shown) > 0 && (i+1 == len(turns) || turns[i+1].Role != RoleTool) {
				say(req.PicturesLead, shown)
				shown = nil
			}
		}
	}
	said()
	body := object{
		"model": t.Model, "messages": msgs, "stream": true,
		"stream_options": object{"include_usage": true}, "max_tokens": MaxReply,
	}
	if t.Effort != "" {
		body["reasoning_effort"] = t.Effort
	}
	chatTools(body, req)
	return body
}

// compatibleTurn is one of the model's messages. DeepSeek refuses a request with
// tools unless each of them has the reasoning_content that came with it. So
// whoever sends that gets it back, and a DeepSeek model gets an empty one with
// what another model wrote.
func compatibleTurn(t Target, m turn) object {
	msg := object{"role": "assistant", "content": m.Text}
	thought := ""
	for _, r := range m.reasoning {
		thought += r.Text
	}
	if thought != "" || isDeepSeek(t.Model) {
		msg["reasoning_content"] = thought
	}
	if len(m.ToolCalls) > 0 {
		msg["tool_calls"] = chatCalls(m.ToolCalls)
	}
	return msg
}

// isDeepSeek goes by the name of the model, since many servers have it.
func isDeepSeek(model string) bool { return strings.Contains(strings.ToLower(model), "deepseek") }

func (e endpoint) compatible(ctx context.Context, t Target, req Request, turns []turn) (Result, error) {
	res, err := without(compatibleBody(t, req, turns), optional, func(body object) (Result, error) { return e.chat(ctx, t, req, body) })
	// A server that does not know how its model marks its thoughts leaves them in the
	// text.
	if thought, rest, ok := strings.Cut(res.Text, "</think>"); ok && strings.HasPrefix(strings.TrimSpace(thought), "<think>") {
		res.Text = strings.TrimSpace(rest)
	}
	return res, err
}

// compatibleMessages is Anthropic's Messages, as any other server speaks it. Without
// being told how to think, a model does so as its server has it.
func (e endpoint) compatibleMessages(ctx context.Context, t Target, req Request, turns []turn) (Result, error) {
	return without(messagesBody(t, req, turns), []string{"thinking"}, func(body object) (Result, error) { return e.messages(ctx, t, req, body) })
}

// without sends a request, and once more without each of the optional members that the
// server refuses by name.
func without(body object, optional []string, send func(object) (Result, error)) (Result, error) {
	for {
		res, err := send(body)
		if err == nil {
			return res, nil
		}
		we, ok := errors.AsType[*wireError](err)
		if !ok || we.status != http.StatusBadRequest && we.status != http.StatusUnprocessableEntity {
			return Result{}, err
		}
		less := false
		for _, member := range optional {
			if _, sent := body[member]; sent && strings.Contains(we.message, member) {
				delete(body, member)
				less = true
			}
		}
		if !less {
			return Result{}, err
		}
	}
}

// length is a number of tokens in a server's list. What is no such number counts
// as not said: nobody shall be without the whole list because of it.
type length int

func (l *length) UnmarshalJSON(b []byte) error {
	var n float64
	if json.Unmarshal(b, &n) == nil && n >= 1 && n <= math.MaxInt32 {
		*l = length(n)
	}
	return nil
}

// noList reports whether a server answered that it has none.
func noList(err error) bool {
	we, ok := errors.AsType[*wireError](err)
	return ok && slices.Contains([]int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented}, we.status)
}

// lengths are how much a model takes, which has no common name. These are OpenRouter's and
// Together's, vLLM's, Groq's, and Mistral's. What llama.cpp lists is what the
// model was trained with, and not what the server gives it.
type lengths struct {
	ContextLength    length `json:"context_length"`
	MaxModelLen      length `json:"max_model_len"`
	ContextWindow    length `json:"context_window"`
	MaxContextLength length `json:"max_context_length"`
}

func (l lengths) context() int {
	return int(cmp.Or(l.ContextLength, l.MaxModelLen, l.ContextWindow, l.MaxContextLength))
}

// compatible lists all a server has. It says little about what they are good
// for, and one without a list is told by hand which model to use.
func (l lister) compatible(ctx context.Context) ([]Model, error) {
	var raw json.RawMessage
	err := l.get(ctx, "/models", nil, &raw)
	if noList(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	type entry struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		lengths
	}
	var list struct {
		Data []entry `json:"data"`
	}
	if bytes.HasPrefix(raw, []byte("[")) { // some leave out what is around it
		err = json.Unmarshal(raw, &list.Data)
	} else {
		err = json.Unmarshal(raw, &list)
	}
	if err != nil {
		return nil, &Error{Kind: KindUnavailable, Err: err}
	}
	var models []Model
	for _, m := range list.Data {
		if m.ID != "" {
			models = append(models, Model{
				ID: m.ID, Name: cmp.Or(m.Name, m.ID),
				Context: m.context(),
				Efforts: Efforts(l.provider), // which it takes has no common name either
			})
		}
	}
	return models, nil
}

// tryTimeout is long, since a model on somebody's own computer is loaded only
// when it is first asked.
const tryTimeout = 5 * time.Minute

// Try makes one call to see whether a model is there and calls tools. req asks it
// to call the tool in it.
func (c *Client) Try(ctx context.Context, t Target, req Request) error {
	limited, cancel := context.WithTimeout(ctx, tryTimeout)
	defer cancel()
	res, err := c.Generate(limited, t, req)
	if err := tried(ctx, t, err); err != nil {
		return err
	}
	if !slices.ContainsFunc(res.ToolCalls, func(c ToolCall) bool { return c.Name == req.Tools[0].Name && c.Raw == "" }) {
		return &Error{Kind: KindNoTools, Provider: t.Provider}
	}
	return nil
}

// tried says what an error means for a model that was tried under ctx: that it is not
// there, or calls no tools, if either is so.
func tried(ctx context.Context, t Target, err error) error {
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return &Error{Kind: KindUnavailable, Provider: t.Provider, Err: errors.New("no answer within " + tryTimeout.String())}
	}
	if e, ok := errors.AsType[*Error](err); ok && e.Status >= 400 && e.Kind != KindAuth && e.Kind != KindLimit && e.Kind != KindRateLimited {
		// Nothing else can be wrong with this request, so less will do to tell.
		said := strings.ToLower(e.Error())
		switch {
		case namesNoModel(said):
			e.Kind = KindNoModel
		case strings.Contains(said, "tool"):
			e.Kind = KindNoTools
		case e.Status == http.StatusNotFound:
			e.Kind = KindNoModel
		}
	}
	return err
}

// typed are the arguments of a call with the types that the tool asked for. Many models
// write every argument as plain text, and it is the server that makes numbers and lists
// of them. Not every server does where a parameter may be null as well: Alibaba Cloud's
// hands on "10", "false" and "[\"Ada\"]". A parameter that may be a text stays as it is.
func typed(call ToolCall, tools []Tool) json.RawMessage {
	i := slices.IndexFunc(tools, func(t Tool) bool { return t.Name == call.Name })
	var args map[string]json.RawMessage
	var schema struct {
		Properties map[string]struct {
			Type json.RawMessage `json:"type"`
		} `json:"properties"`
	}
	if i < 0 || json.Unmarshal(call.Args, &args) != nil || json.Unmarshal(tools[i].Parameters, &schema) != nil {
		return call.Args
	}
	changed := false
	for name, raw := range args {
		var text, one string
		var kinds []string
		if json.Unmarshal(raw, &text) != nil {
			continue
		}
		if kind := schema.Properties[name].Type; json.Unmarshal(kind, &one) == nil {
			kinds = []string{one}
		} else if json.Unmarshal(kind, &kinds) != nil {
			continue
		}
		var meant any
		if slices.Contains(kinds, "string") || json.Unmarshal([]byte(text), &meant) != nil {
			continue
		}
		is := "null"
		switch v := meant.(type) {
		case bool:
			is = "boolean"
		case float64:
			is = "number"
			if v == math.Trunc(v) && slices.Contains(kinds, "integer") {
				is = "integer"
			}
		case string:
			is = "string"
		case []any:
			is = "array"
		case map[string]any:
			is = "object"
		}
		if slices.Contains(kinds, is) {
			args[name], changed = json.RawMessage(text), true
		}
	}
	if !changed {
		return call.Args
	}
	out, err := json.Marshal(args)
	if err != nil {
		return call.Args
	}
	return out
}
