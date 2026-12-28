package llm

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Drawing a picture, which each provider has a request of its own for. It is asked for
// once and never again by itself, since every picture costs money. The picture goes through
// files, and neither it nor what was to be drawn is logged.

const (
	// DrawWithin is how long a picture may take. OpenAI speaks of two minutes for what is
	// not simple, and one that is given up is paid for all the same.
	DrawWithin = 3 * time.Minute
	// maxDrawn bounds an answer with a picture in it, in bytes: three of a picture are
	// written as four.
	maxDrawn = 64 << 20
	// maxAround bounds what is in an answer beside pictures, and longString is what a
	// string has at least for it to be taken for one.
	maxAround  = 1 << 20
	longString = 1 << 10
	// longEdge is how many pixels the longer side has that OpenAI is asked for.
	longEdge = 1536
)

// ErrNoPicture is within the *Error of an answer that says nothing of why it has none.
var ErrNoPicture = errors.New("the answer has no picture")

// Drawing is a picture that somebody wants.
type Drawing struct {
	Prompt string
	// Aspect is how wide it is to how high, such as "3:4"; empty leaves it to the model.
	Aspect string
	// References are pictures to go by.
	References []Picture
}

// Drawn is a picture that a model drew. It lies in a file without a name, which is gone
// with this process whatever happens, and before that with Close.
type Drawn struct {
	// Type is what its provider says that it is, or else what its first bytes say.
	Type string
	// Usage is what the provider counted, as far as it says that.
	Usage Usage
	// Cost is in dollars, where Priced says that it is known at all. Estimated says that
	// it comes of the public prices, and not from the provider's answer.
	Cost              float64
	Priced, Estimated bool

	file *os.File
	size int64
}

// Open reads the picture from its beginning.
func (d *Drawn) Open() io.Reader { return io.NewSectionReader(d.file, 0, d.size) }

// Close lets go of it.
func (d *Drawn) Close() { _ = d.file.Close() }

// Draws reports whether a model's provider is one that pictures can be drawn with here.
// Which of its models draw, Painters says.
func (t Target) Draws() bool {
	return t.Model != "" && slices.Contains([]string{ProviderOpenAI, ProviderGemini, ProviderOpenRouter}, t.Provider)
}

// drawsByName reports whether a model of OpenAI's or Gemini's draws: their lists have
// nothing else to tell it by.
func drawsByName(id string) bool {
	return strings.HasPrefix(id, "gpt-image-") || strings.HasPrefix(id, "gemini-") && (strings.Contains(id, "-image") || strings.Contains(id, "-nano-banana"))
}

