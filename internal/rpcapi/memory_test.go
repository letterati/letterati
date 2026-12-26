package rpcapi_test

import (
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestTheOwnerSeesWhatAnAgentKeeps(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewMemoryServiceClient(h, c.URL+rpcapi.Prefix)
	ferney, voltaire := uuid.NewString(), uuid.NewString()
	for name, id := range map[string]string{"Ferney": ferney, "Voltaire": voltaire} {
		if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
			WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		"INSERT INTO contexts (id, member_id, system, tools, created_at) SELECT m.id, m.id, '', '[]', now() FROM members m WHERE m.person_id = $1",
		"INSERT INTO timeline (agent_id, seq, kind, known_at, context_id) SELECT $1::uuid, 1, 'step', now(), id FROM contexts",
		`INSERT INTO memories SELECT $1::uuid, v.name, v.version, v.text, 1, now()
			FROM (VALUES ('', 1, 'old'), ('', 2, 'new'), ('trip', 1, 'soon'), ('diet', 1, 'tea'), ('diet', 2, '')) AS v (name, version, text)`,
	} {
		if _, err := c.pool.Exec(ctx, q, ferney); err != nil {
			t.Fatal(err)
		}
	}
	now, err := api.ListMemories(ctx, connect.NewRequest(&letterativ1.ListMemoriesRequest{AgentId: ferney}))
	if err != nil {
		t.Fatal(err)
	}
	if m := now.Msg; m.GetList().GetText() != "new" || m.GetList().GetVersion() != 2 || m.GetList().GetAt() == nil ||
		len(m.GetDocuments()) != 1 || m.GetDocuments()[0].GetName() != "trip" || len(m.GetGone()) != 1 || m.GetGone()[0].GetName() != "diet" {
		t.Errorf("now %v", m)
	}
	for name, want := range map[string][]string{"": {"new", "old"}, "diet": {"", "tea"}, "nothing": nil} {
		all, err := api.ListMemoryVersions(ctx, connect.NewRequest(&letterativ1.ListMemoryVersionsRequest{AgentId: ferney, Name: name}))
		if err != nil || len(all.Msg.GetVersions()) != len(want) {
			t.Fatalf("%q: %v %v", name, all, err)
		}
		for i, v := range all.Msg.GetVersions() {
			if v.GetText() != want[i] || int(v.GetVersion()) != len(want)-i {
				t.Errorf("%q: %v", name, v)
			}
		}
	}
	other, err := api.ListMemories(ctx, connect.NewRequest(&letterativ1.ListMemoriesRequest{AgentId: voltaire}))
	if err != nil || other.Msg.GetList() != nil || len(other.Msg.GetDocuments()) != 0 {
		t.Errorf("the other has %v %v", other, err)
	}
	if _, err := api.ListMemories(ctx, connect.NewRequest(&letterativ1.ListMemoriesRequest{AgentId: "x"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("nobody: %v", err)
	}
}
