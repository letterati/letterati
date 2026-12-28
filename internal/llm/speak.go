package llm

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Turning words into speech, which each provider has a request of its own for. The model
// of a Target is then a voice. Neither the words nor what was made of them is logged.

// Speaks reports whether a provider makes speech, and OnlySpeaks whether that is all it
// does: then it has no models for anything else.
func Speaks(provider string) bool     { return provider == ProviderVocu || provider == ProviderGemini }
func OnlySpeaks(provider string) bool { return provider == ProviderVocu }

// Voice is one that a provider has for an account.
type Voice struct {
	ID, Name string
	// About is what it is like, in the provider's own words; often it says nothing.
	About string
}

// maxSpeech bounds what comes back, which is a few minutes at the most.
const maxSpeech = 20 << 20

// Voices lists those of an account, in the provider's order, or those that a provider has for
// everybody. It costs nothing.
func Voices(ctx context.Context, provider string, access Access) ([]Voice, error) {
	switch provider {
	case ProviderVocu:
	case ProviderGemini:
		return slices.Clone(geminiVoices), nil
	default:
		return nil, &Error{Kind: KindBadRequest, Provider: provider}
	}
	l := lister{provider: provider, access: access, client: &http.Client{Timeout: listTimeout}}
	voices, err := l.vocu(ctx)
	if err != nil {
		return nil, access.classify(provider, err)
	}
	return voices, nil
}

// Speaker is the model that speaks with a voice: that is what is paid for.
func (t Target) Speaker() Target {
	t.Model = vocuModel
	if t.Provider == ProviderGemini {
		t.Model = geminiSpeaker
	}
	return t
}

// Spoken is what a voice said.
type Spoken struct {
	// Sound is an MP3 or a WAV file.
	Sound []byte
	// Usage is what the provider counted, as far as it says that.
	Usage Usage
}

// Speak has a voice say something. It is paid for, also when nobody waits for the answer any
// more. An error never has the words in it.
func (c *Client) Speak(ctx context.Context, t Target, words string) (Spoken, error) {
	speak := c.vocu
	switch t.Provider {
	case ProviderVocu:
	case ProviderGemini:
		speak = c.geminiSpeech
	default:
		return Spoken{}, &Error{Kind: KindBadRequest, Provider: t.Provider, Err: errors.New("this provider makes no speech")}
	}
	access, err := c.access(ctx, t.Provider)
	if err != nil {
		return Spoken{}, classify(t.Provider, err)
	}
	said, err := speak(ctx, access, t.Model, words)
	if err != nil {
		return Spoken{}, access.classify(t.Provider, err)
	}
	return said, nil
}

// spoken posts a request for speech, and returns the answer if that is of a kind and has no
// more bytes than it may.
func (c *Client) spoken(ctx context.Context, url string, header map[string]string, ask object, accept, kind string, most int) ([]byte, error) {
	body, err := json.Marshal(ask)
	if err != nil {
		return nil, &Error{Kind: KindBadRequest, Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, &Error{Kind: KindBadRequest, Err: err}
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", accept)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		answer, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, decodeError(resp.StatusCode, resp.Header, answer)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), kind) {
		return nil, &Error{Kind: KindUnavailable, Err: errors.New("the answer is no sound")}
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, int64(most)+1))
	if err == nil && len(answer) > most {
		err = errors.New("the answer is too big")
	}
	if err != nil && ctx.Err() == nil {
		return nil, &Error{Kind: KindUnavailable, Err: fmt.Errorf("read the answer: %w", err)}
	}
	return answer, err
}

// vocuModel is the one that all voices there speak with.
const vocuModel = "v4.0"

