package rpcapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/calls"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/speech"
	"github.com/letterati/letterati/internal/tests3"
	"github.com/letterati/letterati/internal/voices"
	"github.com/letterati/letterati/internal/wake"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

type model func(of llm.Target, req llm.Request) llm.Result

func (m model) Generate(_ context.Context, of llm.Target, req llm.Request) (llm.Result, error) {
	return m(of, req), nil
}

// Whatever a model is asked beside the agents' own steps is on a page before it is answered,
// and what became of it afterwards, also when nobody is left to say that: on that of the
// agent it is for, and with all others, for whomever. None of it says what it was about.
func TestThePagesHaveTheCallsOfModels(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, url, log := t.Context(), c.URL+rpcapi.Prefix, slog.New(slog.DiscardHandler)
	kept, _ := tests3.Files(t, c.pool, c.clock, 1<<20)
	ada, bea := uuid.New(), uuid.New()
	for id, name := range map[uuid.UUID]string{ada: "Ada", bea: "Bea"} {
		if _, err := letterativ1connect.NewAgentServiceClient(h, url).
			WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id.String(), Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
	}
	// told is what the page of an agent, or without one that of all, has for a purpose: each call, and what they come to.
	told := func(of, purpose string) (each, totals []string) {
		t.Helper()
		res, err := letterativ1connect.NewCallServiceClient(h, url).ListCalls(ctx, connect.NewRequest(&letterativ1.ListCallsRequest{AgentId: of, Purpose: purpose}))
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range res.Msg.GetCalls() {
			each = append(each, fmt.Sprintf("%s %s:%s %s %s over=%t %d/%d/%d cost=%t %.6f", j.GetPurpose(), j.GetProvider(), j.GetModel(), j.GetState(), j.GetWhy(),
				j.TookMs != nil, j.GetInputTokens(), j.GetCachedTokens(), j.GetOutputTokens(), j.Cost != nil, j.GetCost()))
		}
		for _, s := range res.Msg.GetTotals() {
			totals = append(totals, fmt.Sprintf("%s %s:%s %d failed=%d unpriced=%d cost=%t %.6f", s.GetPurpose(), s.GetProvider(), s.GetModel(), s.GetCalls(), s.GetFailed(), s.GetUnpriced(), s.Cost != nil, s.GetCost()))
		}
		return each, totals
	}
	expect := func(when string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n%s\nnot\n%s", when, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}

	// She searches as soon as she wakes, and the other one rests.
	asked, answer := make(chan struct{}), make(chan struct{})
	var began atomic.Bool
	runner := wake.New(wake.Options{
		Pool: c.pool, Clock: c.clock, Log: log, Bell: c.ring, Agents: agents.New(c.pool, c.clock, c.ring), Files: kept,
		Model: model(func(of llm.Target, req llm.Request) llm.Result {
			if req.Search {
				close(asked)
				<-answer
				return llm.Result{Text: "By the sea.", Usage: llm.Usage{Input: 4_000, Cached: 1_000, Output: 200}}
			}
			if of.Model == ada.String() && began.CompareAndSwap(false, true) {
				return llm.Result{ToolCalls: []llm.ToolCall{{ID: "1", Name: "web_search", Args: json.RawMessage(`{"question":"Where is the harbour?"}`)}}}
			}
			return llm.Result{}
		}),
		Line: func(_ context.Context, agent uuid.UUID, _ string) ([]llm.Target, error) {
			return []llm.Target{{Provider: llm.ProviderOpenAI, Model: agent.String()}}, nil
		},
		Searchers: func(context.Context, uuid.UUID) ([]llm.Target, bool, error) {
			return []llm.Target{{Provider: llm.ProviderGemini, Model: "gemini-3.8-flash"}}, true, nil
		},
	})
	var running sync.WaitGroup
	t.Cleanup(running.Wait)
	running.Go(func() { runner.Run(ctx) })
	<-asked
	each, totals := told(ada.String(), "")
	expect("while it goes on", each, "search gemini:gemini-3.8-flash STATE_GOING_ON KIND_UNSPECIFIED over=false 0/0/0 cost=false 0.000000")
	expect("what that comes to", totals, "search gemini:gemini-3.8-flash 1 failed=0 unpriced=0 cost=false 0.000000")
	close(answer)
	const searched = "search gemini:gemini-3.8-flash STATE_DONE KIND_UNSPECIFIED over=true 4000/1000/200 cost=true 0.003075"
	for deadline := time.Now().Add(20 * time.Second); !slices.Contains(each, searched) && time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		each, _ = told(ada.String(), "")
	}

	// She has a voice that nobody knows the price of, and a painter that refuses.
	sound, err := os.ReadFile("../voices/opus/testdata/tone.mp3")
	if err != nil {
		t.Fatal(err)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/generations":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(sound)
		case "/images/generations":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"No more boats today."}}`)
		case "/models/gemini-transcribe-1:generateContent":
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"A heron."}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":800,"candidatesTokenCount":40}}`)
		default:
			_, _ = io.WriteString(w, `{"status":200,"data":[]}`)
		}
	}))
	t.Cleanup(provider.Close)
	if err := c.models.Connect(ctx, llm.ProviderVocu, "key", provider.URL); err != nil {
		t.Fatal(err)
	}
	mouth := voices.New(voices.Options{Pool: c.pool, Clock: c.clock, Log: log, Models: c.models, Files: kept})
	if err := mouth.Set(ctx, ada, []voices.Voice{{Provider: llm.ProviderVocu, ID: "market:1"}}); err != nil {
		t.Fatal(err)
	}
	if _, problem, err := mouth.Speak(ctx, ada, "Good morning."); problem != "" || err != nil {
		t.Errorf("she said nothing: %s %v", problem, err)
	}
	if got, err := command.Draw(command.Drawings{
		Pool: c.pool, Clock: c.clock, Log: log, Files: kept, Spaces: c.spaces, Dir: t.TempDir(),
		Client: llm.NewClient(func(context.Context, string) (llm.Access, error) {
			return llm.Access{Key: "key", BaseURL: provider.URL}, nil
		}, log),
		Models: func(context.Context, uuid.UUID) ([]llm.Target, error) {
			return []llm.Target{{Provider: llm.ProviderOpenAI, Model: "gpt-image-2"}}, nil
		},
	})(ctx, command.Caller{Agent: ada}, json.RawMessage(`{"prompt":"A boat.","directory":"/"}`)); !got.Failed || err != nil {
		t.Errorf("she was told %q %v", got.Text, err)
	}
	// A core that was killed has left this one.
	if _, err := dbq.New(c.pool).BeginCall(ctx, dbq.BeginCallParams{AgentID: &ada, Purpose: calls.Draw, Provider: llm.ProviderOpenAI, Model: "gpt-image-2", Now: c.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := calls.Interrupt(ctx, c.pool); err != nil {
		t.Fatal(err)
	}
	const (
		refused = "draw openai:gpt-image-2 STATE_FAILED KIND_RATE_LIMITED over=true 0/0/0 cost=false 0.000000"
		killed  = "draw openai:gpt-image-2 STATE_INTERRUPTED KIND_UNSPECIFIED over=false 0/0/0 cost=false 0.000000"
	)
	each, totals = told(ada.String(), "")
	expect("all of them", each, killed, refused, "speak vocu:v4.0 STATE_DONE KIND_UNSPECIFIED over=true 0/0/0 cost=false 0.000000", searched)
	expect("what they come to", totals, "draw openai:gpt-image-2 2 failed=2 unpriced=0 cost=false 0.000000",
		"speak vocu:v4.0 1 failed=0 unpriced=1 cost=false 0.000000", "search gemini:gemini-3.8-flash 1 failed=0 unpriced=0 cost=true 0.003075")
	each, _ = told(ada.String(), "draw")
	expect("those that draw", each, killed, refused)
	each, totals = told(bea.String(), "")
	expect("somebody else's", append(each, totals...))

	// What the user says aloud is turned into words for no agent in particular.
	ears := speech.New(speech.Options{
		Pool: c.pool, Clock: c.clock, Log: log, Dir: t.TempDir(),
		Access: func(context.Context, string) (llm.Access, error) {
			return llm.Access{Key: "key", BaseURL: provider.URL}, nil
		},
		Models: func(context.Context) ([]llm.Target, error) { return llm.Transcribers[:1], nil },
	})
	const recording = "OggS and what else there is"
	if words, err := ears.Hear(ctx, speech.Recording{Size: int64(len(recording)), Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(recording)), nil
	}}, ada); words != "A heron." || err != nil {
		t.Errorf("heard %q %v", words, err)
	}
	const heard = "hear gemini:gemini-transcribe-1 STATE_DONE KIND_UNSPECIFIED over=true 800/0/40 cost=true 0.001300"
	each, _ = told(ada.String(), "hear")
	expect("what she had heard", each)
	each, totals = told("", "")
	expect("everybody's", each[:2], heard, killed)
	expect("what everybody's come to", totals[:1], "hear gemini:gemini-transcribe-1 1 failed=0 unpriced=0 cost=true 0.001300")
	var written string
	if err := c.pool.QueryRow(ctx, "SELECT string_agg(c::text, ' ') FROM model_calls c").Scan(&written); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"harbour", "the sea", "morning", "boat", "market", "heron"} {
		if strings.Contains(written, word) {
			t.Errorf("%q is written down in %s", word, written)
		}
	}
}
