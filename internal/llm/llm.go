// Package llm is the model client. The providers' wire formats appear only
// here; the rest of the core speaks in this package's request, result and
// error types.
//
// Every call streams: ChatGPT refuses requests that do not.
package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Providers.
const (
	// ProviderChatGPT is the owner's ChatGPT subscription.
	ProviderChatGPT    = "chatgpt"
	ProviderAnthropic  = "anthropic"
	ProviderOpenAI     = "openai"
	ProviderGemini     = "gemini"
	ProviderOpenRouter = "openrouter"
	// ProviderVocu makes speech, and has no models to talk with.
	ProviderVocu = "vocu"
)

// Providers are those with a protocol or an address of their own, in the order
// they are shown. Beside them there may be any number of compatible ones.
var Providers = []string{ProviderChatGPT, ProviderAnthropic, ProviderOpenAI, ProviderGemini, ProviderOpenRouter, ProviderVocu}

// compatible begins the id of a server that speaks as another provider does. There may
// be several, so each has an id of its own, and a name for people. Behind it comes which
// API the server speaks, but for OpenAI's, which was the only one at first.
const (
	compatible          = "compatible:"
	compatibleAnthropic = compatible + APIAnthropic + ":"
)

// The APIs that a compatible provider may speak: OpenAI's Chat Completions and
// Anthropic's Messages.
const (
	APIOpenAI    = "openai"
	APIAnthropic = "anthropic"
)

// NewCompatible returns an id for another one that speaks an API.
func NewCompatible(api string) string {
	if api == APIAnthropic {
		return compatibleAnthropic + uuid.NewString()
	}
	return compatible + uuid.NewString()
}

// IsCompatible reports whether a provider is such a server.
func IsCompatible(provider string) bool { return strings.HasPrefix(provider, compatible) }

// CompatibleAPI is the API that a compatible provider speaks, and empty for every other
// provider.
func CompatibleAPI(provider string) string {
	switch {
	case strings.HasPrefix(provider, compatibleAnthropic):
		return APIAnthropic
	case IsCompatible(provider):
		return APIOpenAI
	}
	return ""
}

// baseURLs are the providers' own addresses. ChatGPT's access token works on
// OpenAI's.
var baseURLs = map[string]string{
	ProviderChatGPT:    "https://api.openai.com/v1",
	ProviderAnthropic:  "https://api.anthropic.com/v1",
	ProviderOpenAI:     "https://api.openai.com/v1",
	ProviderGemini:     "https://generativelanguage.googleapis.com/v1beta",
	ProviderOpenRouter: "https://openrouter.ai/api/v1",
	ProviderVocu:       "https://v1.vocu.studio",
}

// Access is what it takes to call a provider.
type Access struct {
	// Key is the API key, or ChatGPT's access token. A compatible provider may
	// need none.
	Key string
	// BaseURL replaces the provider's own address; empty keeps it.
	BaseURL string
	// Name is what the user calls a compatible provider.
	Name string
}

func (a Access) base(provider string) string {
	if a.BaseURL == "" {
		return baseURLs[provider]
	}
	url := strings.TrimRight(a.BaseURL, "/")
	if CompatibleAPI(provider) == APIAnthropic && !strings.HasSuffix(url, "/v1") {
		url += "/v1" // Anthropic's own programs add it, so the addresses that services name are without
	}
	return url
}

func (a Access) header(provider string) map[string]string {
	if CompatibleAPI(provider) == APIAnthropic {
		provider = ProviderAnthropic
	}
	if a.Key == "" {
		if provider == ProviderAnthropic {
			return map[string]string{"anthropic-version": anthropicVersion}
		}
		return nil
	}
	switch provider {
	case ProviderAnthropic:
		return map[string]string{"x-api-key": a.Key, "anthropic-version": anthropicVersion}
	case ProviderGemini:
		return map[string]string{"x-goog-api-key": a.Key}
	case ProviderOpenRouter:
		return map[string]string{"Authorization": "Bearer " + a.Key, "X-Title": "Letterati"}
	}
	return map[string]string{"Authorization": "Bearer " + a.Key}
}

