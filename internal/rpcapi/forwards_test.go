package rpcapi_test

import (
	"net/url"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestForwards(t *testing.T) {
	c := serve(t)
	ctx := t.Context()
	_, h := c.page()
	api := letterativ1connect.NewForwardServiceClient(h, c.URL+rpcapi.Prefix)
	enter := func(name string) (*connect.Response[letterativ1.EnterForwardResponse], error) {
		return api.EnterForward(ctx, connect.NewRequest(&letterativ1.EnterForwardRequest{Name: name, Path: "/a?b"}))
	}
	if _, err := enter("app"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without a session: %v", err)
	}
	c.login(t, h)
	agent, space, id := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, q := range []string{
		"INSERT INTO persons (id, kind, name, created_at) VALUES ('" + agent + "', 'agent', 'Ferney', now())",
		"INSERT INTO conversations (id, created_at) VALUES ('" + agent + "', now())",
		"INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ('" + agent + "', '" + agent + "', '" + agent + "', now())",
		"INSERT INTO agents (person_id, main_conversation_id, about, user_name, language) VALUES ('" + agent + "', '" + agent + "', '', '', 'en')",
		"INSERT INTO agent_versions (agent_id, version, name, about, user_name, by_self, created_at) VALUES ('" + agent + "', 1, 'Ferney', '', '', false, now())",
		"INSERT INTO spaces (id, name, kind, config, created_at) VALUES ('" + space + "', 'Atelier', 'container', '{}', now())",
		"INSERT INTO space_grants (space_id, agent_id, mode, note, main, created_at) VALUES ('" + space + "', '" + agent + "', 'exclusive', '', true, now())",
		"INSERT INTO port_forwards (id, name, space_id, agent_id, port, created_at) VALUES ('" + id + "', 'app', '" + space + "', '" + agent + "', 3000, now())",
		"INSERT INTO port_forwards (id, name, space_id, agent_id, path, created_at) VALUES ('" + uuid.NewString() + "', 'site', '" + space + "', '" + agent + "', '/home/agent/site', now() + interval '1 second')",
	} {
		if _, err := c.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	list := func() []*letterativ1.Forward {
		t.Helper()
		res, err := api.ListForwards(ctx, connect.NewRequest(&letterativ1.ListForwardsRequest{AgentId: agent}))
		if err != nil {
			t.Fatal(err)
		}
		if !res.Msg.GetReady() {
			t.Error("no domain is set up")
		}
		return res.Msg.GetForwards()
	}
	all := list()
	if len(all) != 2 || all[0].GetPort() != 3000 || all[0].GetUrl() != "https://app.links.example/" || all[0].GetSpaceId() != space || all[0].GetPublic() || all[1].GetPath() != "/home/agent/site" ||
		all[0].GetState() != letterativ1.ForwardState_FORWARD_STATE_UNSPECIFIED {
		t.Errorf("there is %v", all)
	}
	res, err := enter("app")
	if err != nil {
		t.Fatal(err)
	}
	if u, err := url.Parse(res.Msg.GetUrl()); err != nil || u.Scheme != "https" || u.Host != "app.links.example" || u.Query().Get("ticket") == "" || strings.Contains(u.String(), "letterati_test") {
		t.Errorf("it goes on to %s", res.Msg.GetUrl())
	}
	if _, err := api.SetForwardPublic(ctx, connect.NewRequest(&letterativ1.SetForwardPublicRequest{ForwardId: id, Public: true})); err != nil {
		t.Fatal(err)
	}
	if all := list(); !all[0].GetPublic() || all[1].GetPublic() {
		t.Errorf("then there is %v", all)
	}
	if _, err := api.CloseForward(ctx, connect.NewRequest(&letterativ1.CloseForwardRequest{ForwardId: id})); err != nil {
		t.Fatal(err)
	}
	if all := list(); len(all) != 1 {
		t.Errorf("then there is %v", all)
	}
	for what, err := range map[string]error{
		"closed twice": func() error {
			_, err := api.CloseForward(ctx, connect.NewRequest(&letterativ1.CloseForwardRequest{ForwardId: id}))
			return err
		}(),
		"opened closed": func() error { _, err := enter("app"); return err }(),
	} {
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: %v", what, err)
		}
	}
}
