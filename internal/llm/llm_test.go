package llm_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/llm"
)

// provider is a stand-in for all of them: it keeps what it was sent and
// gives one fixed answer.
type provider struct {
	*httptest.Server
	path   string
	header http.Header
	body   map[string]any
}

func answering(t *testing.T, status int, events ...string) *provider {
	t.Helper()
	p := &provider{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.path, p.header, p.body = r.URL.Path, r.Header.Clone(), nil
		_ = json.NewDecoder(r.Body).Decode(&p.body)
		w.Header().Set("x-request-id", "req_1")
		w.WriteHeader(status)
		for _, e := range events {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *provider) generate(t *testing.T, name string, req llm.Request) (llm.Result, error) {
	t.Helper()
	return p.ask(t, llm.Target{Provider: name, Model: "m-1"}, req)
}

func (p *provider) ask(t *testing.T, target llm.Target, req llm.Request) (llm.Result, error) {
	t.Helper()
	c := llm.NewClient(func(context.Context, string) (llm.Access, error) {
		return llm.Access{Key: "k-1", BaseURL: p.URL}, nil
	}, slog.New(slog.DiscardHandler))
	return c.Generate(t.Context(), target, req)
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func want(t *testing.T, what string, got any, wanted string) {
	t.Helper()
	if g := asJSON(t, got); g != wanted {
		t.Errorf("%s:\n got %s\nwant %s", what, g, wanted)
	}
}

// One answer in each format: a thought, a word and a call.
var answers = map[string][]string{
	llm.ProviderOpenAI: {
		`{"type":"response.created","response":{"model":"m-1"}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","encrypted_content":"SEALED","summary":[]}}`,
		`{"type":"response.output_text.delta","delta":"Hel"}`,
		`{"type":"response.output_text.delta","delta":"lo"}`,
		`{"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\"hue\": 40}"}`,
		`{"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","call_id":"c1","name":"choose"}}`,
		`{"type":"response.completed","response":{"usage":{"input_tokens":20,"output_tokens":5,"input_tokens_details":{"cached_tokens":4}}}}`,
	},
	llm.ProviderOpenRouter: {
		`{"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.text","text":"h"}]}}]}`,
		`{"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.text","text":"m","signature":"SEALED"}]}}]}`,
		`{"choices":[{"delta":{"content":"Hello"}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"choose","arguments":"{\"hue\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":" 40}"}}]},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":4}}}`,
		`[DONE]`,
	},
	llm.ProviderAnthropic: {
		`{"type":"message_start","message":{"id":"msg","model":"m-1","usage":{"input_tokens":10,"cache_read_input_tokens":4,"cache_creation_input_tokens":6}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"SEALED"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hello"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"c1","name":"choose"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"hue\": 40}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	},
	llm.ProviderGemini: {
		`{"candidates":[{"content":{"parts":[{"text":"hm","thought":true}]}}],"modelVersion":"m-1"}`,
		`{"candidates":[{"content":{"parts":[{"text":"Hello"}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"functionCall":{"id":"c1","name":"choose","args":{"hue":40}},"thoughtSignature":"SEALED"}]},"finishReason":"STOP"}],` +
			`"usageMetadata":{"promptTokenCount":20,"cachedContentTokenCount":4,"candidatesTokenCount":5}}`,
	},
	local: {
		`{"choices":[{"delta":{"role":"assistant","content":null,"reasoning_content":"SEA"}}]}`,
		`{"choices":[{"delta":{"reasoning_content":"LED"}}]}`,
		`{"choices":[{"delta":{"content":"Hello"}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"choose","arguments":"{\"hue\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":" 40}"}}]},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":4}}}`,
		`[DONE]`,
	},
}

// local and nest are the ids of compatible providers: one speaks as OpenAI does, the
// other as Anthropic.
const (
	local = "compatible:1"
	nest  = "compatible:anthropic:1"
)

func init() {
	answers[llm.ProviderChatGPT] = answers[llm.ProviderOpenAI]
	answers[nest] = answers[llm.ProviderAnthropic]
}

func TestEveryProviderIsReadAlike(t *testing.T) {
	for _, name := range append(slices.DeleteFunc(slices.Clone(llm.Providers), llm.OnlySpeaks), local, nest) {
		t.Run(name, func(t *testing.T) {
			p := answering(t, http.StatusOK, answers[name]...)
			var streamed strings.Builder
			res, err := p.generate(t, name, llm.Request{
				Messages: []llm.Message{{Role: llm.RoleUser, Text: "Hi"}},
				OnDelta:  func(s string) { streamed.WriteString(s) },
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != "Hello" || streamed.String() != "Hello" {
				t.Errorf("text %q, streamed %q", res.Text, streamed.String())
			}
			want(t, "calls", res.ToolCalls, `[{"id":"c1","name":"choose","args":{"hue":40}}]`)
			if u := res.Usage; u.Input != 20 || u.Cached != 4 || u.Output != 5 {
				t.Errorf("usage %+v", u)
			}
			if len(res.Reasoning) != 1 || !strings.Contains(string(res.Reasoning[0].Data), "SEALED") {
				t.Errorf("reasoning %s", asJSON(t, res.Reasoning))
			}
			if auth := p.header.Get("Authorization") + p.header.Get("x-api-key") + p.header.Get("x-goog-api-key"); !strings.HasSuffix(auth, "k-1") {
				t.Errorf("the key was not sent: %v", p.header)
			}
		})
	}
}

// conversation has every kind of message, and a note at its end that is not
// part of the history.
func conversation(provider string) llm.Request {
	return llm.Request{
		System: "S",
		Messages: []llm.Message{
			{Role: llm.RoleDeveloper, Text: "N1"},
			{Role: llm.RoleUser, Text: "U1"},
			{
				Role: llm.RoleAssistant, Text: "A1",
				Reasoning: []llm.Reasoning{{Provider: provider, Model: "m-1", Data: sealed[provider]}},
				ToolCalls: []llm.ToolCall{{ID: "c1", Name: "t", Args: json.RawMessage(`{"a":1}`)}, {ID: "c2", Name: "t", Raw: "nonsense"}},
			},
			{Role: llm.RoleTool, Result: &llm.ToolResult{CallID: "c1", Name: "t", Text: "R1"}},
			{Role: llm.RoleTool, Result: &llm.ToolResult{CallID: "c2", Name: "t", Text: "R2", IsError: true}},
			{Role: llm.RoleDeveloper, Text: "N2"},
		},
		History: 5, CacheKey: "ctx-1",
		Tools: []llm.Tool{{Name: "t", Description: "d", Parameters: json.RawMessage(`{"type":"object"}`)}},
	}
}

// sealed is reasoning as each format stores it. These names are in databases.
var sealed = map[string]json.RawMessage{
	llm.ProviderOpenAI:     json.RawMessage(`[{"id":"rs_1","text":"","providerMetadata":{"openai":{"itemId":"rs_1","reasoningEncryptedContent":"E"}}}]`),
	llm.ProviderOpenRouter: json.RawMessage(`[{"text":"","providerMetadata":{"openai-chat":{"reasoning_details":"[{\"type\":\"reasoning.encrypted\",\"data\":\"E\"}]"}}}]`),
	llm.ProviderAnthropic:  json.RawMessage(`[{"text":"","providerMetadata":{"anthropic":{"signature":"E"}}}]`),
	local:                  json.RawMessage(`[{"text":"E","format":"openai-chat-v1"}]`),
	nest:                   json.RawMessage(`[{"text":"","providerMetadata":{"anthropic":{"signature":"E"}}}]`),
	llm.ProviderGemini:     json.RawMessage(`[{"text":"","providerMetadata":{"google":{"callId":"c1","thoughtSignature":"E"}}}]`),
}

func TestReasoningIsReadOrSealed(t *testing.T) {
	for provider, data := range sealed {
		text, is := llm.Reasoning{Data: data}.Read()
		if plain := provider == local; is == plain || plain != (text == "E") {
			t.Errorf("%s: %q %v", provider, text, is)
		}
	}
	if text, is := (llm.Reasoning{Data: json.RawMessage(`[{"text":"A","providerMetadata":{"anthropic":{"signature":"E"}}},{"text":"B"}]`)}).Read(); text != "A\n\nB" || is {
		t.Errorf("both parts: %q %v", text, is)
	}
}

func TestRequestsInEachFormat(t *testing.T) {
	for name, parts := range map[string]map[string]string{
		llm.ProviderOpenAI: {
			"input": `[{"content":[{"text":"S","type":"input_text"}],"role":"developer"},` +
				`{"content":"N1","role":"developer"},` +
				`{"content":[{"text":"U1","type":"input_text"}],"role":"user"},` +
				`{"encrypted_content":"E","id":"rs_1","summary":[],"type":"reasoning"},` +
				`{"content":[{"text":"A1","type":"output_text"}],"role":"assistant"},` +
				`{"arguments":"{\"a\":1}","call_id":"c1","name":"t","type":"function_call"},` +
				`{"arguments":"{}","call_id":"c2","name":"t","type":"function_call"},` +
				`{"call_id":"c1","output":"R1","type":"function_call_output"},` +
				`{"call_id":"c2","output":"R2","type":"function_call_output"},` +
				`{"content":"N2","role":"developer"}]`,
			"store": `false`, "stream": `true`, "prompt_cache_key": `"ctx-1"`,
			"tools": `[{"description":"d","name":"t","parameters":{"type":"object"},"type":"function"}]`,
		},
		llm.ProviderOpenRouter: {
			"messages": `[{"content":"S","role":"system"},{"content":"N1","role":"developer"},{"content":"U1","role":"user"},` +
				`{"content":"A1","reasoning_details":[{"data":"E","type":"reasoning.encrypted"}],"role":"assistant","tool_calls":[` +
				`{"function":{"arguments":"{\"a\":1}","name":"t"},"id":"c1","type":"function"},` +
				`{"function":{"arguments":"{}","name":"t"},"id":"c2","type":"function"}]},` +
				`{"content":"R1","role":"tool","tool_call_id":"c1"},{"content":"R2","role":"tool","tool_call_id":"c2"},` +
				`{"content":"N2","role":"developer"}]`,
			"session_id": `"ctx-1"`,
		},
		// Only roles that everybody knows, in turns, and what was thought in the
		// member it came in.
		local: {
			"messages": `[{"content":"S","role":"system"},{"content":"N1\n\nU1","role":"user"},` +
				`{"content":"A1","reasoning_content":"E","role":"assistant","tool_calls":[` +
				`{"function":{"arguments":"{\"a\":1}","name":"t"},"id":"c1","type":"function"},` +
				`{"function":{"arguments":"{}","name":"t"},"id":"c2","type":"function"}]},` +
				`{"content":"R1","role":"tool","tool_call_id":"c1"},{"content":"R2","role":"tool","tool_call_id":"c2"},` +
				`{"content":"N2","role":"user"}]`,
			"tools":  `[{"function":{"description":"d","name":"t","parameters":{"type":"object"}},"type":"function"}]`,
			"stream": `true`, "stream_options": `{"include_usage":true}`, "max_tokens": `16384`, "model": `"m-1"`,
		},
		// Its thoughts go back as they came, and a note is no system message.
		nest: {
			"system": `[{"cache_control":{"ttl":"1h","type":"ephemeral"},"text":"S","type":"text"},{"text":"N1","type":"text"}]`,
			"messages": `[{"content":[{"text":"U1","type":"text"}],"role":"user"},` +
				`{"content":[{"signature":"E","thinking":"","type":"thinking"},{"text":"A1","type":"text"},{"id":"c1","input":{"a":1},"name":"t","type":"tool_use"},{"id":"c2","input":{},"name":"t","type":"tool_use"}],"role":"assistant"},` +
				`{"content":[{"content":"R1","tool_use_id":"c1","type":"tool_result"},` +
				`{"cache_control":{"type":"ephemeral"},"content":"R2","is_error":true,"tool_use_id":"c2","type":"tool_result"},` +
				`{"text":"N2","type":"text"}],"role":"user"}]`,
			"max_tokens": `16384`,
		},
		// Its thoughts are bound to what stood before them, so none go back.
		// The two breakpoints are what makes the next request cheap.
		llm.ProviderAnthropic: {
			"system": `[{"cache_control":{"ttl":"1h","type":"ephemeral"},"text":"S","type":"text"},{"text":"N1","type":"text"}]`,
			"messages": `[{"content":[{"text":"U1","type":"text"}],"role":"user"},` +
				`{"content":[{"text":"A1","type":"text"},{"id":"c1","input":{"a":1},"name":"t","type":"tool_use"},{"id":"c2","input":{},"name":"t","type":"tool_use"}],"role":"assistant"},` +
				`{"content":[{"content":"R1","tool_use_id":"c1","type":"tool_result"},` +
				`{"cache_control":{"type":"ephemeral"},"content":"R2","is_error":true,"tool_use_id":"c2","type":"tool_result"}],"role":"user"},` +
				`{"content":[{"text":"N2","type":"text"}],"role":"system"}]`,
			"tools": `[{"description":"d","input_schema":{"type":"object"},"name":"t"}]`,
		},
		llm.ProviderGemini: {
			"systemInstruction": `{"parts":[{"text":"S"},{"text":"N1"}]}`,
			"contents": `[{"parts":[{"text":"U1"}],"role":"user"},` +
				`{"parts":[{"text":"A1"},{"functionCall":{"args":{"a":1},"id":"c1","name":"t"},"thoughtSignature":"E"},{"functionCall":{"args":{},"id":"c2","name":"t"}}],"role":"model"},` +
				`{"parts":[{"functionResponse":{"id":"c1","name":"t","response":{"output":"R1"}}},{"functionResponse":{"id":"c2","name":"t","response":{"error":"R2"}}}],"role":"user"},` +
				`{"parts":[{"text":"\u003csystem\u003e\nN2\n\u003c/system\u003e"}],"role":"user"}]`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := answering(t, http.StatusOK, answers[name]...)
			if _, err := p.generate(t, name, conversation(name)); err != nil {
				t.Fatal(err)
			}
			for part, wanted := range parts {
				want(t, part, p.body[part], wanted)
			}
		})
	}
}

// A user's pictures are in the message. Those of a tool are in its result where a
// result can have some, and right behind the results of the step where it cannot.
// A search is asked for in the way of each provider that has one, and the pages come
// back once each.
func TestSearchingInEachFormat(t *testing.T) {
	cited := func(url, title string) string {
		return `{"type":"response.output_text.annotation.added","annotation":{"type":"url_citation","url":"` + url + `","title":"` + title + `","start_index":0,"end_index":4}}`
	}
	responses := []string{
		`{"type":"response.created","response":{"model":"m-1"}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"web_search_call","id":"ws_1","status":"completed"}}`,
		`{"type":"response.output_text.delta","delta":"It rains."}`,
		cited("https://a.example/1", "A"), cited("https://b.example/2", "B"), cited("https://a.example/1", "A"),
		`{"type":"response.output_text.annotation.added","annotation":{"type":"file_citation","file_id":"f"}}`,
		`{"type":"response.completed","response":{"usage":{"input_tokens":20,"output_tokens":5}}}`,
	}
	for name, one := range map[string]struct {
		model, body string
		events      []string
	}{
		llm.ProviderChatGPT: {"m-1", `"tools":[{"type":"web_search"}]`, responses},
		llm.ProviderOpenAI:  {"m-1", `"tools":[{"type":"web_search"}]`, responses},
		llm.ProviderGemini: {"gemini-1", `"tools":[{"google_search":{}}]`, []string{
			`{"candidates":[{"content":{"parts":[{"text":"It "}]},"groundingMetadata":{"groundingChunks":[{"web":{"uri":"https://a.example/1","title":"A"}}]}}]}`,
			`{"candidates":[{"content":{"parts":[{"text":"rains."}]},"finishReason":"STOP","groundingMetadata":{"webSearchQueries":["rain"],"groundingChunks":[{"web":{"uri":"https://a.example/1","title":"A"}},{"retrievedContext":{}},{"web":{"uri":"https://b.example/2","title":"B"}}]}}]}`,
		}},
		llm.ProviderOpenRouter: {"any/one", `"plugins":[{"id":"web"}]`, []string{
			`{"choices":[{"delta":{"content":"It rains.","annotations":[{"type":"url_citation","url_citation":{"url":"https://a.example/1","title":"A","content":"rain"}}]}}]}`,
			`{"choices":[{"delta":{"annotations":[{"type":"url_citation","url_citation":{"url":"https://a.example/1","title":"A"}},{"type":"url_citation","url_citation":{"url":"https://b.example/2","title":"B"}}]},"finish_reason":"stop"}]}`,
			`[DONE]`,
		}},
	} {
		p := answering(t, http.StatusOK, one.events...)
		req := llm.Request{System: "Look it up.", Messages: []llm.Message{{Role: llm.RoleUser, Text: "Does it rain?"}}, Search: true}
		res, err := p.ask(t, llm.Target{Provider: name, Model: one.model}, req)
		if err != nil || res.Text != "It rains." || !slices.Equal(res.Sources, []llm.Source{{Title: "A", URL: "https://a.example/1"}, {Title: "B", URL: "https://b.example/2"}}) {
			t.Errorf("%s: %+v %v", name, res, err)
		}
		if got := asJSON(t, p.body); !strings.Contains(got, one.body) {
			t.Errorf("%s was sent %s", name, got)
		}
		req.Search = false
		if _, err := p.ask(t, llm.Target{Provider: name, Model: one.model}, req); err != nil || strings.Contains(asJSON(t, p.body), one.body) {
			t.Errorf("%s searches unasked: %v", name, err)
		}
	}

	// Who cannot search is not asked to: it would answer from memory.
	for _, target := range []llm.Target{{Provider: llm.ProviderAnthropic, Model: "m"}, {Provider: local, Model: "m"}, {Provider: llm.ProviderGemini, Model: "gemma-4"}} {
		p := answering(t, http.StatusOK, answers[target.Provider]...)
		_, err := p.ask(t, target, llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: "Does it rain?"}}, Search: true})
		if e, _ := errors.AsType[*llm.Error](err); e == nil || e.Kind != llm.KindBadRequest || p.path != "" {
			t.Errorf("%s: %v, asked at %q", target, err, p.path)
		}
	}
}

