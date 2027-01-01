package llm

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// What the four wire formats share: the streamed POST, the errors, and the
// transcript as a request needs it. The formats are in responses.go (ChatGPT,
// OpenAI), chat.go (OpenRouter, and with compatible.go every server that speaks
// as OpenAI does), messages.go (Anthropic, and every server that speaks as it does) and
// generatecontent.go (Gemini).

// object is a JSON object of a request; its members go out sorted, so the
// same request always has the same bytes.
type object = map[string]any

// endpoint is where one provider's calls go.
type endpoint struct {
	url    string
	access Access
	header map[string]string
	client *http.Client
	log    *slog.Logger
}

// maxEvent bounds one line of a stream. A finished Responses reply comes
// again whole on one line, encrypted reasoning included.
const maxEvent = 16 << 20

// stream posts a request and hands each server-sent event's data to
// onEvent until it says stop or the body ends. A body that ends early is
// for the caller to notice: every format has its own last event.
func (e endpoint) stream(ctx context.Context, body object, onEvent func(data []byte) (stop bool, err error)) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return &Error{Kind: KindBadRequest, Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(raw))
	if err != nil {
		return &Error{Kind: KindBadRequest, Err: err}
	}
	for k, v := range e.header {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		answer, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if e.log != nil {
			// The request is not logged, and the piece of the key some
			// answers repeat is taken out.
			e.log.Warn("model request failed", "host", req.URL.Host, "path", req.URL.Path, "status", resp.StatusCode,
				"body", e.access.hide(string(answer[:min(len(answer), 4096)])))
		}
		return decodeError(resp.StatusCode, resp.Header, answer)
	}

	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(make([]byte, 0, 64<<10), maxEvent)
	var data []byte
	for lines.Scan() {
		line := lines.Bytes()
		if len(line) > 0 {
			// Only data counts: every format repeats the event's name in it.
			if v, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				if data != nil {
					data = append(data, '\n')
				}
				data = append(data, bytes.TrimPrefix(v, []byte(" "))...)
			}
			continue
		}
		if len(data) == 0 {
			data = nil
			continue
		}
		if stop, err := onEvent(data); err != nil || stop {
			return e.inStream(resp.Header, err)
		}
		data = nil
	}
	if err := lines.Err(); err != nil {
		if ctx.Err() != nil {
			return err
		}
		return &Error{Kind: KindUnavailable, Err: fmt.Errorf("read the stream: %w", err)}
	}
	if len(data) > 0 {
		_, err := onEvent(data)
		return e.inStream(resp.Header, err)
	}
	return nil
}

// decode reads one event. A member of an unexpected type is logged and left
// out, and the rest still counts: a change to something nobody reads must
// not stop every reply. An event that is not JSON fails the call.
func (e endpoint) decode(data []byte, v any) error {
	err := json.Unmarshal(data, v)
	if mismatch, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		if e.log != nil {
			e.log.Warn("an event of the stream has an unexpected shape", "url", e.url, "member", mismatch.Field, "got", mismatch.Value)
		}
		return nil
	}
	if err != nil {
		return &Error{Kind: KindUnavailable, Err: fmt.Errorf("decode an event of the stream: %w", err)}
	}
	return nil
}

// count is a number of tokens that a provider may leave out: a member that
// is absent, null or not a whole number is not reported, unlike a 0.
type count struct {
	n        int64
	reported bool
}

func (c *count) UnmarshalJSON(b []byte) error {
	// Never an error: usage of another shape must not fail the reply.
	var n *int64
	if json.Unmarshal(b, &n) != nil || n == nil || *n < 0 {
		*c = count{}
		return nil
	}
	*c = count{n: *n, reported: true}
	return nil
}

// inStream completes an error that came inside a stream: the request id is
// in the response's header.
func (e endpoint) inStream(h http.Header, err error) error {
	if we, ok := errors.AsType[*wireError](err); ok && we.requestID == "" {
		we.requestID = requestID(h)
	}
	return err
}