func (c *Client) vocu(ctx context.Context, access Access, voice, words string) (Spoken, error) {
	ask := object{"wait": "done", "contents": []object{{"type": "text", "voiceId": voice, "text": words, "model": vocuModel}}}
	// If it was not asked for sound, the answer would be about the task.
	sound, err := c.spoken(ctx, access.base(ProviderVocu)+"/api/generations", access.header(ProviderVocu), ask, "audio/mpeg", "audio/", maxSpeech)
	return Spoken{Sound: sound}, vocuRefusal(err)
}

// geminiSpeaker is the model that says things with Gemini's voices.
const geminiSpeaker = "gemini-3.8-flash-tts"

func (c *Client) geminiSpeech(ctx context.Context, access Access, voice, words string) (Spoken, error) {
	ask := object{
		"model":             geminiSpeaker,
		"input":             []object{{"type": "user_input", "content": []object{{"type": "text", "text": words}}}},
		"response_format":   object{"type": "audio"},
		"generation_config": object{"speech_config": []object{{"voice": voice}}},
		// Otherwise Google keeps for weeks what was said, and how.
		"store": false,
	}
	answer, err := c.spoken(ctx, access.base(ProviderGemini)+"/interactions", access.header(ProviderGemini), ask, "application/json", "application/json", maxSpeech/3*4+(1<<20))
	if err != nil {
		return Spoken{}, geminiSilence(err)
	}
	var said struct {
		Status string `json:"status"`
		// Its reference does not say whether speech comes with this.
		Usage struct {
			Input    count `json:"total_input_tokens"`
			Cached   count `json:"total_cached_tokens"`
			Output   count `json:"total_output_tokens"`
			Thoughts count `json:"total_thought_tokens"`
		} `json:"usage"`
		Steps []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Data []byte `json:"data"`
			} `json:"content"`
		} `json:"steps"`
	}
	if json.Unmarshal(answer, &said) != nil {
		return Spoken{}, &Error{Kind: KindUnavailable, Err: errors.New("the answer cannot be read")}
	}
	// Of an answer that is not complete some of the words would be missing.
	if said.Status != "" && said.Status != "completed" {
		return Spoken{}, &Error{Kind: KindUnavailable, Err: errors.New("the speech is not complete")}
	}
	u := said.Usage
	out := Spoken{Usage: Usage{
		Input: u.Input.n, Cached: u.Cached.n, CachedUnreported: !u.Cached.reported, Output: u.Output.n + u.Thoughts.n, Reasoning: u.Thoughts.n,
	}}
	for _, step := range said.Steps {
		for _, one := range step.Content {
			if step.Type == "model_output" && one.Type == "audio" {
				out.Sound = one.Data
			}
		}
	}
	if len(out.Sound) == 0 {
		return Spoken{}, &Error{Kind: KindUnavailable, Err: errors.New("the answer has no sound in it")}
	}
	return out, nil
}

// geminiSilence leaves out what Gemini says of a request that it refuses, which may repeat
// the words. There is nothing in one but them and the voice, so if it is about a voice, that
// cannot be had.
func geminiSilence(err error) error {
	we, ok := errors.AsType[*wireError](err)
	if !ok {
		return err
	}
	voice := we.status == http.StatusNotFound || we.status == http.StatusBadRequest && strings.Contains(strings.ToLower(we.message), "voice")
	e, ok := errors.AsType[*Error](classify(ProviderGemini, err))
	if !ok {
		return err
	}
	if e.Err = nil; voice && e.Kind == KindBadRequest {
		e.Kind = KindNoModel
	}
	return e
}

