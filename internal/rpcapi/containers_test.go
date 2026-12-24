package rpcapi_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// TestContainers is what the pages are told of them; internal/space tests the
// rest.
func TestContainers(t *testing.T) {
	t.Parallel()
	f := spacetest.WithKeeper(t)
	c := serveWith(t, f.Pool, f.Manager)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewSpaceServiceClient(h, c.URL+rpcapi.Prefix)
	list := func() *letterativ1.ListSpacesResponse {
		t.Helper()
		res, err := api.ListSpaces(ctx, connect.NewRequest(&letterativ1.ListSpacesRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	for deadline := time.Now().Add(30 * time.Second); !list().GetContainers(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the pages are not told that there can be containers")
		}
	}

	agent := uuid.New()
	if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{
		AgentId: agent.String(), Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en", TimeZone: "UTC", Machine: true,
	})); err != nil {
		t.Fatal(err)
	}
	all := list().GetSpaces()
	if len(all) != 1 || all[0].GetPlace().GetName() != "Ferney" || all[0].GetContainer() == nil || all[0].GetPublicKey() != "" || all[0].GetPlace().GetHost() != "" || len(all[0].GetGrants()) != 1 {
		t.Fatalf("with the letter came %v", all)
	}
	first := uuid.MustParse(all[0].GetId())
	f.Keeper.Mine(first)

	if _, err := api.CreateContainer(ctx, connect.NewRequest(&letterativ1.CreateContainerRequest{Name: "ferney"})); err == nil {
		t.Error("a name twice")
	} else if kind, code := why(err); kind != letterativ1.SpaceError_KIND_NAME_TAKEN || code != connect.CodeAlreadyExists {
		t.Errorf("a name twice: %v %v", kind, code)
	}
	res, err := api.CreateContainer(ctx, connect.NewRequest(&letterativ1.CreateContainerRequest{Name: "Atelier"}))
	if err != nil {
		t.Fatal(err)
	}
	second := uuid.MustParse(res.Msg.GetSpaceId())
	f.Keeper.Mine(second)
	f.AwaitSpace(first, space.StateConnected)
	f.AwaitSpace(second, space.StateConnected)
	if all = list().GetSpaces(); all[1].GetContainer().GetName() != f.Keeper.Machine(second) || all[1].GetContainer().PreparingSince != nil || all[1].GetMachine().GetUser() != "agent" {
		t.Errorf("once it is there: %v", all[1])
	}

	_, err = api.ConfirmHostKey(ctx, connect.NewRequest(&letterativ1.ConfirmHostKeyRequest{SpaceId: second.String()}))
	if _, code := why(err); code != connect.CodeFailedPrecondition {
		t.Errorf("confirm a host key: %v", err)
	}
	if _, err := api.RebuildSpace(ctx, connect.NewRequest(&letterativ1.RebuildSpaceRequest{SpaceId: second.String()})); err != nil {
		t.Error(err)
	}
	f.AwaitSpace(second, space.StateConnected)
	if res, err := api.DeleteSpace(ctx, connect.NewRequest(&letterativ1.DeleteSpaceRequest{SpaceId: second.String()})); err != nil || !res.Msg.GetCleaned() {
		t.Errorf("deleted: %v, %v", res, err)
	}
}

// TestWithoutContainers: the pages do not learn that there could be any.
func TestWithoutContainers(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	api := letterativ1connect.NewSpaceServiceClient(h, c.URL+rpcapi.Prefix)
	if res, err := api.ListSpaces(t.Context(), connect.NewRequest(&letterativ1.ListSpacesRequest{})); err != nil || res.Msg.GetContainers() {
		t.Errorf("%v, %v", res, err)
	}
	_, err := api.CreateContainer(t.Context(), connect.NewRequest(&letterativ1.CreateContainerRequest{Name: "Atelier"}))
	if _, code := why(err); code != connect.CodeFailedPrecondition {
		t.Errorf("one without a keeper: %v", err)
	}
}