// errCut is a stream that ended before its last event.
var errCut = fmt.Errorf("the stream ended before the reply did: %w", io.ErrUnexpectedEOF)

// wireError is a failure as a provider reported it, by status or inside a
// stream that began with 200.
type wireError struct {
	status                        int
	typ, code, message, requestID string
	// param is the member of the request that it is about, where it says so.
	param      string
	retryAfter time.Duration
}

func (e *wireError) Error() string {
	switch {
	case e.typ == "":
		return cmp.Or(e.message, "no message")
	case e.message == "":
		return e.typ
	default:
		return e.typ + ": " + e.message
	}
}

// errorObject is the error object of all the providers: Google's has a
// status and details, OpenRouter's a typed metadata.error_type.
type errorObject struct {
	Message string          `json:"message"`
	Type    string          `json:"type"`
	Code    json.RawMessage `json:"code"`
	Status  string          `json:"status"`
	Param   json.RawMessage `json:"param"`
	Details []struct {
		Reason     string `json:"reason"`
		RetryDelay string `json:"retryDelay"`
	} `json:"details"`
	Metadata struct {
		ErrorType string `json:"error_type"`
	} `json:"metadata"`
}

// decodeError reads an error body, or the event that carries an error in a
// stream; status is 0 for the latter. ChatGPT's admission errors have no error
// object, only {"detail": ...}; the Responses API's error event has the
// code and the message at the top, and response.failed has the object
// inside the response.
func decodeError(status int, h http.Header, body []byte) *wireError {
	var b struct {
		Error    json.RawMessage `json:"error"`
		Detail   json.RawMessage `json:"detail"`
		Message  string          `json:"message"`
		Code     json.RawMessage `json:"code"`
		Response struct {
			Error *errorObject `json:"error"`
		} `json:"response"`
		RequestID string `json:"request_id"`
	}
	// A member of another type leaves the rest readable.
	broken := json.Unmarshal(body, &b)
	o := cmp.Or(b.Response.Error, &errorObject{Message: b.Message, Code: b.Code})
	if _, notJSON := errors.AsType[*json.SyntaxError](broken); notJSON && !bytes.Contains(body, []byte("<")) {
		o.Message = strings.TrimSpace(string(body[:min(len(body), 500)])) // a line of text, and no web page
	}
	if len(b.Error) > 0 && string(b.Error) != "null" {
		o = &errorObject{}
		if json.Unmarshal(b.Error, o) != nil && b.Error[0] != '{' {
			o.Message = plain(b.Error) // some servers send no more than a sentence
		}
	}
	e := &wireError{
		status: status, message: o.Message, requestID: cmp.Or(requestID(h), b.RequestID),
		typ: cmp.Or(o.Metadata.ErrorType, o.Type, o.Status), code: plain(o.Code), param: plain(o.Param), retryAfter: retryAfter(h),
	}
	for _, d := range slices.Backward(o.Details) {
		e.code = cmp.Or(d.Reason, e.code)
		if wait, err := time.ParseDuration(d.RetryDelay); err == nil {
			e.retryAfter = max(wait, e.retryAfter) // Google says it here, and in no header
		}
	}
	if e.message == "" {
		e.message = plain(b.Detail)
	}
	e.message = hideKey(e.message)
	// OpenRouter and Google put the HTTP status into the code, which is all
	// there is to it when the error comes inside a stream.
	if n, err := strconv.Atoi(e.code); err == nil && n >= 400 && n < 600 {
		e.status, e.code = cmp.Or(e.status, n), ""
	}
	return e
}