// geminiVoices are those that Gemini has for everybody, in the order and with the words of
// its documentation. There are hundreds more in a library, which go by their ids.
var geminiVoices = []Voice{
	{ID: "Zephyr", Name: "Zephyr", About: "Bright"},
	{ID: "Puck", Name: "Puck", About: "Upbeat"},
	{ID: "Charon", Name: "Charon", About: "Informative"},
	{ID: "Kore", Name: "Kore", About: "Firm"},
	{ID: "Fenrir", Name: "Fenrir", About: "Excitable"},
	{ID: "Leda", Name: "Leda", About: "Youthful"},
	{ID: "Orus", Name: "Orus", About: "Firm"},
	{ID: "Aoede", Name: "Aoede", About: "Breezy"},
	{ID: "Callirrhoe", Name: "Callirrhoe", About: "Easy-going"},
	{ID: "Autonoe", Name: "Autonoe", About: "Bright"},
	{ID: "Enceladus", Name: "Enceladus", About: "Breathy"},
	{ID: "Iapetus", Name: "Iapetus", About: "Clear"},
	{ID: "Umbriel", Name: "Umbriel", About: "Easy-going"},
	{ID: "Algieba", Name: "Algieba", About: "Smooth"},
	{ID: "Despina", Name: "Despina", About: "Smooth"},
	{ID: "Erinome", Name: "Erinome", About: "Clear"},
	{ID: "Algenib", Name: "Algenib", About: "Gravelly"},
	{ID: "Rasalgethi", Name: "Rasalgethi", About: "Informative"},
	{ID: "Laomedeia", Name: "Laomedeia", About: "Upbeat"},
	{ID: "Achernar", Name: "Achernar", About: "Soft"},
	{ID: "Alnilam", Name: "Alnilam", About: "Firm"},
	{ID: "Schedar", Name: "Schedar", About: "Even"},
	{ID: "Gacrux", Name: "Gacrux", About: "Mature"},
	{ID: "Pulcherrima", Name: "Pulcherrima", About: "Forward"},
	{ID: "Achird", Name: "Achird", About: "Friendly"},
	{ID: "Zubenelgenubi", Name: "Zubenelgenubi", About: "Casual"},
	{ID: "Vindemiatrix", Name: "Vindemiatrix", About: "Gentle"},
	{ID: "Sadachbia", Name: "Sadachbia", About: "Lively"},
	{ID: "Sadaltager", Name: "Sadaltager", About: "Knowledgeable"},
	{ID: "Sulafat", Name: "Sulafat", About: "Warm"},
}

// vocu lists the voices that can be used: the account's own, and those of others that were
// added to it, whose ids begin with "market:".
func (l lister) vocu(ctx context.Context) ([]Voice, error) {
	var list struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := l.get(ctx, "/api/voice", nil, &list); err != nil {
		return nil, vocuRefusal(err)
	}
	var out []Voice
	for _, v := range list.Data {
		if v.ID != "" {
			out = append(out, Voice{ID: v.ID, Name: cmp.Or(strings.TrimSpace(v.Name), v.ID)})
		}
	}
	return out, nil
}

// vocuRefusal tells apart what Vocu refuses, by the codes of its own that it has for that.
// What it says beside them is left out: it may repeat what it was to say.
func vocuRefusal(err error) error {
	we, ok := errors.AsType[*wireError](err)
	if !ok {
		return err
	}
	e := &Error{Status: we.status, Code: we.code, RequestID: we.requestID, RetryAfter: we.retryAfter}
	switch code := we.code; {
	case strings.HasPrefix(code, "BILLING_"), code == "LIMIT_EXCEEDED", code == "TTS_PAID_ONLY":
		e.Kind = KindLimit
	case we.status == http.StatusTooManyRequests, we.status == http.StatusRequestTimeout:
		e.Kind = KindRateLimited
	case we.status >= 500:
		e.Kind = KindUnavailable
	case strings.HasPrefix(code, "VOICE_"), code == "TTS_CONTENTS_INVALID":
		// For the latter there is nothing else in the request that could be wrong.
		e.Kind = KindNoModel
	case slices.Contains([]int{http.StatusUnauthorized, http.StatusForbidden}, we.status):
		e.Kind = KindAuth
	default:
		e.Kind = KindBadRequest
	}
	return e
}

// CodeTooLong is the code of an error that says that the words were too many.
const CodeTooLong = "TTS_TEXT_TOO_LONG"
