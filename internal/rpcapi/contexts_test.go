package rpcapi_test

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/tests3"
	"github.com/letterati/letterati/internal/wake"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// Both memories stand in a request as one part. Whoever looks up what an agent had before it
// has to find both there, or takes the one that is missing for forgotten.
func TestARequestIsToldWithBothMemories(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, url := t.Context(), c.URL+rpcapi.Prefix
	kept, _ := tests3.Files(t, c.pool, c.clock, 1<<20)
	ada := uuid.New().String()
	if _, err := letterativ1connect.NewAgentServiceClient(h, url).
		WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: ada, Letter: &letterativ1.Letter{To: "Ada", Text: "Hello."}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	runner := wake.New(wake.Options{
		Pool: c.pool, Clock: c.clock, Log: slog.New(slog.DiscardHandler), Bell: c.ring, Agents: agents.New(c.pool, c.clock, c.ring), Files: kept,
		Model: model(func(llm.Target, llm.Request) llm.Result { return llm.Result{} }),
		Line: func(context.Context, uuid.UUID, string) ([]llm.Target, error) {
			return []llm.Target{{Provider: llm.ProviderOpenAI, Model: "gpt"}}, nil
		},
	})
	var running sync.WaitGroup
	t.Cleanup(running.Wait)
	running.Go(func() { runner.Run(ctx) })

	pages := letterativ1connect.NewContextServiceClient(h, url)
	var one *letterativ1.ContextSummary
	for deadline := time.Now().Add(20 * time.Second); one.GetSteps() == 0; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("she took no step")
		}
		list, err := pages.ListContexts(ctx, connect.NewRequest(&letterativ1.ListContextsRequest{AgentId: ada}))
		if err != nil {
			t.Fatal(err)
		}
		if all := list.Msg.GetContexts(); len(all) > 0 {
			one = all[0]
		}
	}
	if _, err := c.pool.Exec(ctx, "UPDATE contexts SET public_memory = 'Sings on Sundays.', memory = 'Is afraid of geese.' WHERE id = $1", one.GetId()); err != nil {
		t.Fatal(err)
	}
	whole, err := pages.GetContext(ctx, connect.NewRequest(&letterativ1.GetContextRequest{AgentId: ada, Id: one.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	step := whole.Msg.GetSteps()[0].GetId()
	sent, err := pages.GetContextStep(ctx, connect.NewRequest(&letterativ1.GetContextStepRequest{AgentId: ada, ContextId: one.GetId(), Step: step}))
	if err != nil {
		t.Fatal(err)
	}
	const memory = letterativ1.RequestPart_REQUEST_PART_MEMORY
	head := sent.Msg.GetHead()
	if i := slices.Index(head, memory); i < 0 || slices.Contains(head[i+1:], memory) {
		t.Errorf("the parts are %v", head)
	}
	text, err := pages.GetContextText(ctx, connect.NewRequest(&letterativ1.GetContextTextRequest{
		AgentId: ada, ContextId: one.GetId(), Step: step, What: &letterativ1.GetContextTextRequest_Head{Head: memory},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := text.Msg.GetText(); !strings.Contains(got, "Sings on Sundays.") || !strings.Contains(got, "Is afraid of geese.") {
		t.Errorf("the memory is told as %q", got)
	}
}