func TestPicturesInEachFormat(t *testing.T) {
	picture := func(id string) []llm.Picture { return []llm.Picture{{ID: id, Type: "image/png", Data: []byte(id)}} }
	req := llm.Request{PicturesLead: "(pictures)", Messages: []llm.Message{
		{Role: llm.RoleUser, Text: "U", Pictures: picture("one")},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "t"}, {ID: "c2", Name: "t"}}},
		{Role: llm.RoleTool, Result: &llm.ToolResult{CallID: "c1", Name: "t", Text: "R1\nmore"}, Pictures: picture("two")},
		{Role: llm.RoleTool, Result: &llm.ToolResult{CallID: "c2", Name: "t", Text: "R2"}, Pictures: picture("three")},
	}}
	for name, wanted := range map[string]string{
		llm.ProviderOpenAI: `[{"content":[{"text":"U","type":"input_text"},{"image_url":"data:image/png;base64,b25l","type":"input_image"}],"role":"user"},` +
			`{"arguments":"{}","call_id":"c1","name":"t","type":"function_call"},{"arguments":"{}","call_id":"c2","name":"t","type":"function_call"},` +
			`{"call_id":"c1","output":[{"text":"R1\nmore","type":"input_text"},{"image_url":"data:image/png;base64,dHdv","type":"input_image"}],"type":"function_call_output"},` +
			`{"call_id":"c2","output":[{"text":"R2","type":"input_text"},{"image_url":"data:image/png;base64,dGhyZWU=","type":"input_image"}],"type":"function_call_output"}]`,
		llm.ProviderOpenRouter: `[{"content":[{"text":"U","type":"text"},{"image_url":{"url":"data:image/png;base64,b25l"},"type":"image_url"}],"role":"user"},` +
			`{"content":null,"role":"assistant","tool_calls":[{"function":{"arguments":"{}","name":"t"},"id":"c1","type":"function"},{"function":{"arguments":"{}","name":"t"},"id":"c2","type":"function"}]},` +
			`{"content":"R1\nmore","role":"tool","tool_call_id":"c1"},{"content":"R2","role":"tool","tool_call_id":"c2"},` +
			`{"content":[{"text":"(pictures)","type":"text"},{"text":"R1","type":"text"},{"image_url":{"url":"data:image/png;base64,dHdv"},"type":"image_url"},` +
			`{"text":"R2","type":"text"},{"image_url":{"url":"data:image/png;base64,dGhyZWU="},"type":"image_url"}],"role":"user"}]`,
		local: `[{"content":[{"text":"U","type":"text"},{"image_url":{"url":"data:image/png;base64,b25l"},"type":"image_url"}],"role":"user"},` +
			`{"content":"","role":"assistant","tool_calls":[{"function":{"arguments":"{}","name":"t"},"id":"c1","type":"function"},{"function":{"arguments":"{}","name":"t"},"id":"c2","type":"function"}]},` +
			`{"content":"R1\nmore","role":"tool","tool_call_id":"c1"},{"content":"R2","role":"tool","tool_call_id":"c2"},` +
			`{"content":[{"text":"(pictures)","type":"text"},{"text":"R1","type":"text"},{"image_url":{"url":"data:image/png;base64,dHdv"},"type":"image_url"},` +
			`{"text":"R2","type":"text"},{"image_url":{"url":"data:image/png;base64,dGhyZWU="},"type":"image_url"}],"role":"user"}]`,
		llm.ProviderAnthropic: `[{"content":[{"text":"U","type":"text"},{"source":{"data":"b25l","media_type":"image/png","type":"base64"},"type":"image"}],"role":"user"},` +
			`{"content":[{"id":"c1","input":{},"name":"t","type":"tool_use"},{"id":"c2","input":{},"name":"t","type":"tool_use"}],"role":"assistant"},` +
			`{"content":[{"content":[{"text":"R1\nmore","type":"text"},{"source":{"data":"dHdv","media_type":"image/png","type":"base64"},"type":"image"}],"tool_use_id":"c1","type":"tool_result"},` +
			`{"content":[{"text":"R2","type":"text"},{"source":{"data":"dGhyZWU=","media_type":"image/png","type":"base64"},"type":"image"}],"tool_use_id":"c2","type":"tool_result"}],"role":"user"}]`,
		llm.ProviderGemini: `[{"parts":[{"text":"U"},{"inlineData":{"data":"b25l","mimeType":"image/png"}}],"role":"user"},` +
			`{"parts":[{"functionCall":{"args":{},"id":"c1","name":"t"},"thoughtSignature":"skip_thought_signature_validator"},{"functionCall":{"args":{},"id":"c2","name":"t"}}],"role":"model"},` +
			`{"parts":[{"functionResponse":{"id":"c1","name":"t","response":{"output":"R1\nmore"}}},{"functionResponse":{"id":"c2","name":"t","response":{"output":"R2"}}},` +
			`{"text":"(pictures)"},{"text":"R1"},{"inlineData":{"data":"dHdv","mimeType":"image/png"}},{"text":"R2"},{"inlineData":{"data":"dGhyZWU=","mimeType":"image/png"}}],"role":"user"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			p := answering(t, http.StatusOK, answers[name]...)
			if _, err := p.generate(t, name, req); err != nil {
				t.Fatal(err)
			}
			part := map[string]string{llm.ProviderOpenAI: "input", llm.ProviderGemini: "contents"}[name]
			want(t, name, p.body[cmp.Or(part, "messages")], wanted)
		})
	}
}

func TestReasoningOfAnotherModelStaysHere(t *testing.T) {
	p := answering(t, http.StatusOK, answers[llm.ProviderOpenAI]...)
	req := conversation(llm.ProviderOpenAI)
	req.Messages[2].Reasoning[0].Model = "m-2"
	if _, err := p.generate(t, llm.ProviderOpenAI, req); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asJSON(t, p.body), "encrypted_content\":") {
		t.Errorf("sent %s", asJSON(t, p.body))
	}
}

// ChatGPT answers with an error to each of these.
func TestTheEffortInEachFormat(t *testing.T) {
	for name, wanted := range map[string]string{
		llm.ProviderChatGPT:    `{"reasoning":{"effort":"max"}}`,
		llm.ProviderOpenAI:     `{"reasoning":{"effort":"max"}}`,
		llm.ProviderAnthropic:  `{"max_tokens":64000,"output_config":{"effort":"max"}}`,
		llm.ProviderGemini:     `{"generationConfig":{"thinkingConfig":{"includeThoughts":true,"thinkingLevel":"MAX"}}}`,
		llm.ProviderOpenRouter: `{"reasoning":{"effort":"max"}}`,
		local:                  `{"reasoning_effort":"max"}`,
	} {
		t.Run(name, func(t *testing.T) {
			p, hi := answering(t, http.StatusOK, answers[name]...), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: "Hi"}}}
			if _, err := p.generate(t, name, hi); err != nil {
				t.Fatal(err)
			}
			without := p.body
			if _, err := p.ask(t, llm.Target{Provider: name, Model: "m-1", Effort: "max"}, hi); err != nil {
				t.Fatal(err)
			}
			// Without one nothing is said of it.
			for member, v := range without {
				if asJSON(t, v) == asJSON(t, p.body[member]) {
					delete(p.body, member)
				}
			}
			want(t, "what it adds", p.body, wanted)
		})
	}
}

// Only where one was asked for can it be the reason, and then another may be taken.
func TestAnEffortThatIsRefused(t *testing.T) {
	for body, provider := range map[string]string{
		`{"error":{"message":"Unsupported value: 'max' is not supported with the 'm-1' model.","param":"reasoning.effort","code":"unsupported_value"}}`: llm.ProviderOpenAI,
		`{"error":{"type":"invalid_request_error","message":"This model does not support the effort parameter."}}`:                                      llm.ProviderAnthropic,
		`{"error":{"code":400,"message":"Thinking level MAX is not supported for this model.","status":"INVALID_ARGUMENT"}}`:                            llm.ProviderGemini,
		`{"error":{"code":400,"message":"Reasoning is mandatory for this endpoint and cannot be disabled."}}`:                                           llm.ProviderOpenRouter,
		`{"error":"\"m-1\" does not support thinking"}`:                                                                                                 local,
		`{"error":{"message":"invalid reasoning value: 'max' (must be \"high\", \"medium\", \"low\", or \"none\")","type":"invalid_request_error"}}`:    local,
	} {
		p := answering(t, http.StatusOK)
		p.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, body)
		})
		for effort, kind := range map[string]llm.ErrorKind{"max": llm.KindEffort, "": llm.KindBadRequest} {
			_, err := p.ask(t, llm.Target{Provider: provider, Model: "m-1", Effort: effort}, llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: "Hi"}}})
			if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != kind {
				t.Errorf("%s with %q: %v", provider, effort, err)
			}
		}
	}
}

func TestChatGPTGetsNothingItRefuses(t *testing.T) {
	p := answering(t, http.StatusOK, answers[llm.ProviderChatGPT]...)
	if _, err := p.generate(t, llm.ProviderChatGPT, conversation(llm.ProviderChatGPT)); err != nil {
		t.Fatal(err)
	}
	for _, member := range []string{
		"background", "conversation", "max_output_tokens", "max_tool_calls", "metadata", "moderation", "prompt",
		"prompt_cache_retention", "safety_identifier", "temperature", "top_logprobs", "top_p", "truncation", "user",
	} {
		if v, ok := p.body[member]; ok {
			t.Errorf("%s: %v", member, v)
		}
	}
}

// With no message to answer, a note has to pass for one.
func TestANoteAloneIsAMessage(t *testing.T) {
	for name, wanted := range map[string]string{
		llm.ProviderAnthropic: `[{"content":[{"text":"A","type":"text"}],"role":"assistant"},{"content":[{"text":"N","type":"text"}],"role":"user"}]`,
		llm.ProviderGemini:    `[{"parts":[{"text":"N"}],"role":"user"}]`,
	} {
		p := answering(t, http.StatusOK, answers[name]...)
		req := llm.Request{Messages: []llm.Message{{Role: llm.RoleDeveloper, Text: "N"}}}
		if name == llm.ProviderAnthropic {
			req.Messages = append([]llm.Message{{Role: llm.RoleAssistant, Text: "A"}}, req.Messages...)
		}
		if _, err := p.generate(t, name, req); err != nil {
			t.Fatal(err)
		}
		got := p.body["messages"]
		if name == llm.ProviderGemini {
			got = p.body["contents"]
		}
		want(t, name, got, wanted)
	}
}

func TestFailuresAreTold(t *testing.T) {
	const ok = http.StatusOK
	for name, c := range map[string]struct {
		provider string
		status   int
		body     string
		kind     llm.ErrorKind
	}{
		"a refused key":            {llm.ProviderOpenAI, 401, `{"error":{"message":"Incorrect API key provided: sk-abc***xyz","code":"invalid_api_key"}}`, llm.KindAuth},
		"a refused key, Gemini":    {llm.ProviderGemini, 400, `{"error":{"code":400,"message":"API key not valid.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`, llm.KindAuth},
		"no allowance, ChatGPT":    {llm.ProviderChatGPT, 429, `{"detail":{"code":"subscription_sharing_usage_limit_exceeded"}}`, llm.KindLimit},
		"no allowance, mid-stream": {llm.ProviderChatGPT, ok, `{"type":"response.failed","response":{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"m"}}}`, llm.KindLimit},
		"no credit, OpenAI":        {llm.ProviderOpenAI, 429, `{"error":{"message":"m","type":"insufficient_quota","code":"insufficient_quota"}}`, llm.KindLimit},
		"no credit, Anthropic":     {llm.ProviderAnthropic, 400, `{"error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`, llm.KindLimit},
		"no credit, OpenRouter":    {llm.ProviderOpenRouter, 402, `{"error":{"code":402,"message":"Insufficient credits"}}`, llm.KindLimit},
		"too fast":                 {llm.ProviderAnthropic, 429, `{"error":{"type":"rate_limit_error","message":"m"}}`, llm.KindRateLimited},
		"overloaded":               {llm.ProviderAnthropic, ok, `{"type":"error","error":{"type":"overloaded_error","message":"m"}}`, llm.KindUnavailable},
		"overloaded, Gemini":       {llm.ProviderGemini, ok, `{"error":{"code":503,"message":"m","status":"UNAVAILABLE"}}`, llm.KindUnavailable},
		"a refused request":        {llm.ProviderOpenAI, 400, `{"error":{"message":"Invalid value for 'input'."}}`, llm.KindBadRequest},
		"an item it lost":          {llm.ProviderOpenAI, 404, `{"error":{"message":"Item with id 'rs_1' not found.","type":"invalid_request_error"}}`, llm.KindBadRequest},
		"a revoked key, Gemini":    {llm.ProviderGemini, 403, `{"error":{"code":403,"message":"Your API key was reported as leaked.","status":"PERMISSION_DENIED"}}`, llm.KindAuth},
		"no model, OpenAI":         {llm.ProviderOpenAI, 404, `{"error":{"message":"m","code":"model_not_found"}}`, llm.KindNoModel},
		"no model, Anthropic":      {llm.ProviderAnthropic, 404, `{"type":"error","error":{"type":"not_found_error","message":"model: m"}}`, llm.KindNoModel},
		"no model, Gemini":         {llm.ProviderGemini, 404, `{"error":{"code":404,"message":"models/m is not found for API version v1beta.","status":"NOT_FOUND"}}`, llm.KindNoModel},
		"no model, OpenRouter":     {llm.ProviderOpenRouter, 400, `{"error":{"code":400,"message":"m is not a valid model ID"}}`, llm.KindNoModel},
		"nobody has it any more":   {llm.ProviderOpenRouter, 404, `{"error":{"code":404,"message":"No endpoints found for m."}}`, llm.KindNoModel},
		"no tools, OpenRouter":     {llm.ProviderOpenRouter, 404, `{"error":{"code":404,"message":"No endpoints found that support tool use."}}`, llm.KindNoTools},
		"no pictures, OpenRouter":  {llm.ProviderOpenRouter, 404, `{"error":{"code":404,"message":"No endpoints found that support image input"}}`, llm.KindBadRequest},
		"cut off, OpenAI":          {llm.ProviderOpenAI, ok, `{"type":"response.output_text.delta","delta":"He"}`, llm.KindUnavailable},
		"cut off, OpenRouter":      {llm.ProviderOpenRouter, ok, `{"choices":[{"delta":{"content":"He"}}]}`, llm.KindUnavailable},
		"cut off, Anthropic":       {llm.ProviderAnthropic, ok, `{"type":"message_start","message":{"id":"m"}}`, llm.KindUnavailable},
		"cut off, Gemini":          {llm.ProviderGemini, ok, `{"candidates":[{"content":{"parts":[{"text":"He"}]}}]}`, llm.KindUnavailable},
		"cut off, compatible":      {local, ok, `{"choices":[{"delta":{"content":"He"}}]}`, llm.KindUnavailable},
		"a sentence":               {local, 400, `{"error":"no such thing"}`, llm.KindBadRequest},
		"a sentence, mid-stream":   {local, ok, `{"error":"out of memory"}`, llm.KindUnknown},
		"a list of what is wrong":  {local, 422, `{"detail":[{"loc":["body","x"],"msg":"extra fields not permitted"}]}`, llm.KindBadRequest},
		"a line of text":           {local, 404, `404 page not found`, llm.KindNoModel},
		"nothing":                  {local, 502, ``, llm.KindUnavailable},
		"not JSON":                 {llm.ProviderOpenAI, ok, `<html>`, llm.KindUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			p := answering(t, c.status, c.body)
			if c.status != ok { // an answer, not a stream
				p.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("x-request-id", "req_1")
					w.WriteHeader(c.status)
					_, _ = io.WriteString(w, c.body)
				})
			}
			res, err := p.generate(t, c.provider, llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: "Hi"}}})
			e, ok := errors.AsType[*llm.Error](err)
			if !ok || e.Kind != c.kind || e.Provider != c.provider {
				t.Fatalf("got %+v, %v", res, err)
			}
			if strings.Contains(err.Error(), "sk-abc") {
				t.Errorf("the error quotes the key: %v", err)
			}
		})
	}
}

