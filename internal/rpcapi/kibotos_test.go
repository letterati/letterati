package rpcapi_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/space/kibotostest"
	"github.com/letterati/letterati/internal/space/spacetest"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// TestKibotosCloud is what the pages are told of it; internal/space tests the rest.
func TestKibotosCloud(t *testing.T) {
	t.Parallel()
	f := spacetest.InCloud(t)
	c := serveWith(t, f.Pool, f.Manager)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewSpaceServiceClient(h, c.URL+rpcapi.Prefix)
	do := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	expect := func(what string, err error, kind letterativ1.SpaceError_Kind, code connect.Code) {
		t.Helper()
		if gotKind, gotCode := why(err); gotKind != kind || gotCode != code {
			t.Errorf("%s: %v %v, want %v %v", what, gotKind, gotCode, kind, code)
		}
	}
	list := func() *letterativ1.ListSpacesResponse {
		t.Helper()
		res, err := api.ListSpaces(ctx, connect.NewRequest(&letterativ1.ListSpacesRequest{}))
		do("list", err)
		return res.Msg
	}
	account := func() *letterativ1.GetKibotosAccountResponse {
		t.Helper()
		res, err := api.GetKibotosAccount(ctx, connect.NewRequest(&letterativ1.GetKibotosAccountRequest{}))
		do("the account", err)
		return res.Msg
	}
	enter := func(key string) error {
		_, err := api.SetKibotosAccount(ctx, connect.NewRequest(&letterativ1.SetKibotosAccountRequest{ApiKey: key}))
		return err
	}
	remove := func() error {
		_, err := api.RemoveKibotosAccount(ctx, connect.NewRequest(&letterativ1.RemoveKibotosAccountRequest{}))
		return err
	}
	first := func(m letterativ1.FirstMachine) error {
		_, err := api.SetFirstMachine(ctx, connect.NewRequest(&letterativ1.SetFirstMachineRequest{FirstMachine: m}))
		return err
	}
	create := func(name string, size *letterativ1.MachineSize) (string, error) {
		res, err := api.CreateKibotosSpace(ctx, connect.NewRequest(&letterativ1.CreateKibotosSpaceRequest{Name: name, Size: size}))
		if err != nil {
			return "", err
		}
		return res.Msg.GetSpaceId(), nil
	}

	do("remove the account", remove())
	if l, a := list(), account(); l.GetKibotos() || a.ConnectedAt != nil || l.GetFirstMachine() != letterativ1.FirstMachine_FIRST_MACHINE_CONTAINER {
		t.Errorf("without an account: %v, %v", l, a)
	}
	_, err := create("Cloud", nil)
	expect("a machine without an account", err, letterativ1.SpaceError_KIND_NO_ACCOUNT, connect.CodeFailedPrecondition)
	expect("the first one likewise", first(letterativ1.FirstMachine_FIRST_MACHINE_KIBOTOS), letterativ1.SpaceError_KIND_NO_ACCOUNT, connect.CodeFailedPrecondition)
	expect("no key", enter(" "), letterativ1.SpaceError_KIND_API_KEY, connect.CodeInvalidArgument)
	expect("one that may not write", enter(f.Cloud.AddKey(spacetest.Organisation, kibotostest.Read)), letterativ1.SpaceError_KIND_API_KEY_WRITE, connect.CodeInvalidArgument)
	expect("one that may not read", enter(f.Cloud.AddKey(spacetest.Organisation, kibotostest.Write)), letterativ1.SpaceError_KIND_API_KEY_READ, connect.CodeInvalidArgument)
	f.Cloud.Leave()
	expect("nobody there", enter(f.Key), letterativ1.SpaceError_KIND_CLOUD_AWAY, connect.CodeUnavailable)
	f.Cloud.Mend()
	do("enter the key", enter(f.Key))
	do("the first machine", first(letterativ1.FirstMachine_FIRST_MACHINE_KIBOTOS))
	expect("no such machine", first(0), 0, connect.CodeInvalidArgument)
	if l := list(); !l.GetKibotos() || l.GetFirstMachine() != letterativ1.FirstMachine_FIRST_MACHINE_KIBOTOS || account().ConnectedAt == nil {
		t.Errorf("with an account: %v", l)
	}
	zones, err := api.ListKibotosZones(ctx, connect.NewRequest(&letterativ1.ListKibotosZonesRequest{}))
	do("the zones", err)
	if z := zones.Msg.GetZones(); len(z) < 2 || z[0].GetId() == "" || z[0].GetName() == "" {
		t.Errorf("the zones are %v", z)
	}

	_, err = create("Cloud", &letterativ1.MachineSize{Cpus: 1000})
	expect("a size", err, letterativ1.SpaceError_KIND_SIZE, connect.CodeInvalidArgument)
	id, err := create("Cloud", nil)
	do("make one", err)
	_, err = create("cloud", nil)
	expect("a name twice", err, letterativ1.SpaceError_KIND_NAME_TAKEN, connect.CodeAlreadyExists)
	f.ID = uuid.MustParse(id)
	one := func(state letterativ1.SpaceState) *letterativ1.Space {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
			all := list().GetSpaces()
			if len(all) != 1 {
				t.Fatalf("there are %v", all)
			}
			if all[0].GetState() == state {
				return all[0]
			} else if time.Now().After(deadline) {
				t.Fatalf("it is %v, and not %v", all[0], state)
			}
		}
	}
	m := one(letterativ1.SpaceState_SPACE_STATE_CONNECTED)
	if k := m.GetKibotos(); k.GetWorkspaceId() == "" || k.GetZone() == "" || k.GetSize().GetCpus() != 2 || k.GetSize().GetMemoryMib() != 4096 || k.GetSize().GetDiskMib() != 20480 || k.GetAlwaysOn() || k.PreparingSince != nil || m.GetContainer() != nil || m.GetPublicKey() != "" {
		t.Errorf("it is %v", m)
	}
	expect("the account in use", remove(), letterativ1.SpaceError_KIND_ACCOUNT_IN_USE, connect.CodeFailedPrecondition)
	_, err = api.ReplaceSpaceMachine(ctx, connect.NewRequest(&letterativ1.ReplaceSpaceMachineRequest{SpaceId: id}))
	expect("another one while it is there", err, letterativ1.SpaceError_KIND_NOT_GONE, connect.CodeFailedPrecondition)

	f.Pass(31 * time.Minute)
	one(letterativ1.SpaceState_SPACE_STATE_STOPPED)
	letGo := f.Cloud.Hold("starting")
	_, err = api.StartSpace(ctx, connect.NewRequest(&letterativ1.StartSpaceRequest{SpaceId: id}))
	do("start it", err)
	one(letterativ1.SpaceState_SPACE_STATE_STARTING)
	letGo()
	one(letterativ1.SpaceState_SPACE_STATE_CONNECTED)
	_, err = api.SetSpaceAlwaysOn(ctx, connect.NewRequest(&letterativ1.SetSpaceAlwaysOnRequest{SpaceId: id, AlwaysOn: true}))
	do("have it run always", err)
	if !one(letterativ1.SpaceState_SPACE_STATE_CONNECTED).GetKibotos().GetAlwaysOn() {
		t.Error("the pages do not hear that it runs always")
	}

	do("lose it", f.Cloud.Lose(ctx, m.GetKibotos().GetWorkspaceId()))
	if _, err = api.RetrySpace(ctx, connect.NewRequest(&letterativ1.RetrySpaceRequest{SpaceId: id})); err != nil {
		t.Error(err)
	}
	if p := one(letterativ1.SpaceState_SPACE_STATE_FAILED).GetProblem(); p.GetKind() != letterativ1.ConnectionProblem_KIND_GONE {
		t.Errorf("the problem is %v", p)
	}
	_, err = api.ReplaceSpaceMachine(ctx, connect.NewRequest(&letterativ1.ReplaceSpaceMachineRequest{SpaceId: id}))
	do("have another made", err)
	if other := one(letterativ1.SpaceState_SPACE_STATE_CONNECTED); other.GetKibotos().GetWorkspaceId() == m.GetKibotos().GetWorkspaceId() {
		t.Error("it is the same machine")
	}
	_, err = api.DeleteSpace(ctx, connect.NewRequest(&letterativ1.DeleteSpaceRequest{SpaceId: id}))
	do("delete it", err)
	for deadline := time.Now().Add(time.Minute); account().GetLeaving() != 0; time.Sleep(20 * time.Millisecond) {
		f.Moving.Advance(time.Second)
		if time.Now().After(deadline) {
			t.Fatal("it is still to be deleted")
		}
	}
	do("remove the account in the end", remove())
	if len(f.Cloud.All()) != 0 {
		t.Error("the machine is still there")
	}
}
