package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
)

// Turning a recording into words, which each provider has a request of its own for.
// The recording goes through as a stream. Neither it nor what was said is logged.

// Transcribers are the providers that have a model for that which needs no choosing,
// the first one to take before the others.
var Transcribers = []Target{{Provider: ProviderGemini, Model: "gemini-transcribe-1"}, {Provider: ProviderOpenAI, Model: "gpt-transcribe"}}

// Transcribes reports whether a target can be asked for that.
func (t Target) Transcribes() bool {
	if IsCompatible(t.Provider) { // Anthropic's API has nothing for it
		return t.Model != "" && CompatibleAPI(t.Provider) == APIOpenAI
	}
	for _, one := range Transcribers {
		if one.Provider == t.Provider && one.Model == t.Model {
			return true
		}
	}
	return false
}

// MaxRecording is how many bytes a recording may have. OpenAI takes 25 MB, and most
// that speak as it does take no more. Gemini takes 20 MB of a request, in which
// three bytes are written as four.
func (t Target) MaxRecording() int64 {
	if t.Provider == ProviderGemini {
		return 14 << 20
	}
	return 25_000_000
}

// Recording is somebody speaking.
type Recording struct {
	// Type is audio/ogg, audio/webm, audio/mp4, audio/mpeg or audio/wav.
	Type string
	// Size is how many bytes Data has.
	Size int64
	Data io.Reader
}

// endings are how files of each type are called: OpenAI goes by that.
var endings = map[string]string{"audio/ogg": "ogg", "audio/webm": "webm", "audio/mp4": "m4a", "audio/mpeg": "mp3", "audio/wav": "wav"}

// maxTranscript bounds an answer. Hours of talk are less.
const maxTranscript = 4 << 20

// Transcript is what is said in a recording, which is nothing when nobody speaks, and what
// the provider counted for it.
type Transcript struct {
	Text  string
	Usage Usage
}

// Transcribe returns what is said in a recording. names are what may come up in it, for
// their spelling.
func (c *Client) Transcribe(ctx context.Context, t Target, r Recording, names []string) (Transcript, error) {
	access, err := c.access(ctx, t.Provider)
	if err != nil {
		return Transcript{}, classify(t.Provider, err)
	}
	ask, read := openAITranscription, readTranscription
	if t.Provider == ProviderGemini {
		ask, read = geminiTranscription, readGeminiTranscription
	}
	post, err := ask(t, r, names)
	if err != nil {
		return Transcript{}, &Error{Kind: KindBadRequest, Provider: t.Provider, Err: err}
	}
	defer func() { _ = post.body.Close() }()
	answer, err := c.post(ctx, access.base(t.Provider)+post.path, access.header(t.Provider), post)
	if err != nil {
		return Transcript{}, access.classify(t.Provider, err)
	}
	out, err := read(answer)
	if err != nil {
		return out, access.classify(t.Provider, err)
	}
	return out, nil
}

// posted is a request with a recording in it.
type posted struct {
	path, kind string
	size       int64
	body       io.ReadCloser
}

func (c *Client) post(ctx context.Context, url string, header map[string]string, p posted) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, p.body)
	if err != nil {
		return nil, &Error{Kind: KindBadRequest, Err: err}
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", p.kind)
	req.ContentLength = p.size // not every server takes a body without one
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxTranscript+1))
	if resp.StatusCode != http.StatusOK {
		return nil, decodeError(resp.StatusCode, resp.Header, answer[:min(len(answer), 64<<10)])
	}
	if err == nil && len(answer) > maxTranscript {
		err = errors.New("the answer is too long")
	}
	if err != nil && ctx.Err() == nil {
		return nil, &Error{Kind: KindUnavailable, Err: fmt.Errorf("read the answer: %w", err)}
	}
	return answer, err
}

// openAITranscription is OpenAI's own request, and that of all who speak as it does.
func openAITranscription(t Target, r Recording, names []string) (posted, error) {
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	fields := [][2]string{{"model", t.Model}}
	switch {
	case !IsCompatible(t.Provider):
		for _, n := range names {
			fields = append(fields, [2]string{"keywords[]", n})
		}
	case len(names) > 0: // Whisper, and what serves it, only knows this
		fields = append(fields, [2]string{"prompt", strings.Join(names, ", ")})
	}
	for _, f := range fields {
		if err := form.WriteField(f[0], f[1]); err != nil {
			return posted{}, err
		}
	}
	_, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="voice.` + endings[r.Type] + `"`}, "Content-Type": {r.Type},
	})
	if err != nil {
		return posted{}, err
	}
	head := bytes.Clone(b.Bytes())
	b.Reset()
	if err := form.Close(); err != nil {
		return posted{}, err
	}
	return posted{
		path: "/audio/transcriptions", kind: form.FormDataContentType(), size: int64(len(head)+b.Len()) + r.Size,
		body: io.NopCloser(io.MultiReader(bytes.NewReader(head), r.Data, &b)),
	}, nil
}

func readTranscription(answer []byte) (Transcript, error) {
	var a struct {
		Text  *string         `json:"text"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(answer, &a); err != nil || a.Text == nil {
		return Transcript{}, &Error{Kind: KindUnavailable, Err: errors.New("the answer is no transcription")}
	}
	var u struct {
		Input  count `json:"input_tokens"`
		Output count `json:"output_tokens"`
	}
	_ = json.Unmarshal(a.Usage, &u) // some count seconds, and some nothing
	return Transcript{Text: *a.Text, Usage: Usage{Input: u.Input.n, CachedUnreported: true, Output: u.Output.n}}, nil
}

