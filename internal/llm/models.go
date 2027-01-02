package llm

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Model is one a provider offers.
type Model struct {
	// ID is what a Target takes.
	ID string
	// Name is for people; it is the ID where the provider has no other.
	Name string
	// Blind means that the provider says it takes no pictures.
	Blind bool
	// Context is how many tokens it takes, as the provider's list says; 0 where that does
	// not, as with OpenAI's.
	Context int
	// Efforts are the levels of reasoning effort to offer for it, the least first. There
	// are none where the provider says that it takes none.
	Efforts []string
	// Unsaid means that the provider's list does not say which those are: they are then
	// what any of its models may take, and EffortsFrom has better ones where more is known.
	Unsaid bool
}

// listTimeout bounds one request for a list: someone is waiting for it.
const listTimeout = 20 * time.Second

// maxModelPages stops a provider that keeps saying there is more.
const maxModelPages = 50

// Models lists the models an agent can run on: those that write text and call
// tools, as far as the provider says. The ones to suggest come first, in the
// provider's order, which mostly is newest first.
//
// It is also how a key is checked: every list but OpenRouter's needs a good
// one, and none costs anything. A provider that only makes speech has none, and is asked
// for its voices.
func Models(ctx context.Context, provider string, access Access) ([]Model, error) {
	l := lister{provider: provider, access: access, client: &http.Client{Timeout: listTimeout}, wants: forText}
	var models []Model
	var err error
	switch provider {
	case ProviderChatGPT:
		models, err = l.chatGPT(ctx)
	case ProviderAnthropic:
		models, err = l.anthropic(ctx)
	case ProviderOpenAI:
		models, err = l.openAI(ctx)
	case ProviderGemini:
		models, err = l.gemini(ctx)
	case ProviderOpenRouter:
		models, err = l.openRouter(ctx)
	case ProviderVocu:
		_, err = l.vocu(ctx)
	default:
		if !IsCompatible(provider) {
			return nil, &Error{Kind: KindBadRequest, Provider: provider}
		}
		if CompatibleAPI(provider) == APIAnthropic {
			if models, err = l.anthropic(ctx); noList(err) {
				err = nil
			}
			break
		}
		models, err = l.compatible(ctx)
	}
	if err != nil {
		return nil, access.classify(provider, err)
	}
	slices.SortStableFunc(models, func(a, b Model) int { return cmp.Compare(rank(provider, a), rank(provider, b)) })
	return models, nil
}

// suggested are the models to start with. Dated versions of them count too.
var suggested = map[string]string{
	ProviderChatGPT:    "gpt-6.1-sol",
	ProviderAnthropic:  "claude-opus-5-6",
	ProviderOpenAI:     "gpt-6.1-sol",
	ProviderGemini:     "gemini-3.8-flash",
	ProviderOpenRouter: "deepseek/deepseek-v4-pro",
}

func rank(provider string, m Model) int {
	if strings.HasPrefix(m.ID, suggested[provider]) {
		return 0
	}
	return 1
}

type lister struct {
	provider string
	access   Access
	client   *http.Client
	// wants says by the name of a model whether it is one that is looked for, where a
	// provider lists all it has.
	wants func(id string) bool
}

// get reads one page into out.
func (l lister) get(ctx context.Context, path string, query url.Values, out any) error {
	u := l.access.base(l.provider) + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return &Error{Kind: KindBadRequest, Err: err}
	}
	for k, v := range l.access.header(l.provider) {
		req.Header.Set(k, v)
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return decodeError(resp.StatusCode, resp.Header, b)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out); err != nil {
		// A wrong base URL often leads to somebody's web page.
		return &Error{Kind: KindUnavailable, Err: err}
	}
	return nil
}