func TestHowLongAProviderWantsToBeLeftAlone(t *testing.T) {
	for name, c := range map[string]struct {
		header, body string
		wait         time.Duration
	}{
		"it does not say":  {"", `{}`, 0},
		"seconds":          {"90", `{}`, 90 * time.Second},
		"a part of one":    {"0.5", `{}`, time.Second / 2},
		"a time":           {"Sat, 26 Dec 2026 12:00:00 GMT", `{}`, 2 * time.Hour},
		"a time gone by":   {"Sat, 26 Dec 2026 09:00:00 GMT", `{}`, 0},
		"nonsense":         {"soon", `{}`, 0},
		"far too long":     {"1e300", `{}`, 7 * 24 * time.Hour},
		"in Google's body": {"", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"reason":"RATE_LIMIT_EXCEEDED"},{"retryDelay":"34.5s"}]}}`, 34500 * time.Millisecond},
	} {
		p := answering(t, http.StatusTooManyRequests)
		p.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Date", "Sat, 26 Dec 2026 10:00:00 GMT")
			if c.header != "" {
				w.Header().Set("Retry-After", c.header)
			}
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, c.body)
		})
		_, err := p.generate(t, llm.ProviderGemini, llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Text: "Hi"}}})
		if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != llm.KindRateLimited || e.RetryAfter != c.wait {
			t.Errorf("%s: %+v", name, err)
		}
	}
}

func TestACancelledCallIsNoFailureOfTheProvider(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := llm.NewClient(func(context.Context, string) (llm.Access, error) {
		return llm.Access{BaseURL: "http://127.0.0.1:1"}, nil
	}, slog.New(slog.DiscardHandler))
	if _, err := c.Generate(ctx, llm.Target{Provider: llm.ProviderOpenAI, Model: "m"}, llm.Request{}); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestModels(t *testing.T) {
	pages := map[string]string{ //nolint:gosec // page tokens, not credentials
		"chatgpt /models": `{"models":[{"slug":"gpt-7","visibility":"list","supported_reasoning_levels":[{"effort":"high","description":"d"},{"effort":"low"},{"effort":"ultra"}]},{"slug":"gpt-6.1-sol","visibility":"list"},{"slug":"inner","visibility":"hide"}]}`,
		"openai /models": `{"data":[{"id":"gpt-5","created":1},{"id":"gpt-7","created":3,"context_length":400000},{"id":"gpt-6.1-sol","created":2},` +
			`{"id":"gpt-7-realtime","created":4},{"id":"text-embedding-9","created":5}]}`,
		"anthropic /models?limit=1000":             `{"data":[{"id":"claude-fable-6","display_name":"Claude Fable 6","max_input_tokens":1000000,"capabilities":{"effort":{"supported":true,"low":{"supported":true},"high":{"supported":true},"max":{"supported":false},"xhigh":null}}},{"id":"claude-small","capabilities":{"effort":{"supported":false,"low":{"supported":false}}}}],"has_more":true,"last_id":"x"}`,
		"anthropic /models?after_id=x&limit=1000":  `{"data":[{"id":"claude-opus-5-6-20261101","display_name":"Claude Opus 5.6"}]}`,
		"gemini /models?pageSize=1000":             `{"models":[{"name":"models/gemini-4","displayName":"Gemini 4","inputTokenLimit":1048576,"supportedGenerationMethods":["generateContent"]}],"nextPageToken":"p"}`,
		"gemini /models?pageSize=1000&pageToken=p": `{"models":[{"name":"models/gemini-3.8-flash","supportedGenerationMethods":["generateContent"]},{"name":"models/e","supportedGenerationMethods":["embedContent"]}]}`,
		"openrouter /key":                          `{"data":{}}`,
		"openrouter /models":                       `{"data":[{"id":"a/new","name":"A: New","supported_parameters":["tools"],"reasoning":{"mandatory":false,"supported_efforts":["max","high","none"]}},{"id":"a/eye","context_length":32768,"supported_parameters":["tools"],"architecture":{"input_modalities":["text","image"]}},{"id":"a/any","supported_parameters":["tools"],"reasoning":{"supported_efforts":null}},{"id":"a/fixed","supported_parameters":["tools","reasoning"],"reasoning":{"mandatory":true}},{"id":"a/paint","supported_parameters":[]}]}`,
	}
	for provider, wanted := range map[string]string{
		// With another address in place, OpenAI's names say nothing.
		llm.ProviderOpenAI:     `[{"ID":"gpt-6.1-sol","Name":"gpt-6.1-sol","Blind":false,"Context":0,"Efforts":["low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"gpt-7","Name":"gpt-7","Blind":false,"Context":400000,"Efforts":["low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"gpt-5","Name":"gpt-5","Blind":false,"Context":0,"Efforts":["low","medium","high","xhigh","max"],"Unsaid":true}]`,
		llm.ProviderChatGPT:    `[{"ID":"gpt-6.1-sol","Name":"gpt-6.1-sol","Blind":false,"Context":0,"Efforts":["none","low","medium","high"],"Unsaid":false},{"ID":"gpt-7","Name":"gpt-7","Blind":false,"Context":0,"Efforts":["low","high"],"Unsaid":false}]`,
		llm.ProviderAnthropic:  `[{"ID":"claude-opus-5-6-20261101","Name":"Claude Opus 5.6","Blind":false,"Context":0,"Efforts":["low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"claude-fable-6","Name":"Claude Fable 6","Blind":false,"Context":1000000,"Efforts":["low","high"],"Unsaid":false},{"ID":"claude-small","Name":"claude-small","Blind":false,"Context":0,"Efforts":[],"Unsaid":false}]`,
		llm.ProviderGemini:     `[{"ID":"gemini-3.8-flash","Name":"gemini-3.8-flash","Blind":false,"Context":0,"Efforts":["low","medium","high"],"Unsaid":true},{"ID":"gemini-4","Name":"Gemini 4","Blind":false,"Context":1048576,"Efforts":["low","medium","high"],"Unsaid":true}]`,
		llm.ProviderOpenRouter: `[{"ID":"a/new","Name":"A: New","Blind":true,"Context":0,"Efforts":["none","high","max"],"Unsaid":false},{"ID":"a/eye","Name":"a/eye","Blind":false,"Context":32768,"Efforts":null,"Unsaid":false},{"ID":"a/any","Name":"a/any","Blind":true,"Context":0,"Efforts":["none","low","medium","high"],"Unsaid":false},{"ID":"a/fixed","Name":"a/fixed","Blind":true,"Context":0,"Efforts":null,"Unsaid":false}]`,
	} {
		t.Run(provider, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				page, ok := pages[provider+" "+r.URL.RequestURI()]
				if !ok {
					t.Errorf("asked for %s", r.URL)
				}
				_, _ = io.WriteString(w, page)
			}))
			defer srv.Close()
			models, err := llm.Models(t.Context(), provider, llm.Access{Key: "k", BaseURL: srv.URL + "/"})
			if err != nil {
				t.Fatal(err)
			}
			want(t, "models", models, wanted)
		})
	}
}

// Anyone may read OpenRouter's list, so a wrong key has to fail elsewhere.
func TestOpenRoutersKeyIsChecked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/key" {
			http.Error(w, `{"error":{"code":401,"message":"No auth credentials found"}}`, http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	_, err := llm.Models(t.Context(), llm.ProviderOpenRouter, llm.Access{Key: "k", BaseURL: srv.URL})
	if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != llm.KindAuth {
		t.Errorf("got %v", err)
	}
}
