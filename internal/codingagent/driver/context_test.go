package driver_test

import (
	"testing"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

// How long a conversation is, as each program says it: its own, not that of a
// subagent, and not what it was before it was made shorter.
func TestContext(t *testing.T) {
	codexUses := func(thread, last string) string {
		return `{"method":"thread/tokenUsage/updated","params":{"threadId":"` + thread + `","tokenUsage":{"total":{"totalTokens":900000},"last":{` + last + `},"modelContextWindow":190000}}}`
	}
	codexSet := func(more string) told {
		c := runs(codexUses("T", `"inputTokens":100000,"totalTokens":120000`))
		c[1] = `{"id":"<config/read>","result":{"config":{` + more + `}}}`
		return c
	}
	claudeSays := func(parent, usage string) string {
		return `{"type":"assistant","uuid":"u1","parent_tool_use_id":` + parent + `,"message":{"id":"m1","content":[{"type":"text","text":"Hm."}],"usage":{` + usage + `}}}`
	}
	claudeIs := func(tokens, auto string) string {
		return `{"type":"control_response","response":{"subtype":"success","request_id":"<get_context_usage>","response":{"totalTokens":` + tokens + `,"maxTokens":200000,"autoCompactThreshold":167000,"isAutoCompactEnabled":` + auto + `}}}`
	}
	agyUses := func(used string) string {
		return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"usage_update","used":` + used + `,"size":1000000}}}`
	}
	const (
		answer  = `"input_tokens":5,"cache_creation_input_tokens":1000,"cache_read_input_tokens":80000,"output_tokens":700`
		shorter = `{"type":"system","subtype":"compact_boundary","uuid":"u6","compact_metadata":{"trigger":"auto","post_tokens":9000}}`
	)
	for name, c := range map[string]struct {
		d    driver.Driver
		told told
		want driver.Context
	}{
		"codex":                      {driver.Codex(), codexSet(``), driver.Context{Tokens: 120000, Window: 190000, Limit: 180000}},
		"codex with a limit":         {driver.Codex(), codexSet(`"model_auto_compact_token_limit":150000`), driver.Context{Tokens: 120000, Window: 190000, Limit: 150000}},
		"codex with another count":   {driver.Codex(), codexSet(`"model_auto_compact_token_limit":150000,"model_auto_compact_token_limit_scope":"body_after_prefix"`), driver.Context{Tokens: 120000, Window: 190000}},
		"codex and a subagent":       {driver.Codex(), append(codexSet(``), codexUses("S", `"inputTokens":7,"totalTokens":8`)), driver.Context{Tokens: 120000, Window: 190000, Limit: 180000}},
		"codex makes it shorter":     {driver.Codex(), append(codexSet(``), began("T", "V", `"type":"contextCompaction","id":"k1"`)), driver.Context{Window: 190000, Limit: 180000}},
		"codex guesses what is left": {driver.Codex(), append(codexSet(``), began("T", "V", `"type":"contextCompaction","id":"k1"`), codexUses("T", `"inputTokens":0,"totalTokens":15000`), over("T", "V", `"type":"contextCompaction","id":"k1"`)), driver.Context{Tokens: 15000, Window: 190000, Limit: 180000}},

		"claude":                  {driver.Claude(), ready(claudeSays("null", answer)), driver.Context{Tokens: 81005}},
		"claude and its limit":    {driver.Claude(), ready(claudeSays("null", answer), claudeIs("70000", "true")), driver.Context{Tokens: 81005, Window: 200000, Limit: 167000}},
		"claude never does it":    {driver.Claude(), ready(claudeSays("null", answer), claudeIs("70000", "false")), driver.Context{Tokens: 81005, Window: 200000}},
		"claude and a subagent":   {driver.Claude(), ready(claudeSays("null", answer), claudeSays(`"A"`, `"input_tokens":3`)), driver.Context{Tokens: 81005}},
		"claude makes it shorter": {driver.Claude(), ready(claudeSays("null", answer), claudeIs("70000", "true"), shorter), driver.Context{Window: 200000, Limit: 167000}},
		"claude knows the rest":   {driver.Claude(), ready(claudeSays("null", answer), shorter, claudeIs("26845", "true")), driver.Context{Tokens: 26845, Window: 200000, Limit: 167000}},

		"antigravity": {driver.Antigravity(), agyReady(agyUses("50000"), agyUses("0")), driver.Context{Tokens: 50000, Window: 1000000}},

		"pi":                  {driver.Pi(), piReady(piTells(`{"context":{"tokens":50000,"window":200000,"limit":183616}}`)), driver.Context{Tokens: 50000, Window: 200000, Limit: 183616}},
		"pi makes it shorter": {driver.Pi(), piReady(piTells(`{"context":{"tokens":50000,"window":200000,"limit":183616}}`), piTells(`{"context":{"tokens":0,"window":200000,"limit":183616}}`)), driver.Context{Window: 200000, Limit: 183616}},
		"nobody has that":     {driver.Pi(), piReady(piTells(`{"context":{"tokens":-1,"window":9000000000000,"limit":-5}}`)), driver.Context{}},
	} {
		t.Run(name, func(t *testing.T) {
			var last driver.Session
			c.told.play(t, c.d, driver.Open{Directory: "/w"}, func(s driver.Session) driver.Session {
				last = again(t, c.d, s)
				return last
			})
			if got := last.Context(); got == nil || *got != c.want {
				t.Errorf("it is %+v", got)
			}
		})
	}
	if s, _ := driver.Claude().Begin(driver.Open{Session: "s1"}); s.Context() != nil {
		t.Error("a process that has said nothing yet takes away what was known")
	}
}