// Painters lists the models of a provider that draw. Not every provider has any.
func Painters(ctx context.Context, provider string, access Access) (models []Model, err error) {
	l := lister{provider: provider, access: access, client: &http.Client{Timeout: listTimeout}, wants: drawsByName}
	switch provider {
	case ProviderOpenAI:
		models, err = l.openAI(ctx)
	case ProviderGemini:
		models, err = l.gemini(ctx)
	case ProviderOpenRouter:
		var list struct {
			Data []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"data"`
		}
		err = l.get(ctx, "/images/models", nil, &list)
		for _, m := range list.Data {
			models = append(models, Model{ID: m.ID, Name: cmp.Or(m.Name, m.ID)})
		}
	}
	if err != nil {
		return nil, access.classify(provider, err)
	}
	for i := range models {
		models[i].Efforts = nil // nothing of that kind is asked of them
	}
	return models, nil
}

// Draw has a model draw a picture. dir is where that lies meanwhile; empty for the
// machine's own directory for such files. An *Error without a status, other than one of
// the kind KindNotConnected, says that the picture may have been paid for all the same.
func (c *Client) Draw(ctx context.Context, t Target, d Drawing, dir string) (*Drawn, error) {
	if !t.Draws() {
		return nil, &Error{Kind: KindBadRequest, Provider: t.Provider, Err: errors.New("no pictures are drawn with this provider")}
	}
	access, err := c.access(ctx, t.Provider)
	if err != nil {
		return nil, classify(t.Provider, err)
	}
	ctx, cancel := context.WithTimeout(ctx, DrawWithin)
	defer cancel()
	ask, read := openAIDrawing, readOpenAIDrawing
	switch t.Provider {
	case ProviderGemini:
		ask, read = geminiDrawing, readGeminiDrawing
	case ProviderOpenRouter:
		ask, read = openRouterDrawing, readOpenRouterDrawing
	}
	// Before anything is asked for, since nothing could be done with it otherwise.
	f, err := unnamed(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	path, body := ask(t, d)
	answer := &answered{file: f}
	if err := c.fetch(ctx, access.base(t.Provider)+path, access.header(t.Provider), body, answer); err != nil {
		return nil, access.classify(t.Provider, err)
	}
	data, out, err := read(t, answer.json)
	if err == nil {
		err = answer.keep(data, out, dir)
	}
	if err != nil {
		return nil, access.classify(t.Provider, err)
	}
	return out, nil
}

// answered is an answer without its long strings, which lie in a file.
type answered struct {
	json []byte
	file *os.File
	long []*io.SectionReader
}

// unnamed is a file that nobody can open but whoever has it.
func unnamed(dir string) (*os.File, error) {
	f, err := os.CreateTemp(dir, "drawing-*")
	if err != nil {
		return nil, fmt.Errorf("a file for a picture: %w", err)
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("a file for a picture: %w", err)
	}
	return f, nil
}

func (c *Client) fetch(ctx context.Context, to string, header map[string]string, body object, a *answered) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return &Error{Kind: KindBadRequest, Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(raw))
	if err != nil {
		return &Error{Kind: KindBadRequest, Err: err}
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		said, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return decodeError(resp.StatusCode, resp.Header, said)
	}
	left := &io.LimitedReader{R: resp.Body, N: maxDrawn + 1}
	err = a.take(left)
	var failed struct {
		Error json.RawMessage `json:"error"`
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case left.N == 0:
		return &Error{Kind: KindUnavailable, Err: errors.New("the answer is too big")}
	case err != nil:
		return &Error{Kind: KindUnavailable, Err: fmt.Errorf("read the answer: %w", err)}
	case json.Unmarshal(a.json, &failed) != nil:
		return &Error{Kind: KindUnavailable, Err: errors.New("the answer is not of the kind that was expected")}
	case len(failed.Error) > 0 && string(failed.Error) != "null":
		return decodeError(0, resp.Header, a.json)
	}
	return nil
}

// take reads JSON, and puts the long strings of it into the file as they come, so that no
// picture is ever in memory as a whole. In their place a string stands that says which of
// them it was.
func (a *answered) take(r io.Reader) error {
	in, out, file := bufio.NewReaderSize(r, 64<<10), bytes.Buffer{}, bufio.NewWriterSize(a.file, 64<<10)
	var written, began int64 // in the file: all of it, and before the string that is read
	from := -1               // where in out the string begins that is read; -1 outside of one
	long, escaped := false, false
	for {
		b, err := in.ReadByte()
		if errors.Is(err, io.EOF) {
			a.json = out.Bytes()
			return file.Flush()
		}
		if err != nil {
			return err
		}
		switch {
		case from < 0:
			if b == '"' {
				from = out.Len() + 1
			}
		case escaped:
			escaped = false
		case b == '\\':
			// In base64 only a slash is ever written with one, and stays without.
			if escaped = true; long {
				continue
			}
		case b == '"':
			if long {
				fmt.Fprintf(&out, `\u0001%d`, len(a.long))
				a.long = append(a.long, io.NewSectionReader(a.file, began, written-began))
			}
			from, long = -1, false
		case !long && out.Len()-from >= longString:
			n, err := file.Write(bytes.ReplaceAll(out.Bytes()[from:], []byte(`\/`), []byte("/")))
			if err != nil {
				return err
			}
			out.Truncate(from)
			began, long = written, true
			written += int64(n)
		}
		if long {
			if err := file.WriteByte(b); err != nil {
				return err
			}
			written++
		} else if out.WriteByte(b); out.Len() > maxAround {
			return errors.New("there is too much beside the picture")
		}
	}
}

// keep decodes a string of the answer into the file of a picture.
func (a *answered) keep(data string, out *Drawn, dir string) error {
	var from io.Reader = strings.NewReader(data)
	if which, long := strings.CutPrefix(data, "\x01"); long {
		i, err := strconv.Atoi(which)
		if err != nil || i < 0 || i >= len(a.long) {
			return &Error{Kind: KindUnavailable, Err: ErrNoPicture}
		}
		from = a.long[i]
	}
	f, err := unnamed(dir)
	if err != nil {
		return &Error{Kind: KindUnknown, Err: err}
	}
	out.file = f
	if out.size, err = io.Copy(f, base64.NewDecoder(base64.StdEncoding, from)); err == nil && out.size == 0 {
		err = ErrNoPicture
	}
	if err != nil {
		out.Close()
		return &Error{Kind: KindUnavailable, Err: err}
	}
	head := make([]byte, 512) // as many as http.DetectContentType looks at
	n, _ := io.ReadFull(out.Open(), head)
	if found := http.DetectContentType(head[:n]); strings.HasPrefix(found, "image/") || out.Type == "" {
		out.Type = found // which some hosts say wrongly
	}
	return nil
}

// price is what a model costs for a token, in dollars, by the public prices.
type price struct{ textIn, imageIn, textOut, imageOut float64 }

// prices are those of the models that are asked directly, whose answers say only how many
// tokens it took: the standard prices on developers.openai.com/api/docs/pricing and on
// ai.google.dev/gemini-api/docs/pricing as of 2026-12-28. OpenRouter says itself what a
// picture cost.
var prices = map[string]price{
	"gpt-image-2":                 {textIn: 5e-6, imageIn: 8e-6, imageOut: 30e-6},
	"gpt-image-2.5-flare":         {textIn: 5e-6, imageIn: 8e-6, imageOut: 30e-6},
	"gpt-image-2.5-sunburst":      {textIn: 5e-6, imageIn: 8e-6, imageOut: 30e-6},
	"gpt-image-2.6-flare":         {textIn: 5e-6, imageIn: 8e-6, imageOut: 30e-6},
	"gpt-image-2.6-sunburst":      {textIn: 5e-6, imageIn: 8e-6, imageOut: 30e-6},
	"gemini-2.5-flash-image":      {textIn: 0.3e-6, imageIn: 0.3e-6, textOut: 2.5e-6, imageOut: 30e-6},
	"gemini-3-pro-image":          {textIn: 2e-6, imageIn: 2e-6, textOut: 12e-6, imageOut: 120e-6},
	"gemini-3.1-flash-image":      {textIn: 0.5e-6, imageIn: 0.5e-6, textOut: 3e-6, imageOut: 60e-6},
	"gemini-3.1-flash-lite-image": {textIn: 0.25e-6, imageIn: 0.25e-6, textOut: 1.5e-6, imageOut: 30e-6},
	"gemini-nano-banana-2.1":      {textIn: 1.5e-6, imageIn: 1.5e-6, textOut: 7.5e-6, imageOut: 30e-6},
	"gemini-nano-banana-3":        {textIn: 1.5e-6, imageIn: 1.5e-6, textOut: 7.5e-6, imageOut: 30e-6},
}

// dated is how the name of one version of a model ends, which costs what the model does.
var dated = regexp.MustCompile(`(-preview)?(-\d{4}-\d{2}-\d{2}|-\d{2}-\d{4})?$`)

// estimate is a picture with the tokens that were counted for it, and what they cost by the
// public prices. Nothing is known of that for a model that is not among them, or without a
// count of tokens for the picture.
func estimate(model string, textIn, imageIn, textOut, imageOut int64) *Drawn {
	out := &Drawn{Usage: Usage{Input: textIn + imageIn, CachedUnreported: true, Output: textOut + imageOut}}
	if p, known := prices[dated.ReplaceAllString(model, "")]; known && imageOut > 0 {
		out.Cost = float64(textIn)*p.textIn + float64(imageIn)*p.imageIn + float64(textOut)*p.textOut + float64(imageOut)*p.imageOut
		out.Priced, out.Estimated = true, true
	}
	return out
}

// paintings are the pictures of an answer of OpenAI's and OpenRouter's.
type paintings []struct {
	Data string `json:"b64_json"`
	Type string `json:"media_type"`
}

func (p paintings) first(out *Drawn) (string, *Drawn, error) {
	if len(p) == 0 {
		return "", nil, &Error{Kind: KindUnavailable, Err: ErrNoPicture}
	}
	out.Type = p[0].Type
	return p[0].Data, out, nil
}

func openAIDrawing(t Target, d Drawing) (path string, body object) {
	path, body = "/images/generations", object{"model": t.Model, "prompt": d.Prompt, "n": 1, "size": sizeOf(d.Aspect)}
	if len(d.References) > 0 {
		var refs []object
		for _, p := range d.References {
			refs = append(refs, object{"image_url": p.url()})
		}
		path, body["images"] = "/images/edits", refs
	}
	return path, body
}

// sizeOf is the size in pixels that comes nearest to an aspect, which OpenAI does not know
// by that: each side has to be a multiple of 16.
func sizeOf(aspect string) string {
	wide, high, _ := strings.Cut(aspect, ":")
	w, _ := strconv.Atoi(wide)
	h, _ := strconv.Atoi(high)
	if w <= 0 || h <= 0 {
		return "auto"
	}
	side := func(n int) int { return max(1, (longEdge*n/max(w, h)+8)/16) * 16 }
	return fmt.Sprintf("%dx%d", side(w), side(h))
}

func readOpenAIDrawing(t Target, raw []byte) (string, *Drawn, error) {
	var a struct {
		Data  paintings `json:"data"`
		Usage struct {
			Output count `json:"output_tokens"`
			Input  struct {
				Text  count `json:"text_tokens"`
				Image count `json:"image_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", nil, &Error{Kind: KindUnavailable, Err: err}
	}
	return a.Data.first(estimate(t.Model, a.Usage.Input.Text.n, a.Usage.Input.Image.n, 0, a.Usage.Output.n))
}

func openRouterDrawing(t Target, d Drawing) (path string, body object) {
	body = object{"model": t.Model, "prompt": d.Prompt, "n": 1}
	if d.Aspect != "" {
		body["aspect_ratio"] = d.Aspect
	}
	if len(d.References) > 0 {
		var refs []object
		for _, p := range d.References {
			refs = append(refs, object{"type": "image_url", "image_url": object{"url": p.url()}})
		}
		body["input_references"] = refs
	}
	return "/images", body
}

func readOpenRouterDrawing(_ Target, raw []byte) (string, *Drawn, error) {
	var a struct {
		Data  paintings `json:"data"`
		Usage struct {
			Cost *float64 `json:"cost"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", nil, &Error{Kind: KindUnavailable, Err: err}
	}
	out := &Drawn{}
	if a.Usage.Cost != nil {
		out.Cost, out.Priced = *a.Usage.Cost, true
	}
	return a.Data.first(out)
}

func geminiDrawing(t Target, d Drawing) (path string, body object) {
	parts := []object{{"text": d.Prompt}}
	for _, p := range d.References {
		parts = append(parts, object{"inlineData": object{"mimeType": p.Type, "data": p.base64()}})
	}
	config := object{"responseModalities": []string{"TEXT", "IMAGE"}}
	if d.Aspect != "" {
		config["imageConfig"] = object{"aspectRatio": d.Aspect}
	}
	return "/models/" + url.PathEscape(t.Model) + ":generateContent", object{
		"contents": []object{{"role": "user", "parts": parts}}, "generationConfig": config,
	}
}

func readGeminiDrawing(t Target, raw []byte) (string, *Drawn, error) {
	var a struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
					// Thought marks what the model wrote or drew for itself on the way.
					Thought bool `json:"thought"`
					Inline  *struct {
						Type string `json:"mimeType"`
						Data string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		Feedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		Usage struct {
			Prompt   count `json:"promptTokenCount"`
			Output   count `json:"candidatesTokenCount"`
			Thoughts count `json:"thoughtsTokenCount"`
			Details  []struct {
				Modality string `json:"modality"`
				Tokens   count  `json:"tokenCount"`
			} `json:"candidatesTokensDetails"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", nil, &Error{Kind: KindUnavailable, Err: err}
	}
	said, why := "", a.Feedback.BlockReason
	for _, c := range a.Candidates {
		for _, p := range c.Content.Parts {
			switch {
			case p.Thought:
			case p.Inline == nil:
				if !strings.HasPrefix(p.Text, "\x01") { // one that is too long to be passed on
					said += p.Text
				}
			default:
				// Without the parts of the output all of it counts as the picture.
				image, text := a.Usage.Output.n, a.Usage.Thoughts.n
				for _, d := range a.Usage.Details {
					if d.Modality == "IMAGE" {
						image, text = d.Tokens.n, text+max(a.Usage.Output.n-d.Tokens.n, 0)
					}
				}
				out := estimate(t.Model, a.Usage.Prompt.n, 0, text, image)
				out.Type = p.Inline.Type
				return p.Inline.Data, out, nil
			}
		}
		why = cmp.Or(why, c.FinishReason)
	}
	// It refused, or only talked.
	if said = cmp.Or(strings.TrimSpace(said), why); said == "" {
		return "", nil, &Error{Kind: KindUnavailable, Err: ErrNoPicture}
	}
	return "", nil, &Error{Kind: KindBadRequest, Code: why, Err: errors.New(said)}
}
