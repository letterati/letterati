package rpcapi_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestTheOwnerSeesTheSkillsOfAnAgent(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewSkillServiceClient(h, c.URL+rpcapi.Prefix)
	ferney, voltaire := uuid.NewString(), uuid.NewString()
	for name, id := range map[string]string{"Ferney": ferney, "Voltaire": voltaire} {
		if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
			WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
	}
	none, err := api.ListSkills(ctx, connect.NewRequest(&letterativ1.ListSkillsRequest{AgentId: ferney}))
	if err != nil || len(none.Msg.GetSkills()) != 0 || none.Msg.GetHasHome() || none.Msg.GetTriedAt() != nil || none.Msg.GetDoneAt() != nil || none.Msg.GetMaxSkills() == 0 {
		t.Errorf("before there are any: %v %v", none, err)
	}

	manifest := "---\nname: bake-bread\ndescription: How to bake.\n---\n<script>alert(1)</script>\n"
	ids := map[string]uuid.UUID{}
	for name, text := range map[string]string{"SKILL.md": manifest, "page.html": "<script>alert(1)</script>"} {
		f, err := c.files.Take(ctx, name, int64(len(text)), strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = f.ID
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"UPDATE files SET state = 'kept'", nil},
		{`INSERT INTO skills SELECT $1::uuid, v.name, v.version, v.description, v.deleted, now()
			FROM (VALUES ('bake-bread', 1, 'How to bake.', false), ('bake-bread', 2, 'How to bake bread.', false), ('mend-socks', 1, 'Socks.', false), ('mend-socks', 2, 'Socks.', true)) AS v (name, version, description, deleted)`, []any{ferney}},
		{"INSERT INTO skill_files VALUES ($1, 'bake-bread', 2, 'SKILL.md', $2, 420, 1), ($1, 'bake-bread', 2, 'more/page.html', $3, 420, 1)", []any{ferney, ids["SKILL.md"], ids["page.html"]}},
		{`INSERT INTO skill_states VALUES ($1, '{}', '[{"name": "Sketch", "why": "name", "since": "2026-12-20T10:00:00Z"}, {"name": "x", "why": "front", "detail": "line 2", "since": "2026-12-20T10:00:00Z"}]', 'away', now(), now())`, []any{ferney}},
	} {
		if _, err := c.pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	now, err := api.ListSkills(ctx, connect.NewRequest(&letterativ1.ListSkillsRequest{AgentId: ferney}))
	if err != nil {
		t.Fatal(err)
	}
	if m := now.Msg; len(m.GetSkills()) != 1 || m.GetSkills()[0].GetVersion() != 2 || m.GetSkills()[0].GetDescription() != "How to bake bread." || m.GetSkills()[0].GetAt() == nil ||
		len(m.GetGone()) != 1 || m.GetGone()[0].GetName() != "mend-socks" || !m.GetGone()[0].GetDeleted() ||
		len(m.GetRefused()) != 2 || m.GetRefused()[0].GetReason() != letterativ1.RefusedSkill_REASON_NAME || m.GetRefused()[1].GetReason() != letterativ1.RefusedSkill_REASON_FRONT || m.GetRefused()[1].GetDetail() != "line 2" || m.GetRefused()[1].GetSince() == nil ||
		m.GetProblem() != letterativ1.ListSkillsResponse_PROBLEM_AWAY || m.GetDoneAt() == nil {
		t.Errorf("now %v", m)
	}
	all, err := api.ListSkillVersions(ctx, connect.NewRequest(&letterativ1.ListSkillVersionsRequest{AgentId: ferney, Name: "mend-socks"}))
	if err != nil || len(all.Msg.GetVersions()) != 2 || !all.Msg.GetVersions()[0].GetDeleted() || all.Msg.GetVersions()[1].GetVersion() != 1 {
		t.Errorf("its versions: %v %v", all, err)
	}
	one, err := api.GetSkillVersion(ctx, connect.NewRequest(&letterativ1.GetSkillVersionRequest{AgentId: ferney, Name: "bake-bread", Version: 2}))
	if err != nil || one.Msg.GetText() != manifest || one.Msg.GetTruncated() || len(one.Msg.GetFiles()) != 2 || one.Msg.GetFiles()[1].GetPath() != "more/page.html" {
		t.Fatalf("what is in it: %v %v", one, err)
	}
	// The files are to be downloaded, and never shown as what they say they are.
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+rpcapi.FilesPath+one.Msg.GetFiles()[1].GetFileId(), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.Do(get)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), "<script>") || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Errorf("a file of it: %s %s %s", res.Status, res.Header, body)
	}

	for what, req := range map[string]*letterativ1.GetSkillVersionRequest{
		"another agent's": {AgentId: voltaire, Name: "bake-bread", Version: 2},
		"a deleted one":   {AgentId: ferney, Name: "mend-socks", Version: 2},
		"none":            {AgentId: ferney, Name: "nothing", Version: 1},
	} {
		if _, err := api.GetSkillVersion(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: %v", what, err)
		}
	}
	if other, err := api.ListSkills(ctx, connect.NewRequest(&letterativ1.ListSkillsRequest{AgentId: voltaire})); err != nil || len(other.Msg.GetSkills())+len(other.Msg.GetGone())+len(other.Msg.GetRefused()) != 0 {
		t.Errorf("the other has %v %v", other, err)
	}
	if _, err := api.ListSkills(ctx, connect.NewRequest(&letterativ1.ListSkillsRequest{AgentId: "x"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("nobody: %v", err)
	}
	_, stranger := c.page()
	if _, err := letterativ1connect.NewSkillServiceClient(stranger, c.URL+rpcapi.Prefix).ListSkills(ctx, connect.NewRequest(&letterativ1.ListSkillsRequest{AgentId: ferney})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without a session: %v", err)
	}
}
