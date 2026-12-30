package filter_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/filter"
)

// A filter either says which events it lets through, or what is wrong with it: one that
// would never let any through must not pass for one that works. Whatever it does, it ends.
func TestRun(t *testing.T) {
	said := func(text string) map[string]any {
		return map[string]any{"from": "Lee", "text": text, "at": "2027-01-18T09:00:00+08:00"}
	}
	all := []map[string]any{said("The release is out."), said("")}
	turns := []map[string]any{{"text": "", "failed": true, "at": "", "files": []map[string]any{{"path": "db/7.sql", "added": 1, "removed": 0}}}}
	for _, c := range []struct {
		written string
		all     []map[string]any
		want    string
	}{
		{`e => e.text.includes("release")`, all, "[true false]"},
		{"// the release\nfunction (e) { return /release/.test(e.text) } // ends;\n", all, "[true false]"},
		{`({ from, text }) => from === "Lee" && text.match(/out/);`, all, "[true false]"},
		{`e => new Date(e.at).getHours() === 9`, all, "[true true]"},
		{`(() => { let n = 0; return e => ++n > 1 })()`, all, "[false false]"},
		{`e => e.failed && e.files.some(f => f.path.startsWith("db/"))`, turns, "[true]"},
		{`e => e.sender === "Lee"`, all, "TypeError: e has no sender, but at, from, text"},
		{`e => e.files.some(f => f.name === "db")`, turns, "TypeError: a file has no name, but added, path, removed"},
		{`e => { e.text.includes("release") }`, all, "TypeError: it returned nothing, and not true or false"},
		{`async e => true`, all, "TypeError: it must not be async"},
		{`true`, all, "TypeError: it is no function"},
		{`e.text.includes("release")`, all, "ReferenceError: e is not defined"},
		{"e =>\n e.text.includes(", all, "SyntaxError"},
		{`e => { try { for (;;); } finally { for (;;); } }`, all, "it takes too long"},
		{`e => { const all = []; for (;;) all.push([all.length]) }`, all, "it takes too much memory"},
		{`e => { const f = () => f() + 1; return f() }`, all, "RangeError"},
		{`e => fetch("https://example.org")`, all, "ReferenceError: fetch is not defined"},
		{`e => eval("true")`, all, "EvalError"},
		{`e => { throw e.text }`, all, "it threw The release is out."},
	} {
		began := time.Now()
		through, problem := filter.Run(t.Context(), c.written, time.FixedZone("", 8*3600), c.all)
		got := problem
		if problem == "" {
			got = fmt.Sprint(through)
		}
		if got != c.want && (problem == "" || !strings.HasPrefix(got, c.want)) {
			t.Errorf("%s: %s", c.written, got)
		}
		if took := time.Since(began); took > filter.Within+2*time.Second {
			t.Errorf("%s: it took %s", c.written, took)
		}
	}
}