// plain is a JSON string's value, or any other value's text.
func plain(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func requestID(h http.Header) string {
	return cmp.Or(h.Get("x-request-id"), h.Get("x-oai-request-id"), h.Get("request-id"), h.Get("x-generation-id"))
}

// longestWait is more than any provider asks for: an allowance is given anew after a
// week at the latest.
const longestWait = 7 * 24 * time.Hour

// retryAfter is how long a provider wants to be left alone, which it says in seconds
// or as a time by its own clock.
func retryAfter(h http.Header) time.Duration {
	said := h.Get("Retry-After")
	if n, err := strconv.ParseFloat(said, 64); err == nil && n > 0 {
		return time.Duration(min(n, longestWait.Seconds()) * float64(time.Second))
	}
	until, err := http.ParseTime(said)
	now, err2 := http.ParseTime(h.Get("Date"))
	if err != nil || err2 != nil {
		return 0
	}
	return min(max(until.Sub(now), 0), longestWait)
}

// The providers' names for failures that matter to the fallback policy. An
// error inside a stream often has nothing else to tell it by.
var (
	authCodes = []string{"invalid_api_key", "authentication_error", "authentication", "UNAUTHENTICATED", "permission_error", "PERMISSION_DENIED"}
	rateCodes = []string{"rate_limit_exceeded", "rate_limit_error", "slow_down", "RATE_LIMIT_EXCEEDED", "RESOURCE_EXHAUSTED"}
	downCodes = []string{
		"server_error", "server_is_overloaded", "api_error", "timeout_error", "overloaded_error",
		"server", "timeout", "provider_overloaded", "provider_unavailable", "INTERNAL", "UNAVAILABLE", "DEADLINE_EXCEEDED",
	}
)

// hide takes the key out of what a provider said.
func (a Access) hide(s string) string {
	// A shorter one only stands in for a key, and may be a part of any word.
	if len(a.Key) >= 4 {
		s = strings.ReplaceAll(s, a.Key, "…")
	}
	return hideKey(s)
}

// classify is that of a provider that was called with a.
func (a Access) classify(provider string, err error) error {
	if we, ok := errors.AsType[*wireError](err); ok {
		we.message = a.hide(we.message)
	}
	err = classify(provider, err)
	if e, ok := errors.AsType[*Error](err); ok {
		e.Name = a.Name
	}
	return err
}

// classify turns a failure into an Error.
func classify(provider string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if e, ok := errors.AsType[*Error](err); ok {
		e.Provider = provider
		return e
	}
	e := &Error{Kind: KindUnknown, Provider: provider, Err: err}
	text := err.Error()
	var names []string
	if we, ok := errors.AsType[*wireError](err); ok {
		e.Status, e.Code, e.RequestID, e.RetryAfter = we.status, we.code, we.requestID, we.retryAfter
		names = []string{we.typ, we.code}
		text += " " + we.typ + " " + we.code
	}
	is := func(codes []string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return slices.Contains(codes, n) })
	}
	switch {
	case strings.Contains(text, "usage_limit_exceeded"), strings.Contains(text, "insufficient_quota"),
		strings.Contains(text, "credit balance is too low"), e.Status == http.StatusPaymentRequired:
		// OpenAI says that an account has no credit with a 429, Anthropic
		// with a 400, OpenRouter with a 402. Waiting a moment cures none.
		e.Kind = KindLimit
	case strings.Contains(text, "usage_unavailable") || strings.Contains(text, "user_unavailable"):
		e.Kind = KindUnavailable
	case e.Status == http.StatusForbidden && namesNoModel(strings.ToLower(text)):
		// Some gateways say with a permission_error that they do not have a model. The
		// key is good, and so are their other models.
		e.Kind = KindNoModel
	case e.Status == http.StatusUnauthorized || is(authCodes) || geminiKeyRefused(text):
		e.Kind = KindAuth
	case e.Status == http.StatusTooManyRequests || is(rateCodes):
		e.Kind = KindRateLimited
	case e.Status >= 500 || is(downCodes):
		e.Kind = KindUnavailable
	case e.Status >= 400:
		e.Kind = refusal(provider, e.Status, text)
	case isNetwork(err):
		e.Kind = KindUnavailable
	}
	return e
}

