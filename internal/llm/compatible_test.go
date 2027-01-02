package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/llm"
)

// server is a compatible one that answers each request as answer does, given what
// it was sent.
func server(t *testing.T, key string, answer func(w http.ResponseWriter, r *http.Request, body map[string]any)) (*llm.Client, llm.Access) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		answer(w, r, body)
	}))
	t.Cleanup(srv.Close)
	access := llm.Access{Key: key, BaseURL: srv.URL + "/v1", Name: "My computer"}
	return llm.NewClient(func(context.Context, string) (llm.Access, error) { return access, nil }, slog.New(slog.DiscardHandler)), access
}

func stream(w http.ResponseWriter, chunks ...string) {
	for _, c := range chunks {
		_, _ = io.WriteString(w, "data: "+c+"\n\n")
	}
}

var hi = llm.Request{
	Messages: []llm.Message{{Role: llm.RoleUser, Text: "Hi"}},
	Tools:    []llm.Tool{{Name: "ready", Parameters: json.RawMessage(`{"type":"object"}`)}},
}

func TestACompatibleServerWithoutAKeyOrACount(t *testing.T) {
	t.Parallel()
	c, _ := server(t, "", func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		if _, has := r.Header["Authorization"]; has || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("%s with %v", r.URL.Path, r.Header)
		}
		if body["max_tokens"] != 16384.0 {
			t.Errorf("room for %v", body["max_tokens"])
		}
		// It never says [DONE], gives two calls one index, and arguments that are no
		// text; and its model thinks aloud.
		stream(w, `{"choices":[{"delta":{"content":"<think>\nWell"}}]}`, `{"choices":[{"delta":{"content":", well.</think>\n\nHello"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"ready","arguments":{"word":"yes"}}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"b","function":{"name":"ready","arguments":""}}]},"finish_reason":"tool_calls"}]}`)
	})
	res, err := c.Generate(t.Context(), llm.Target{Provider: local, Model: "m"}, hi)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Hello" || res.Usage != (llm.Usage{}) || res.Reasoning != nil {
		t.Errorf("%+v", res)
	}
	want(t, "calls", res.ToolCalls, `[{"id":"a","name":"ready","args":{"word":"yes"}},{"id":"b","name":"ready","args":{}}]`)
}

func TestWhatACompatibleServerDoesNotKnowIsLeftOut(t *testing.T) {
	t.Parallel()
	asked := 0
	c, _ := server(t, "", func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		asked++
		for _, member := range []string{"max_tokens", "stream_options"} {
			if body[member] != nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = io.WriteString(w, `{"detail":[{"type":"extra_forbidden","loc":["body","`+member+`"]}]}`)
				return
			}
		}
		stream(w, `{"choices":[{"delta":{"content":"Hello"},"finish_reason":"stop"}]}`)
	})
	if res, err := c.Generate(t.Context(), llm.Target{Provider: local, Model: "m"}, hi); err != nil || res.Text != "Hello" || asked != 3 {
		t.Errorf("asked %d times: %+v %v", asked, res, err)
	}
}

// DeepSeek refuses calls that come without what was thought before them, also those
// of another model.
func TestWhatDeepSeekThoughtGoesBack(t *testing.T) {
	t.Parallel()
	for model, wanted := range map[string]string{"deepseek-v4-pro": `,"reasoning_content":""`, "llama": ``} {
		c, _ := server(t, "", func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
			want(t, model, body["messages"], `[{"content":"U","role":"user"},{"content":"A"`+wanted+`,"role":"assistant"},{"content":"V","role":"user"}]`)
			stream(w, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
		})
		if _, err := c.Generate(t.Context(), llm.Target{Provider: local, Model: model}, llm.Request{Messages: []llm.Message{
			{Role: llm.RoleUser, Text: "U"},
			{Role: llm.RoleAssistant, Text: "A", Reasoning: []llm.Reasoning{{Provider: local, Model: "other", Data: json.RawMessage(`[{"text":"hm"}]`)}}},
			{Role: llm.RoleUser, Text: "V"},
		}}); err != nil {
			t.Error(err)
		}
	}
}