// Role of a message.
type Role string

// The roles. A developer message is a note from the core, not anyone's words.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleDeveloper Role = "developer"
	// RoleTool carries one tool result.
	RoleTool Role = "tool"
)

// Message is one message of the conversation.
type Message struct {
	Role Role
	Text string
	// Reasoning is sealed reasoning that came before Text in an assistant
	// message. It is sent back only to the model that wrote it.
	Reasoning []Reasoning
	// ToolCalls are the calls an assistant message made.
	ToolCalls []ToolCall
	// Result is a tool message's result.
	Result *ToolResult
	// Pictures go with a user message, behind its text, or with a tool's result.
	Pictures []Picture
}

// Picture is one that a model is shown. The caller sees to it that it is of a type
// and a size every provider takes.
type Picture struct {
	// ID is the caller's own for it.
	ID string
	// Type is image/jpeg, image/png or image/webp.
	Type string
	// Size is how many bytes Data has, or will have: it is filled in last.
	Size int
	Data []byte
	// OnWhite asks whoever fills in Data to lay the picture on white where it lets
	// something through, which some models take for black.
	OnWhite bool
}

func (p Picture) base64() string { return base64.StdEncoding.EncodeToString(p.Data) }

func (p Picture) url() string { return "data:" + p.Type + ";base64," + p.base64() }

// Tool describes a tool to the model.
type Tool struct {
	Name        string
	Description string
	// Parameters is the JSON Schema of the arguments, an object.
	Parameters json.RawMessage
}

// ToolCall is a call the model asked for.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Args is the arguments object. Raw holds arguments that were not JSON,
	// as the model sent them.
	Args json.RawMessage `json:"args,omitempty"`
	Raw  string          `json:"raw,omitempty"`
}

// ToolResult answers one call.
type ToolResult struct {
	CallID  string `json:"call_id"`
	Name    string `json:"name"`
	Text    string `json:"text"`
	IsError bool   `json:"is_error,omitempty"`
}

// Reasoning is one model's reasoning in its own format, opaque outside this
// package.
type Reasoning struct {
	Provider string          `json:"provider"`
	Model    string          `json:"model"`
	Data     json.RawMessage `json:"data"`
}

// Request is one model call.
type Request struct {
	// System is the stable prefix.
	System   string
	Messages []Message
	// CacheKey groups requests that share a prefix.
	CacheKey string
	// History counts the leading messages that stay the same in the next
	// request. An Anthropic request puts its second cache breakpoint on the
	// last of them; 0 puts none.
	History int
	// NoteLead opens a developer message that has to go as a user message:
	// it says that the note is nobody's words. Anthropic needs it when the
	// transcript ends with the model's own message, and Gemini when the
	// request holds nothing but notes.
	NoteLead string
	// PicturesLead opens a user message with the pictures of the tool results
	// before it, for the providers whose results are nothing but text.
	PicturesLead string
	// Tools are offered to the model. NoTools keeps them in the request,
	// which the calls already in the history need, but lets the model call
	// none.
	Tools   []Tool
	NoTools bool
	// Search has the provider search the web for what the messages ask, and the
	// reply say where it comes from. Only a target that Searches takes it, and
	// without tools.
	Search bool
	// OnDelta, when set, receives text as it streams.
	OnDelta func(string)
}

// Target is the model a call goes to.
type Target struct {
	Provider string
	Model    string
	// Effort is the reasoning effort, empty for the model's default.
	Effort string
}

// SmallestContext is how many tokens a model has to take, the reply included. Everything
// an agent is told is made to fit into that, and nothing asks how much more one takes.
// Many are said to take 128,000 that take 131,072.
const SmallestContext = 128_000

// MaxReply caps the reply of a model of OpenRouter's or a compatible provider's, reasoning
// included: some hosts' reasoning never ends.
const MaxReply = 16384