// refusal tells a request that is refused for what it is from one that this model
// cannot be asked at all. There is no common way to say the latter.
func refusal(provider string, status int, text string) ErrorKind {
	text = strings.ToLower(text)
	switch {
	case strings.Contains(text, "support tool"): // Ollama's, and OpenRouter's with a 404
		return KindNoTools
	case strings.Contains(text, "support image"): // so does OpenRouter with this
		return KindBadRequest
	case namesNoModel(text), status == http.StatusNotFound && IsCompatible(provider):
		return KindNoModel
	}
	return KindBadRequest
}

// namesNoModel reports whether an error, in small letters, says that there is no
// such model. That it is not found is not enough: other things are not found too.
func namesNoModel(text string) bool {
	return strings.Contains(text, "no endpoints found") || strings.Contains(text, "model") &&
		slices.ContainsFunc([]string{"not found", "not_found", "not exist", "no such model", "unknown model", "invalid model", "not a valid model", "supported api model names" /* DeepSeek's */, "not support the requested model" /* TokenFlux's */},
			func(s string) bool { return strings.Contains(text, s) })
}

func isNetwork(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF)
}

// keyPiece finds an API key in an error: OpenAI's answer to a wrong one
// repeats its first and last characters. Neither the log nor an Error holds
// any of it.
var keyPiece = regexp.MustCompile(`\bsk-[^\s"]+`)

func hideKey(s string) string { return keyPiece.ReplaceAllString(s, "sk-…") }

// turn is a message ready for a wire format: its reasoning is decoded, and
// is only what goes back to this model.
type turn struct {
	Message
	reasoning []reasoningPart
}

// reasoningPart is one block of a model's reasoning as the transcript keeps
// it. It is stored, so its names stay. Metadata holds what the provider needs
// back untouched, by the wire format's name.
type reasoningPart struct {
	ID       string                       `json:"id,omitempty"`
	Text     string                       `json:"text"`
	Format   string                       `json:"format,omitempty"`
	Model    string                       `json:"model,omitempty"`
	Metadata map[string]map[string]string `json:"providerMetadata,omitempty"`
}

// turnsOf checks the conversation and drops what the target must not get.
func turnsOf(t Target, msgs []Message, log *slog.Logger) ([]turn, error) {
	out := make([]turn, 0, len(msgs))
	for _, m := range msgs {
		tn := turn{Message: m}
		switch m.Role {
		case RoleUser, RoleDeveloper:
		case RoleAssistant:
			for _, r := range m.Reasoning {
				if !t.Takes(r) {
					continue
				}
				var parts []reasoningPart
				if err := json.Unmarshal(r.Data, &parts); err != nil {
					// Every measured model takes a turn without its reasoning,
					// and failing here would fail every later turn too.
					if log != nil {
						log.Warn("stored reasoning is unreadable and was left out", "target", t.String(), "error", err)
					}
					continue
				}
				tn.reasoning = append(tn.reasoning, parts...)
			}
		case RoleTool:
			if m.Result == nil {
				return nil, errors.New("a tool message without a result")
			}
		default:
			return nil, fmt.Errorf("unknown role %q", m.Role)
		}
		out = append(out, tn)
	}
	return out, nil
}

// Takes reports whether a model is sent this reasoning. It goes back only to the model
// that wrote it, in its own format; from any other model it is dropped, never turned
// into text.
//
// Claude binds a thinking block to the content that preceded it; the tail that did is not
// part of the transcript, so a replayed block is a 400. Claude gets none back; a turn
// without one is accepted. That is so wherever Claude is reached by Anthropic's API; the
// other models that are do want theirs back.
func (t Target) Takes(r Reasoning) bool {
	claude := t.Provider == ProviderAnthropic ||
		CompatibleAPI(t.Provider) == APIAnthropic && strings.Contains(strings.ToLower(t.Model), "claude")
	return r.Provider == t.Provider && strings.EqualFold(r.Model, t.Model) && !claude
}

