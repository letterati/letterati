package llm_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"math"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/llm"
)

func (h *hearing) draw(t *testing.T, provider, model string, d llm.Drawing) (*llm.Drawn, error) {
	t.Helper()
	c := llm.NewClient(func(context.Context, string) (llm.Access, error) {
		return llm.Access{Key: "sk-secret", BaseURL: h.URL + "/v1"}, nil
	}, slog.New(slog.DiscardHandler))
	return c.Draw(t.Context(), llm.Target{Provider: provider, Model: model}, d, t.TempDir())
}

// TestAPictureInEachFormat: what a provider is asked, and what is read out of its answer. A
// picture of some size comes whole, though none is held in memory.
func TestAPictureInEachFormat(t *testing.T) {
	small := []byte("\x89PNG\r\n\x1a\nsmall")
	big := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0xff, 0xef, 0xbe, 7, 0}, 300_000)...)
	in := func(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
	reference := llm.Picture{Type: "image/jpeg", Size: 3, Data: []byte("cat")}
	for name, c := range map[string]struct {
		provider, model, answer, path string
		drawing                       llm.Drawing
		asked                         []string
		want                          []byte
		cost                          float64
		priced, estimated             bool
	}{
		"openai": {
			provider: llm.ProviderOpenAI, model: "gpt-image-2.6-flare", path: "/v1/images/generations", drawing: llm.Drawing{Prompt: "A cat.", Aspect: "3:4"},
			answer: `{"created":1,"data":[{"b64_json":"` + strings.ReplaceAll(in(big), "/", `\/`) + `"}],"usage":{"input_tokens_details":{"text_tokens":100,"image_tokens":0},"output_tokens":1000}}`,
			asked:  []string{`"prompt":"A cat."`, `"size":"1152x1536"`}, want: big, cost: 0.0305, priced: true, estimated: true,
		},
		"openai with a reference": {
			provider: llm.ProviderOpenAI, model: "gpt-image-9", path: "/v1/images/edits", drawing: llm.Drawing{Prompt: "A cat.", References: []llm.Picture{reference}},
			answer: `{"data":[{"b64_json":"` + in(small) + `"}],"usage":{"output_tokens":1000}}`,
			asked:  []string{`"images":[{"image_url":"data:image/jpeg;base64,Y2F0"}]`, `"size":"auto"`}, want: small, // of a model without a known price
		},
		"gemini": {
			provider: llm.ProviderGemini, model: "gemini-3.1-flash-image", path: "/v1/models/gemini-3.1-flash-image:generateContent",
			drawing: llm.Drawing{Prompt: "A cat.", Aspect: "16:9", References: []llm.Picture{reference}},
			answer: `{"candidates":[{"content":{"parts":[{"thought":true,"inlineData":{"mimeType":"image/png","data":"` + in([]byte("a sketch")) + `"}},{"text":"Here."},{"inlineData":{"mimeType":"image/png","data":"` + in(big) + `"}}]}}],
				"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":1100,"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":1000}]}}`,
			asked: []string{`"imageConfig":{"aspectRatio":"16:9"}`, `"inlineData":{"data":"Y2F0","mimeType":"image/jpeg"}`}, want: big, cost: 0.0608, priced: true, estimated: true,
		},
		"openrouter": {
			provider: llm.ProviderOpenRouter, model: "someone/painter", path: "/v1/images", drawing: llm.Drawing{Prompt: "A cat.", Aspect: "3:4", References: []llm.Picture{reference}},
			answer: `{"data":[{"b64_json":"` + in(small) + `","media_type":"image/png"}],"usage":{"cost":0.04}}`,
			asked:  []string{`"aspect_ratio":"3:4"`, `"input_references":[{"image_url":{"url":"data:image/jpeg;base64,Y2F0"},"type":"image_url"}]`}, want: small, cost: 0.04, priced: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := hears(t, 200, c.answer)
			got, err := h.draw(t, c.provider, c.model, c.drawing)
			if err != nil {
				t.Fatal(err)
			}
			defer got.Close()
			for range 2 { // it can be read again, for a file of another name
				if b, err := io.ReadAll(got.Open()); err != nil || !bytes.Equal(b, c.want) {
					t.Fatalf("%d bytes, not %d; %v", len(b), len(c.want), err)
				}
			}
			if got.Type != "image/png" || math.Abs(got.Cost-c.cost) > 1e-9 || got.Priced != c.priced || got.Estimated != c.estimated {
				t.Errorf("%+v", got)
			}
			if h.path != c.path {
				t.Errorf("asked %s", h.path)
			}
			for _, part := range c.asked {
				if !strings.Contains(h.asked, part) {
					t.Errorf("no %s in %s", part, h.asked)
				}
			}
		})
	}
}

func TestNoPicture(t *testing.T) {
	for answer, want := range map[string]struct {
		kind llm.ErrorKind
		says string
	}{
		`{"candidates":[{"content":{"parts":[{"text":"I would rather not."}]},"finishReason":"STOP"}]}`: {llm.KindBadRequest, "I would rather not."},
		`{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`:                                       {llm.KindBadRequest, "PROHIBITED_CONTENT"},
		`{}`:          {llm.KindUnavailable, llm.ErrNoPicture.Error()},
		`{"candidate`: {llm.KindUnavailable, "expected"},
	} {
		_, err := hears(t, 200, answer).draw(t, llm.ProviderGemini, "gemini-3-pro-image", llm.Drawing{Prompt: "A cat."})
		if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != want.kind || !strings.Contains(e.Err.Error(), want.says) {
			t.Errorf("%s: %v", answer, err)
		}
	}
}