// geminiTranscription is Gemini's request. It refuses instructions beside the
// recording.
func geminiTranscription(t Target, r Recording, names []string) (posted, error) {
	kind := r.Type
	if kind == "audio/mp4" {
		kind = "audio/m4a" // it knows it by no other name
	}
	config := object{"mode": "SMART"}
	if len(names) > 0 {
		config["customVocabulary"] = names
	}
	const here = "here"
	raw, err := json.Marshal(object{
		"contents":         []object{{"role": "user", "parts": []object{{"inlineData": object{"mimeType": kind, "data": here}}}}},
		"generationConfig": object{"audioTranscriptionConfig": config},
	})
	if err != nil {
		return posted{}, err
	}
	// The members go out sorted, so the recording comes before any name.
	head, tail, _ := bytes.Cut(raw, []byte(here))
	from, to := io.Pipe()
	go func() {
		w := base64.NewEncoder(base64.StdEncoding, to)
		_, err := io.Copy(w, r.Data)
		if err == nil {
			err = w.Close()
		}
		to.CloseWithError(err)
	}()
	return posted{
		path: "/models/" + t.Model + ":generateContent", kind: "application/json",
		size: int64(len(raw)-len(here)) + (r.Size+2)/3*4,
		body: struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(head), from, bytes.NewReader(tail)), from},
	}, nil
}

func readGeminiTranscription(answer []byte) (Transcript, error) {
	var a struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		Feedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		Usage json.RawMessage `json:"usageMetadata"`
	}
	if err := json.Unmarshal(answer, &a); err != nil || len(a.Candidates) == 0 && a.Usage == nil && a.Feedback.BlockReason == "" {
		return Transcript{}, &Error{Kind: KindUnavailable, Err: errors.New("the answer is no transcription")}
	}
	out := Transcript{Usage: geminiUsage(a.Usage)}
	if why := a.Feedback.BlockReason; why != "" {
		return out, &Error{Kind: KindBadRequest, Code: why, Err: errors.New("it was not transcribed")}
	}
	if len(a.Candidates) == 0 {
		return out, nil // nobody speaks
	}
	// What was cut short must not pass for all that was said.
	if why := a.Candidates[0].FinishReason; why != "" && why != "STOP" {
		return out, &Error{Kind: KindBadRequest, Code: why, Err: errors.New("it was not transcribed to its end")}
	}
	var text strings.Builder
	for _, p := range a.Candidates[0].Content.Parts {
		if !p.Thought {
			text.WriteString(p.Text)
		}
	}
	out.Text = text.String()
	return out, nil
}

// geminiUsage reads what Gemini counted. Its reference does not say that it does so for a
// recording, and an answer without that is as good.
func geminiUsage(raw json.RawMessage) Usage {
	var u struct {
		Prompt   count `json:"promptTokenCount"`
		Cached   count `json:"cachedContentTokenCount"`
		Output   count `json:"candidatesTokenCount"`
		Thoughts count `json:"thoughtsTokenCount"`
	}
	_ = json.Unmarshal(raw, &u)
	return Usage{
		Input: u.Prompt.n, Cached: u.Cached.n, CachedUnreported: !u.Cached.reported, Output: u.Output.n + u.Thoughts.n, Reasoning: u.Thoughts.n,
	}
}

// TryTranscribing makes one call with a second of silence, to see whether a model is
// there and takes recordings. Whatever it hears in that is fine.
func (c *Client) TryTranscribing(ctx context.Context, t Target) error {
	limited, cancel := context.WithTimeout(ctx, tryTimeout)
	defer cancel()
	silence := silence()
	_, err := c.Transcribe(limited, t, Recording{Type: "audio/wav", Size: int64(len(silence)), Data: bytes.NewReader(silence)}, nil)
	return tried(ctx, t, err)
}

// silence is a second of it, as a WAV file: 16-bit samples, 16,000 of them.
func silence() []byte {
	const rate, sample = 16_000, 2
	b := []byte("RIFF")
	b = binary.LittleEndian.AppendUint32(b, 36+rate*sample)
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint16(b, 1) // samples as they are
	b = binary.LittleEndian.AppendUint16(b, 1) // of one channel
	b = binary.LittleEndian.AppendUint32(b, rate)
	b = binary.LittleEndian.AppendUint32(b, rate*sample)
	b = binary.LittleEndian.AppendUint16(b, sample)
	b = binary.LittleEndian.AppendUint16(b, 8*sample)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, rate*sample)
	return append(b, make([]byte, rate*sample)...)
}