// Searches reports whether a model can search the web by what its provider has for
// that: a tool of the provider's own or, at OpenRouter, a plugin that does it for any
// model.
func (t Target) Searches() bool {
	switch t.Provider {
	case ProviderChatGPT, ProviderOpenAI, ProviderOpenRouter:
		return true
	case ProviderGemini:
		return strings.HasPrefix(t.Model, "gemini-") // the open models there, such as Gemma, have no such tool
	}
	return false
}

// Same reports whether both are one model, whatever else is known of it.
func (t Target) Same(o Target) bool { return t.Provider == o.Provider && t.Model == o.Model }

func (t Target) String() string { return t.Provider + ":" + t.Model }

// Usage counts the tokens of one call.
type Usage struct {
	// Input is all of the input: what was read from the cache and written
	// to it included.
	Input int64
	// Cached is what was read from the cache. CachedUnreported says that the
	// provider's answer had no such count, so that its 0 says nothing.
	Cached           int64
	CachedUnreported bool
	// Written is what was written to the cache, and WrittenHour the part of
	// it kept an hour. WrittenReported says that the provider told the
	// writes: without it, 0 is not a count.
	Written         int64
	WrittenHour     int64
	WrittenReported bool
	Output          int64
	Reasoning       int64
}

// Source is a page that a search found.
type Source struct{ Title, URL string }

// Result is a finished call.
type Result struct {
	Text string
	// Sources are the pages that a search came upon, each once.
	Sources   []Source
	Reasoning []Reasoning
	ToolCalls []ToolCall
	Usage     Usage
	// Truncated means the reply hit the length limit; tool calls in it are
	// void.
	Truncated bool
}

// source notes a page, unless it is there already.
func (r *Result) source(title, url string) {
	if url != "" && !slices.ContainsFunc(r.Sources, func(s Source) bool { return s.URL == url }) {
		r.Sources = append(r.Sources, Source{Title: title, URL: url})
	}
}

// ErrorKind classifies a failed call.
type ErrorKind string

const (
	// KindNotConnected means that the provider has no credentials.
	KindNotConnected ErrorKind = "not_connected"
	// KindAuth means that the credentials were refused.
	KindAuth ErrorKind = "auth"
	// KindLimit means that the subscription's allowance or the account's
	// credit is used up.
	KindLimit ErrorKind = "limit"
	// KindRateLimited means too many requests at the moment.
	KindRateLimited ErrorKind = "rate_limited"
	// KindUnavailable is a failure on the way or on the provider's side.
	KindUnavailable ErrorKind = "unavailable"
	// KindBadRequest means that the request itself was refused.
	KindBadRequest ErrorKind = "bad_request"
	// KindNoModel means that the provider has no such model, or has it no more,
	// and KindNoTools that the model calls no tools.
	KindNoModel ErrorKind = "no_model"
	KindNoTools ErrorKind = "no_tools"
	// KindEffort means that the model does not take the effort that was asked for.
	KindEffort ErrorKind = "effort"
	// KindContext means that the model takes less than SmallestContext by the provider's
	// list, or that this does not say, and that the user has not said that it will do. Only
	// internal/models tells it.
	KindContext ErrorKind = "context"
	// KindUnknown is anything else.
	KindUnknown ErrorKind = "unknown"
)