// empty reports an assistant message with nothing to send.
func (t turn) empty() bool { return t.Text == "" && len(t.ToolCalls) == 0 && len(t.reasoning) == 0 }

// Read returns what people can read of the reasoning, and whether some of it only
// its provider can: it came encrypted, or as no more than a signature.
func (r Reasoning) Read() (text string, sealed bool) {
	var parts []reasoningPart
	if json.Unmarshal(r.Data, &parts) != nil {
		return "", true
	}
	for _, p := range parts {
		if p.Text != "" && text != "" {
			text += "\n\n"
		}
		text += p.Text
		anthropic, google := p.Metadata["anthropic"], p.Metadata["google"]
		// Gemini signs its calls too, which is a thought of its own that has no text.
		if p.Metadata["openai"]["reasoningEncryptedContent"] != "" || anthropic["redactedData"] != "" ||
			p.Text == "" && (anthropic["signature"] != "" || google["thoughtSignature"] != "") ||
			strings.Contains(p.Metadata["openai-chat"]["reasoning_details"], `"reasoning.encrypted"`) {
			sealed = true
		}
	}
	return text, sealed
}

// sealReasoning encodes a reply's reasoning for the transcript.
func sealReasoning(t Target, parts []reasoningPart) ([]Reasoning, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(parts)
	if err != nil {
		return nil, fmt.Errorf("encode the reasoning: %w", err)
	}
	return []Reasoning{{Provider: t.Provider, Model: t.Model, Data: raw}}, nil
}

// newToolCall reads a call's arguments as the model wrote them. Nothing at
// all is a call without arguments; text that is not a JSON object is kept
// raw, so the model is told instead of the tool running on it.
func newToolCall(id, name, args string) ToolCall {
	args = strings.TrimSpace(args)
	if args == "" {
		args = "{}"
	}
	var compact bytes.Buffer
	if args[0] != '{' || !utf8.ValidString(args) || json.Compact(&compact, []byte(args)) != nil {
		return ToolCall{ID: id, Name: name, Raw: args}
	}
	return ToolCall{ID: id, Name: name, Args: compact.Bytes()}
}

// object is the arguments for a call going back. Arguments that were not
// JSON go as an empty object: a provider refuses the whole request over
// one, and the result already told the model.
func (c ToolCall) object() json.RawMessage {
	if c.Raw != "" || len(c.Args) == 0 {
		return json.RawMessage("{}")
	}
	return c.Args
}

// apart are the pictures of a step's results, for the providers whose results are nothing but
// text: a message of their own, in parts. Each result's stand behind the line that it begins
// with, which says what it is of. A model that looks at several at once would otherwise have
// to guess which is which.
func apart(lead string, results []turn) []Message {
	out := []Message{{Text: lead}}
	for _, r := range results {
		first, _, _ := strings.Cut(r.Result.Text, "\n")
		out = append(out, Message{Text: first, Pictures: r.Pictures})
	}
	return out
}

// functionTools describes the tools in OpenAI's two formats' terms.
func functionTools(tools []Tool) []object {
	out := make([]object, 0, len(tools))
	for _, t := range tools {
		f := object{"name": t.Name, "parameters": t.Parameters}
		if t.Description != "" {
			f["description"] = t.Description
		}
		out = append(out, f)
	}
	return out
}

// newCallID names a call the provider gave no id.
func newCallID() string { return "call_" + strings.ReplaceAll(uuid.NewString(), "-", "") }

func (r Request) delta(s string) {
	if r.OnDelta != nil && s != "" {
		r.OnDelta(s)
	}
}

// geminiKeyRefused reads Gemini's answer to a bad key, which is a 400 and
// not a 401.
func geminiKeyRefused(body string) bool {
	return strings.Contains(body, "API_KEY_INVALID") || strings.Contains(body, "API key not valid")
}
