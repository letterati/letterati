package rpcapi_test

import (
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// why is the kind of a failure, and its code.
func why(err error) (letterativ1.SpaceError_Kind, connect.Code) {
	if err == nil {
		return 0, 0
	}
	if ce, ok := err.(*connect.Error); ok { //nolint:errorlint // what a client returns
		for _, d := range ce.Details() {
			if v, err := d.Value(); err == nil {
				if e, ok := v.(*letterativ1.SpaceError); ok {
					return e.GetKind(), ce.Code()
				}
			}
		}
	}
	return 0, connect.CodeOf(err)
}

// Nothing connects here (internal/space tests that): this is what the pages
// are told, and that they hear of it.
func TestSpaces(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewSpaceServiceClient(h, c.URL+rpcapi.Prefix)
	agent := uuid.NewString()
	if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{
		AgentId: agent, Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en", TimeZone: "UTC",
	})); err != nil {
		t.Fatal(err)
	}
	watched := c.watch(t, h)
	if !watched.Receive() {
		t.Fatal(watched.Err())
	}
	last := watched.Msg().GetSpaces()
	heard := func(what string) {
		t.Helper()
		if !watched.Receive() || watched.Msg().GetSpaces() == last {
			t.Fatalf("%s: %v, %v", what, watched.Msg(), watched.Err())
		}
		last = watched.Msg().GetSpaces()
	}
	expect := func(what string, err error, kind letterativ1.SpaceError_Kind, code connect.Code) {
		t.Helper()
		if gotKind, gotCode := why(err); gotKind != kind || gotCode != code {
			t.Errorf("%s: %v %v, want %v %v", what, gotKind, gotCode, kind, code)
		}
	}

	good := &letterativ1.SpacePlace{Name: "Study", Host: "study.example", Port: 22, User: "guest"}
	create := func(p *letterativ1.SpacePlace) error {
		_, err := api.CreateSpace(ctx, connect.NewRequest(&letterativ1.CreateSpaceRequest{Place: p}))
		return err
	}
	expect("nothing entered", create(nil), letterativ1.SpaceError_KIND_NAME, connect.CodeInvalidArgument)
	expect("a port", create(&letterativ1.SpacePlace{Name: "x", Host: "h", Port: 70_000, User: "u"}), letterativ1.SpaceError_KIND_PORT, connect.CodeInvalidArgument)
	res, err := api.CreateSpace(ctx, connect.NewRequest(&letterativ1.CreateSpaceRequest{Place: good}))
	if err != nil {
		t.Fatal(err)
	}
	id := res.Msg.GetSpaceId()
	heard("added")
	expect("a name twice", create(good), letterativ1.SpaceError_KIND_NAME_TAKEN, connect.CodeAlreadyExists)

	grant := func(agent string, mode letterativ1.GrantMode) error {
		_, err := api.GrantSpace(ctx, connect.NewRequest(&letterativ1.GrantSpaceRequest{SpaceId: id, AgentId: agent, Mode: mode, Note: "Yours."}))
		return err
	}
	expect("no mode", grant(agent, 0), 0, connect.CodeInvalidArgument)
	expect("no id", grant("x", letterativ1.GrantMode_GRANT_MODE_EXCLUSIVE), 0, connect.CodeInvalidArgument)
	expect("no agent", grant(uuid.NewString(), letterativ1.GrantMode_GRANT_MODE_EXCLUSIVE), letterativ1.SpaceError_KIND_NO_AGENT, connect.CodeNotFound)
	if err := grant(agent, letterativ1.GrantMode_GRANT_MODE_EXCLUSIVE); err != nil {
		t.Fatal(err)
	}
	heard("given")
	expect("given twice", grant(agent, letterativ1.GrantMode_GRANT_MODE_AUTHORIZED), letterativ1.SpaceError_KIND_GRANTED_ALREADY, connect.CodeFailedPrecondition)

	list := func() []*letterativ1.Space {
		t.Helper()
		res, err := api.ListSpaces(ctx, connect.NewRequest(&letterativ1.ListSpacesRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetSpaces()
	}
	all := list()
	if len(all) != 1 || all[0].GetId() != id || all[0].GetPlace().GetHost() != "study.example" || !all[0].GetEnabled() ||
		all[0].GetState() != letterativ1.SpaceState_SPACE_STATE_CONNECTING || all[0].GetPublicKey() == "" || all[0].RetryAt != nil || all[0].ConnectedAt != nil {
		t.Errorf("listed %v", all)
	}
	if g := all[0].GetGrants(); len(g) != 1 || g[0].GetAgentId() != agent || g[0].GetMode() != letterativ1.GrantMode_GRANT_MODE_EXCLUSIVE || !g[0].GetMain() || g[0].GetNote() != "Yours." {
		t.Errorf("given to %v", g)
	}

	key, err := api.RenewSpaceKey(ctx, connect.NewRequest(&letterativ1.RenewSpaceKeyRequest{SpaceId: id}))
	if err != nil || key.Msg.GetPublicKey() == all[0].GetPublicKey() {
		t.Errorf("a new key: %v, %v", key, err)
	}
	heard("a new key")
	if _, err = api.ChangeGrant(ctx, connect.NewRequest(&letterativ1.ChangeGrantRequest{SpaceId: id, AgentId: agent, Mode: letterativ1.GrantMode_GRANT_MODE_AUTHORIZED})); err != nil {
		t.Error(err)
	}
	heard("lent")
	_, err = api.SetMainSpace(ctx, connect.NewRequest(&letterativ1.SetMainSpaceRequest{SpaceId: id, AgentId: agent}))
	expect("a lent one as the main one", err, letterativ1.SpaceError_KIND_NOT_EXCLUSIVE, connect.CodeFailedPrecondition)
	_, err = api.ConfirmHostKey(ctx, connect.NewRequest(&letterativ1.ConfirmHostKeyRequest{SpaceId: id, Fingerprint: "SHA256:x"}))
	expect("a key nobody showed", err, letterativ1.SpaceError_KIND_FINGERPRINT, connect.CodeFailedPrecondition)
	if _, err := api.SetSpaceEnabled(ctx, connect.NewRequest(&letterativ1.SetSpaceEnabledRequest{SpaceId: id})); err != nil {
		t.Error(err)
	}
	heard("switched off")
	good.Name = "Attic"
	if _, err := api.UpdateSpace(ctx, connect.NewRequest(&letterativ1.UpdateSpaceRequest{SpaceId: id, Place: good})); err != nil {
		t.Error(err)
	}
	heard("another name")
	if all = list(); all[0].GetState() != letterativ1.SpaceState_SPACE_STATE_DISABLED || all[0].GetPlace().GetName() != "Attic" || all[0].GetGrants()[0].GetMain() {
		t.Errorf("listed %v", all)
	}
	if _, err := api.RevokeSpace(ctx, connect.NewRequest(&letterativ1.RevokeSpaceRequest{SpaceId: id, AgentId: agent})); err != nil {
		t.Error(err)
	}
	heard("taken back")
	_, err = api.RevokeSpace(ctx, connect.NewRequest(&letterativ1.RevokeSpaceRequest{SpaceId: id, AgentId: agent}))
	expect("taken back twice", err, letterativ1.SpaceError_KIND_NOT_GRANTED, connect.CodeFailedPrecondition)
	if res, err := api.DeleteSpace(ctx, connect.NewRequest(&letterativ1.DeleteSpaceRequest{SpaceId: id})); err != nil || res.Msg.GetCleaned() {
		t.Errorf("deleted: %v, %v", res, err)
	}
	heard("deleted")
	_, err = api.RetrySpace(ctx, connect.NewRequest(&letterativ1.RetrySpaceRequest{SpaceId: id}))
	expect("one that is gone", err, 0, connect.CodeNotFound)
	if all = list(); len(all) != 0 {
		t.Errorf("left %v", all)
	}
}