func (l lister) chatGPT(ctx context.Context) ([]Model, error) {
	var list struct {
		Models []struct {
			Slug       string `json:"slug"`
			Name       string `json:"display_name"`
			Visibility string `json:"visibility"`
			Levels     levels `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := l.get(ctx, "/models", nil, &list); err != nil {
		return nil, err
	}
	var models []Model
	for _, m := range list.Models {
		if m.Visibility == "list" {
			models = append(models, Model{ID: m.Slug, Name: cmp.Or(m.Name, m.Slug), Efforts: m.Levels.or(Efforts(l.provider))})
		}
	}
	return models, nil
}

func (l lister) anthropic(ctx context.Context) ([]Model, error) {
	var models []Model
	query := url.Values{"limit": {"1000"}}
	for range maxModelPages {
		var page struct {
			Data []struct {
				ID   string `json:"id"`
				Name string `json:"display_name"`
				Max  length `json:"max_input_tokens"`
				Can  struct {
					// Whether it takes one at all, and each of the levels.
					Effort map[string]json.RawMessage `json:"effort"`
				} `json:"capabilities"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := l.get(ctx, "/models", query, &page); err != nil {
			return nil, err
		}
		for _, m := range page.Data {
			takes, unsaid := Efforts(l.provider), m.Can.Effort == nil
			if !unsaid {
				takes = slices.DeleteFunc(slices.Clone(efforts), func(level string) bool {
					var is struct {
						Supported bool `json:"supported"`
					}
					return json.Unmarshal(m.Can.Effort[level], &is) != nil || !is.Supported
				})
			}
			models = append(models, Model{ID: m.ID, Name: cmp.Or(m.Name, m.ID), Context: int(m.Max), Efforts: takes, Unsaid: unsaid})
		}
		if !page.HasMore || page.LastID == "" || page.LastID == query.Get("after_id") {
			break
		}
		query.Set("after_id", page.LastID)
	}
	return models, nil
}

// notForText are the parts of OpenAI's and Gemini's names that mark a model
// for something else.
var notForText = []string{"audio", "embedding", "image", "instruct", "live", "moderation", "nano-banana", "realtime", "search", "transcribe", "tts"}

func forText(id string) bool {
	return !slices.ContainsFunc(notForText, func(part string) bool { return strings.Contains(id, part) })
}

func (l lister) openAI(ctx context.Context) ([]Model, error) {
	type entry struct {
		ID      string `json:"id"`
		Created int64  `json:"created"`
		lengths        // OpenAI says nothing of it, but another address may
	}
	var list struct {
		Data []entry `json:"data"`
	}
	if err := l.get(ctx, "/models", nil, &list); err != nil {
		return nil, err
	}
	slices.SortStableFunc(list.Data, func(a, b entry) int { return cmp.Compare(b.Created, a.Created) })
	var models []Model
	for _, m := range list.Data {
		// The list has everything OpenAI sells and says no more about it.
		// Behind another address there may be models of any name.
		if l.wants(m.ID) && (l.access.BaseURL != "" || strings.HasPrefix(m.ID, "gpt-")) {
			one := Model{ID: m.ID, Name: m.ID, Context: m.context()}
			if l.access.BaseURL != "" || !BeforeGPT5(m.ID) { // reasoning came with GPT-5
				one.Efforts, one.Unsaid = Efforts(l.provider), true
			}
			models = append(models, one)
		}
	}
	return models, nil
}

// BeforeGPT5 reports whether a model of OpenAI's is older than that. Some of them take no
// more than 8,192 tokens, and OpenAI's list says so of none.
func BeforeGPT5(id string) bool {
	return strings.HasPrefix(id, "gpt-3") || strings.HasPrefix(id, "gpt-4")
}

func (l lister) gemini(ctx context.Context) ([]Model, error) {
	var models []Model
	query := url.Values{"pageSize": {"1000"}}
	for range maxModelPages {
		var page struct {
			Models []struct {
				Name    string   `json:"name"` // "models/<id>"
				Display string   `json:"displayName"`
				Methods []string `json:"supportedGenerationMethods"`
				// It is left out where it is not so.
				Thinks bool   `json:"thinking"`
				Max    length `json:"inputTokenLimit"`
			} `json:"models"`
			Next string `json:"nextPageToken"`
		}
		if err := l.get(ctx, "/models", query, &page); err != nil {
			return nil, err
		}
		for _, m := range page.Models {
			id := strings.TrimPrefix(m.Name, "models/")
			if slices.Contains(m.Methods, "generateContent") && l.wants(id) {
				one := Model{ID: id, Name: cmp.Or(m.Display, id), Context: int(m.Max)}
				if m.Thinks || l.access.BaseURL != "" { // another address may not say it
					one.Efforts, one.Unsaid = Efforts(l.provider), true
				}
				models = append(models, one)
			}
		}
		if page.Next == "" || page.Next == query.Get("pageToken") {
			break
		}
		query.Set("pageToken", page.Next)
	}
	return models, nil
}

func (l lister) openRouter(ctx context.Context) ([]Model, error) {
	// Anyone may read the list, so the key is checked apart.
	var key struct{}
	if err := l.get(ctx, "/key", nil, &key); err != nil {
		return nil, err
	}
	var list struct {
		Data []struct {
			ID         string   `json:"id"`
			Name       string   `json:"name"`
			Context    length   `json:"context_length"`
			Parameters []string `json:"supported_parameters"`
			Takes      struct {
				Input []string `json:"input_modalities"`
			} `json:"architecture"`
			Reasoning *struct {
				Efforts levels `json:"supported_efforts"`
			} `json:"reasoning"`
		} `json:"data"`
	}
	if err := l.get(ctx, "/models", nil, &list); err != nil {
		return nil, err
	}
	var models []Model
	for _, m := range list.Data {
		if slices.Contains(m.Parameters, "tools") {
			var takes []string
			// With null it takes any level, and without the member none.
			if r := m.Reasoning; r != nil && r.Efforts.there || r == nil && slices.Contains(m.Parameters, "reasoning_effort") {
				takes = Efforts(l.provider)
				if r != nil {
					takes = r.Efforts.or(takes)
				}
			}
			models = append(models, Model{ID: m.ID, Name: cmp.Or(m.Name, m.ID), Context: int(m.Context), Blind: !slices.Contains(m.Takes.Input, "image"), Efforts: takes})
		}
	}
	return models, nil
}