// By Anthropic's API DeepSeek refuses them as well, and Claude refuses its own.
func TestWhatIsThoughtGoesBackByAnthropicsAPI(t *testing.T) {
	t.Parallel()
	const other, own = `[{"text":"hm","providerMetadata":{"anthropic":{"signature":"O"}}}]`, `[{"text":"well","providerMetadata":{"anthropic":{"signature":"E"}}}]`
	for model, wanted := range map[string][2]string{
		"deepseek-flash":  {`{"signature":"","thinking":"","type":"thinking"},`, `{"signature":"E","thinking":"well","type":"thinking"},`},
		"glm-6":           {``, `{"signature":"E","thinking":"well","type":"thinking"},`},
		"claude-opus-5-6": {``, ``},
	} {
		c, _ := server(t, "", func(w http.ResponseWriter, r *http.Request, body map[string]any) {
			if r.URL.Path != "/v1/messages" || r.Header.Get("anthropic-version") == "" {
				t.Errorf("%s with %v", r.URL.Path, r.Header)
			}
			want(t, model, body["messages"], `[{"content":[{"text":"U","type":"text"}],"role":"user"},{"content":[`+wanted[0]+`{"text":"A","type":"text"}],"role":"assistant"},`+
				`{"content":[{"text":"V","type":"text"}],"role":"user"},{"content":[`+wanted[1]+`{"text":"B","type":"text"}],"role":"assistant"},{"content":[{"text":"W","type":"text"}],"role":"user"}]`)
			// It counts what went in only at the end, and says nothing of what it kept.
			stream(w, `{"type":"message_start","message":{"usage":{"input_tokens":0}}}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":3,"cache_read_input_tokens":4,"cache_creation_input_tokens":0,"output_tokens":5}}`, `{"type":"message_stop"}`)
		})
		res, err := c.Generate(t.Context(), llm.Target{Provider: nest, Model: model}, llm.Request{Messages: []llm.Message{
			{Role: llm.RoleUser, Text: "U"},
			{Role: llm.RoleAssistant, Text: "A", Reasoning: []llm.Reasoning{{Provider: nest, Model: "other", Data: json.RawMessage(other)}}},
			{Role: llm.RoleUser, Text: "V"},
			{Role: llm.RoleAssistant, Text: "B", Reasoning: []llm.Reasoning{{Provider: nest, Model: model, Data: json.RawMessage(own)}}},
			{Role: llm.RoleUser, Text: "W"},
		}})
		if err != nil || res.Usage != (llm.Usage{Input: 7, Cached: 4, Output: 5}) {
			t.Errorf("%s: %+v %v", model, res.Usage, err)
		}
	}
}

func TestTheListOfACompatibleServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status       int
		body, wanted string
		kind         llm.ErrorKind
	}{
		"as OpenAI's":    {200, `{"object":"list","data":[{"id":"b","created":1},{"id":"embed"},{"id":"a","name":"A"}]}`, `[{"ID":"b","Name":"b","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"embed","Name":"embed","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"a","Name":"A","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true}]`, ""},
		"nothing around": {200, `[{"id":"a"}]`, `[{"ID":"a","Name":"a","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true}]`, ""},
		"how much they take": {200, `{"data":[{"id":"a","context_length":131072},{"id":"b","max_model_len":32768},{"id":"c","context_window":8192},{"id":"d","max_context_length":262144}]}`,
			`[{"ID":"a","Name":"a","Blind":false,"Context":131072,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"b","Name":"b","Blind":false,"Context":32768,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"c","Name":"c","Blind":false,"Context":8192,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"d","Name":"d","Blind":false,"Context":262144,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true}]`, ""},
		"what is no such number": {200, `{"data":[{"id":"a","context_length":"lots","max_model_len":4096},{"id":"b","max_model_len":null},{"id":"c","context_window":-1},{"id":"d","max_context_length":1e300},{"id":"e","context_length":{"max":1}},{"id":"f","meta":{"n_ctx_train":131072}}]}`,
			`[{"ID":"a","Name":"a","Blind":false,"Context":4096,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"b","Name":"b","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"c","Name":"c","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"d","Name":"d","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"e","Name":"e","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true},{"ID":"f","Name":"f","Blind":false,"Context":0,"Efforts":["none","low","medium","high","xhigh","max"],"Unsaid":true}]`, ""},
		"empty":         {200, `{"object":"list","data":null}`, `null`, ""},
		"none":          {404, `404 page not found`, `null`, ""},
		"a refused key": {401, `{"error":"no key-12345 here"}`, `null`, llm.KindAuth},
		"a web page":    {200, `<html>`, `null`, llm.KindUnavailable},
	} {
		_, access := server(t, "key-12345", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		list, err := llm.Models(t.Context(), local, access)
		want(t, name, list, c.wanted)
		if e, _ := errors.AsType[*llm.Error](err); (e == nil) != (c.kind == "") || e != nil && (e.Kind != c.kind || e.Name != "My computer" || strings.Contains(e.Error(), "12345")) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Alibaba Cloud hands on as text whatever is given for a parameter that may be null as well.
func TestArgumentsHaveTheTypesThatTheToolAskedFor(t *testing.T) {
	t.Parallel()
	c, _ := server(t, "", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		stream(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"run","arguments":"{\"wait\":\"10\",\"keep\":\"false\",\"to\":\"[\\\"Ada\\\"]\",\"none\":\"null\",\"odd\":\"soon\",\"text\":\"12\"}"}}]},"finish_reason":"tool_calls"}]}`)
	})
	res, err := c.Generate(t.Context(), llm.Target{Provider: local, Model: "m"}, llm.Request{Messages: hi.Messages, Tools: []llm.Tool{{Name: "run", Parameters: json.RawMessage(`{"type":"object","properties":{
		"wait":{"type":["integer","null"]},"keep":{"type":["boolean","null"]},"to":{"type":["array","null"]},"none":{"type":["integer","null"]},"odd":{"type":"integer"},"text":{"type":["string","null"]}}}`)}}})
	if err != nil || len(res.ToolCalls) != 1 {
		t.Fatal(res, err)
	}
	if got := string(res.ToolCalls[0].Args); got != `{"keep":false,"none":null,"odd":"soon","text":"12","to":["Ada"],"wait":10}` {
		t.Errorf("called with %s", got)
	}
}

func TestTryingAModel(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status int
		body   string
		kind   llm.ErrorKind
	}{
		"it calls":           {200, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"ready","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`, ""},
		"it only talks":      {200, `{"choices":[{"delta":{"content":"ready(yes)"},"finish_reason":"stop"}]}`, llm.KindNoTools},
		"it calls nonsense":  {200, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"ready","arguments":"yes"}}]},"finish_reason":"tool_calls"}]}`, llm.KindNoTools},
		"no tools, Ollama":   {400, `{"error":{"message":"registry.ollama.ai/library/gemma:2b does not support tools","type":"invalid_request_error"}}`, llm.KindNoTools},
		"no tools, vLLM":     {400, `{"object":"error","message":"\"auto\" tool choice requires --enable-auto-tool-choice and --tool-call-parser to be set","type":"BadRequestError","code":400}`, llm.KindNoTools},
		"no model, Ollama":   {404, `{"error":{"message":"model \"m\" not found, try pulling it first","type":"api_error"}}`, llm.KindNoModel},
		"no model, vLLM":     {404, `{"object":"error","message":"The model m does not exist.","type":"NotFoundError","code":404}`, llm.KindNoModel},
		"no model, 400":      {400, `{"error":{"message":"Model Not Exist","type":"invalid_request_error"}}`, llm.KindNoModel},
		"no model, DeepSeek": {400, `{"type":"error","error":{"type":"invalid_request_error","message":"The supported API model names are deepseek-flash, deepseek-v4-pro, but you passed m."}}`, llm.KindNoModel},
		"no model, gateway":  {403, `{"error":{"message":"The current group does not support the requested model \"m\". Available models: deepseek-flash, deepseek-v4-pro","type":"permission_error"},"type":"error"}`, llm.KindNoModel},
		"a limited key":      {403, `{"error":{"message":"Your key may not be used for this model.","type":"permission_error"},"type":"error"}`, llm.KindAuth},
		"no such page":       {404, `404 page not found`, llm.KindNoModel},
		"a refused key":      {401, `{"error":{"message":"no tools for you"}}`, llm.KindAuth},
		"it broke":           {500, `{"error":"model runner has unexpectedly stopped"}`, llm.KindUnavailable},
	} {
		c1, _ := server(t, "", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			w.WriteHeader(c.status)
			if c.status == http.StatusOK {
				stream(w, c.body)
				return
			}
			_, _ = io.WriteString(w, c.body)
		})
		err := c1.Try(t.Context(), llm.Target{Provider: local, Model: "m"}, hi)
		if e, _ := errors.AsType[*llm.Error](err); (err == nil) != (c.kind == "") || e != nil && e.Kind != c.kind {
			t.Errorf("%s: %v", name, err)
		}
	}
}