// Error is a classified model failure.
type Error struct {
	Kind     ErrorKind
	Provider string
	// Name is what the user calls the provider, if it is a compatible one.
	Name   string
	Status int
	// Code is the provider's error code when there is one.
	Code string
	// RequestID is the provider's id for the request.
	RequestID string
	// RetryAfter is how long the provider wants to be left alone; 0 when it did
	// not say.
	RetryAfter time.Duration
	// Context is how many tokens the model takes by the list, with KindContext; 0 where
	// that does not say.
	Context int
	Err     error
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s", e.Provider, e.Kind)
	if e.Status != 0 {
		fmt.Fprintf(&b, " (HTTP %d)", e.Status)
	}
	if e.Code != "" {
		fmt.Fprintf(&b, " %s", e.Code)
	}
	if e.RequestID != "" {
		fmt.Fprintf(&b, " request %s", e.RequestID)
	}
	if e.Err != nil {
		fmt.Fprintf(&b, ": %v", e.Err)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Err }

// Retryable reports whether trying the same model again may help.
func (e *Error) Retryable() bool { return e.Kind == KindUnavailable || e.Kind == KindRateLimited }

// Elsewhere reports whether another model may do what this one did not. A request
// that is refused for what it is would be refused there too.
func (e *Error) Elsewhere() bool { return e.Kind != KindBadRequest }

// OfProvider reports whether it is the same with every model of the provider.
func (k ErrorKind) OfProvider() bool {
	return k == KindNotConnected || k == KindAuth || k == KindLimit
}

// Passes reports whether it may be over in a while without anybody's doing.
func (k ErrorKind) Passes() bool {
	return k == KindUnknown || k == KindUnavailable || k == KindRateLimited
}

// NeedsUser reports whether it stays so until the user does something about it.
func (k ErrorKind) NeedsUser() bool { return k.OfProvider() || k == KindNoModel || k == KindEffort }

// Client calls the providers, each in its own wire format.
type Client struct {
	http   *http.Client
	access func(ctx context.Context, provider string) (Access, error)
	log    *slog.Logger
}

// NewClient returns a client. access is asked before every call, so that a
// token can be renewed; its error is a *Error when the provider is not
// connected.
func NewClient(access func(ctx context.Context, provider string) (Access, error), log *slog.Logger) *Client {
	return &Client{http: &http.Client{}, access: access, log: log}
}

// Generate makes one streamed call.
func (c *Client) Generate(ctx context.Context, t Target, req Request) (Result, error) {
	access, err := c.access(ctx, t.Provider)
	if err != nil {
		return Result{}, classify(t.Provider, err)
	}
	turns, err := turnsOf(t, req.Messages, c.log)
	if err == nil && req.Search && !t.Searches() {
		err = errors.New("this model cannot search the web") // it would answer from memory
	}
	if err != nil {
		return Result{}, &Error{Kind: KindBadRequest, Provider: t.Provider, Err: err}
	}
	e := endpoint{url: access.base(t.Provider), access: access, header: access.header(t.Provider), client: c.http, log: c.log}
	var res Result
	switch t.Provider {
	case ProviderChatGPT, ProviderOpenAI:
		e.url += "/responses"
		res, err = e.responses(ctx, t, req, turns)
	case ProviderOpenRouter:
		e.url += "/chat/completions"
		res, err = e.chat(ctx, t, req, chatBody(t, req, turns))
	case ProviderAnthropic:
		e.url += "/messages"
		res, err = e.messages(ctx, t, req, messagesBody(t, req, turns))
	case ProviderGemini:
		e.url += "/models/" + t.Model + ":streamGenerateContent?alt=sse"
		res, err = e.generateContent(ctx, t, req, turns)
	default:
		if !IsCompatible(t.Provider) {
			err = &Error{Kind: KindBadRequest, Err: errors.New("unknown provider")}
			break
		}
		if CompatibleAPI(t.Provider) == APIAnthropic {
			e.url += "/messages"
			res, err = e.compatibleMessages(ctx, t, req, turns)
			break
		}
		e.url += "/chat/completions"
		res, err = e.compatible(ctx, t, req, turns)
	}
	if IsCompatible(t.Provider) {
		for i, call := range res.ToolCalls {
			res.ToolCalls[i].Args = typed(call, req.Tools)
		}
	}
	if err != nil {
		err = access.classify(t.Provider, err)
		if e, ok := errors.AsType[*Error](err); ok && e.Kind == KindBadRequest && t.Effort != "" && refusesEffort(e) {
			e.Kind = KindEffort
		}
		return Result{}, err
	}
	return res, nil
}
