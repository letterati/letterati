package llm_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/llm"
)

func TestSpeech(t *testing.T) {
	t.Parallel()
	var status int
	var kind, answer, asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		asked = strings.Join([]string{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Accept"), string(b)}, " ")
		w.Header().Set("Content-Type", kind)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c := llm.NewClient(func(context.Context, string) (llm.Access, error) {
		return llm.Access{Key: "secret", BaseURL: srv.URL}, nil
	}, slog.New(slog.DiscardHandler))
	speak := func() (string, error) {
		said, err := c.Speak(t.Context(), llm.Target{Provider: llm.ProviderVocu, Model: "market:1"}, "Good morning.")
		return string(said.Sound), err
	}

	status, kind, answer = http.StatusOK, "audio/mpeg", "ID3"
	const want = `POST /api/generations Bearer secret audio/mpeg {"contents":[{"model":"v4.0","text":"Good morning.","type":"text","voiceId":"market:1"}],"wait":"done"}`
	if got, err := speak(); err != nil || got != "ID3" || asked != want {
		t.Errorf("%q %v, asked %s", got, err, asked)
	}
	for _, c := range []struct {
		status    int
		kind      string
		answer    string
		want      llm.ErrorKind
		elsewhere bool
	}{
		{401, "application/json", `{"status":401,"code":"UNAUTHORIZED","message":"no"}`, llm.KindAuth, true},
		{402, "application/json", `{"status":402,"code":"BILLING_INSUFFICIENT","message":"no"}`, llm.KindLimit, true},
		{404, "application/json", `{"status":404,"code":"VOICE_NOT_FOUND","message":"no"}`, llm.KindNoModel, true},
		{429, "application/json", `{"status":429,"code":"RATE_LIMITED","message":"no"}`, llm.KindRateLimited, true},
		{502, "text/html", `<html>`, llm.KindUnavailable, true},
		// With another voice it would be as long.
		{400, "application/json", `{"status":400,"code":"TTS_TEXT_TOO_LONG","message":"too long: Good morning."}`, llm.KindBadRequest, false},
		// It has been taken in, and there is no sound to it.
		{200, "application/json", `{"status":200,"data":{"id":"1"}}`, llm.KindUnavailable, true},
	} {
		status, kind, answer = c.status, c.kind, c.answer
		_, err := speak()
		e, ok := errors.AsType[*llm.Error](err)
		if !ok || e.Kind != c.want || e.Elsewhere() != c.elsewhere || strings.Contains(err.Error(), "Good morning") || strings.Contains(err.Error(), "secret") {
			t.Errorf("%d %s: %v", c.status, c.answer, err)
		}
	}
}

func TestSpeechOfGemini(t *testing.T) {
	t.Parallel()
	var status int
	var answer, asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		asked = strings.Join([]string{r.Method, r.URL.Path, r.Header.Get("X-Goog-Api-Key"), string(b)}, " ")
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c := llm.NewClient(func(context.Context, string) (llm.Access, error) {
		return llm.Access{Key: "secret", BaseURL: srv.URL + "/v1beta"}, nil
	}, slog.New(slog.DiscardHandler))
	speak := func() (llm.Spoken, error) {
		return c.Speak(t.Context(), llm.Target{Provider: llm.ProviderGemini, Model: "Kore"}, "Good morning.")
	}
	status, answer = http.StatusOK, `{"status":"completed","usage":{"total_input_tokens":4,"total_output_tokens":60,"total_thought_tokens":3,"total_tokens":67},"steps":[{"type":"user_input","content":[{"type":"text"}]},{"type":"model_output","content":[{"type":"audio","mime_type":"audio/wav","data":"UklGRg=="}]}]}`
	// It is not to be kept there.
	const want = `POST /v1beta/interactions secret {"generation_config":{"speech_config":[{"voice":"Kore"}]},"input":[{"content":[{"text":"Good morning.","type":"text"}],"type":"user_input"}],"model":"gemini-3.8-flash-tts","response_format":{"type":"audio"},"store":false}`
	counted := llm.Usage{Input: 4, CachedUnreported: true, Output: 63, Reasoning: 3}
	if got, err := speak(); err != nil || string(got.Sound) != "RIFF" || got.Usage != counted || asked != want {
		t.Errorf("%q %+v %v, asked %s", got.Sound, got.Usage, err, asked)
	}
	for _, c := range []struct {
		status int
		answer string
		want   llm.ErrorKind
	}{
		{400, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT"}}`, llm.KindAuth},
		{400, `{"error":{"code":400,"message":"Voice Kore is not supported","status":"INVALID_ARGUMENT"}}`, llm.KindNoModel},
		{400, `{"error":{"code":400,"message":"Cannot say: Good morning.","status":"INVALID_ARGUMENT"}}`, llm.KindBadRequest},
		{429, `{"error":{"code":429,"message":"Quota exceeded","status":"RESOURCE_EXHAUSTED"}}`, llm.KindRateLimited},
		{200, `{"status":"incomplete","steps":[{"type":"model_output","content":[{"type":"audio","data":"UklGRg=="}]}]}`, llm.KindUnavailable},
		{200, `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"Good morning."}]}]}`, llm.KindUnavailable},
	} {
		status, answer = c.status, c.answer
		_, err := speak()
		e, ok := errors.AsType[*llm.Error](err)
		if !ok || e.Kind != c.want || e.Provider != llm.ProviderGemini || strings.Contains(err.Error(), "Good morning") {
			t.Errorf("%d %s: %v", c.status, c.answer, err)
		}
	}
}
