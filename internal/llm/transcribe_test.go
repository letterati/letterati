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

// hearing is a service that answers with a status and a body, and keeps what it was
// asked, with the recording taken out.
type hearing struct {
	*httptest.Server
	path, asked, recording string
	header                 http.Header
	size                   int64
}

func hears(t *testing.T, status int, answer string) *hearing {
	t.Helper()
	h := &hearing{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.path, h.header, h.size = r.URL.Path, r.Header.Clone(), r.ContentLength
		if err := r.ParseMultipartForm(1 << 20); err == nil { //nolint:gosec // only a test calls it
			f, head, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			b, _ := io.ReadAll(f)
			h.recording = head.Filename + " " + head.Header.Get("Content-Type") + " " + string(b)
			asked, _ := json.Marshal(r.MultipartForm.Value)
			h.asked = string(asked)
		} else {
			b, _ := io.ReadAll(r.Body)
			h.asked = string(b)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *hearing) ask(t *testing.T, provider, kind string, names ...string) (llm.Transcript, error) {
	t.Helper()
	c := llm.NewClient(func(context.Context, string) (llm.Access, error) {
		return llm.Access{Key: "sk-secret", BaseURL: h.URL + "/v1"}, nil
	}, slog.New(slog.DiscardHandler))
	return c.Transcribe(t.Context(), llm.Target{Provider: provider, Model: "ears-1"}, llm.Recording{Type: kind, Size: 5, Data: strings.NewReader("hello")}, names)
}

func TestARecordingInEachFormat(t *testing.T) {
	t.Parallel()
	const gemini = `{"candidates":[{"content":{"parts":[{"text":"Hm.","thought":true},{"text":"Good "},{"text":"morning."}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":40,"candidatesTokenCount":3,"thoughtsTokenCount":1}}`
	for _, c := range []struct {
		provider, kind, answer, path, asked, recording, key string
	}{
		{llm.ProviderGemini, "audio/mp4", gemini, "/v1/models/ears-1:generateContent",
			`{"contents":[{"parts":[{"inlineData":{"data":"aGVsbG8=","mimeType":"audio/m4a"}}],"role":"user"}],"generationConfig":{"audioTranscriptionConfig":{"customVocabulary":["Ada","Kim"],"mode":"SMART"}}}`, "", "X-Goog-Api-Key"},
		{llm.ProviderOpenAI, "audio/ogg", `{"text":"Good morning.","languages":[],"usage":{"type":"tokens","input_tokens":40,"output_tokens":4}}`, "/v1/audio/transcriptions", `{"keywords[]":["Ada","Kim"],"model":["ears-1"]}`, "voice.ogg audio/ogg hello", "Authorization"},
		{local, "audio/webm", `{"text":"Good morning.","usage":{"type":"duration","seconds":3}}`, "/v1/audio/transcriptions", `{"model":["ears-1"],"prompt":["Ada, Kim"]}`, "voice.webm audio/webm hello", "Authorization"},
	} {
		h := hears(t, http.StatusOK, c.answer)
		got, err := h.ask(t, c.provider, c.kind, "Ada", "Kim")
		if err != nil || got.Text != "Good morning." || c.provider != local && (got.Usage.Input != 40 || got.Usage.Output != 4) {
			t.Errorf("%s: %+v %v", c.provider, got, err)
		}
		if h.path != c.path || h.asked != c.asked || h.recording != c.recording || !strings.HasSuffix(h.header.Get(c.key), "sk-secret") || h.size <= 0 {
			t.Errorf("%s: asked %s with %s and %q, %d bytes, %v", c.provider, h.path, h.asked, h.recording, h.size, h.header)
		}
	}
}

func TestWhatComesOfARecording(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, provider string
		status         int
		answer         string
		want           llm.ErrorKind
	}{
		{"nobody speaks", llm.ProviderGemini, 200, `{"candidates":[{"content":{},"finishReason":"STOP"}],"usageMetadata":{}}`, ""},
		{"nobody speaks, without a candidate", llm.ProviderGemini, 200, `{"usageMetadata":{"promptTokenCount":9}}`, ""},
		{"nobody speaks", llm.ProviderOpenAI, 200, `{"text":""}`, ""},
		{"it was blocked", llm.ProviderGemini, 200, `{"promptFeedback":{"blockReason":"SAFETY"}}`, llm.KindBadRequest},
		{"it was cut short", llm.ProviderGemini, 200, `{"candidates":[{"content":{"parts":[{"text":"Good"}]},"finishReason":"MAX_TOKENS"}]}`, llm.KindBadRequest},
		{"another answer", llm.ProviderGemini, 200, `{}`, llm.KindUnavailable},
		{"another answer", llm.ProviderOpenAI, 200, `{"ok":true}`, llm.KindUnavailable},
		{"a web page", local, 200, `<html>`, llm.KindUnavailable},
		{"the key", llm.ProviderGemini, 400, `{"error":{"code":400,"message":"API key not valid.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`, llm.KindAuth},
		{"the key", llm.ProviderOpenAI, 401, `{"error":{"message":"Incorrect API key provided: sk-secret","code":"invalid_api_key"}}`, llm.KindAuth},
		{"no credit", llm.ProviderOpenAI, 429, `{"error":{"message":"No credit","code":"insufficient_quota"}}`, llm.KindLimit},
		{"too often", llm.ProviderGemini, 429, `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED"}}`, llm.KindRateLimited},
		{"down", local, 503, `down`, llm.KindUnavailable},
		{"refused", llm.ProviderOpenAI, 400, `{"error":{"message":"Invalid file format."}}`, llm.KindBadRequest},
	} {
		got, err := hears(t, c.status, c.answer).ask(t, c.provider, "audio/ogg")
		e, _ := errors.AsType[*llm.Error](err)
		if c.want == "" && (err != nil || got.Text != "") || c.want != "" && (e == nil || e.Kind != c.want || e.Provider != c.provider || strings.Contains(e.Error(), "sk-secret")) {
			t.Errorf("%s, %s: %q %v", c.provider, c.name, got.Text, err)
		}
	}
}

func TestTryingWhetherAServerTranscribes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		status int
		answer string
		want   llm.ErrorKind
	}{
		{200, `{"text":"Thanks for watching!"}`, ""}, {200, `{"text":""}`, ""},
		{404, `404 page not found`, llm.KindNoModel}, {400, `{"error":"model 'ears-1' does not exist"}`, llm.KindNoModel}, {200, `[]`, llm.KindUnavailable},
	} {
		h := hears(t, c.status, c.answer)
		client := llm.NewClient(func(context.Context, string) (llm.Access, error) { return llm.Access{BaseURL: h.URL}, nil }, slog.New(slog.DiscardHandler))
		err := client.TryTranscribing(t.Context(), llm.Target{Provider: local, Model: "ears-1"})
		e, _ := errors.AsType[*llm.Error](err)
		if c.want == "" && err != nil || c.want != "" && (e == nil || e.Kind != c.want) {
			t.Errorf("%s: %v", c.answer, err)
		}
		if !strings.HasPrefix(h.recording, "voice.wav audio/wav RIFF") || len(h.recording) < 32_044 {
			t.Errorf("it was sent %d bytes", len(h.recording))
		}
	}
}
