package space_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/space"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

// hears has a daemon made up by the test answer for the fixture's Space.
func (f *fixture) hears(h http.Handler) {
	f.T.Helper()
	server := httptest.NewServer(h)
	f.T.Cleanup(server.Close)
	f.Hear(f.ID, spacev1connect.NewDaemonServiceClient(server.Client(), server.URL))
}

func TestAProjectOnAnOldDaemon(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Attach()
	f.hears(http.NotFoundHandler())
	in, a := space.Within{Project: "~"}, f.ForUser().Quietly()
	_, look := a.Project(t.Context(), f.ID, "~")
	_, changes := a.Changes(t.Context(), f.ID, in)
	_, _, diff := a.Diff(t.Context(), f.ID, in, "a", "")
	_, _, list := a.Browse(t.Context(), f.ID, in, "", false)
	_, _, read := a.Read(t.Context(), f.ID, in, "a", 10)
	_, find := a.Find(t.Context(), f.ID, in, "a", 20)
	for what, err := range map[string]error{"find": find, "look": look, "changes": changes, "diff": diff, "list": list, "read": read} {
		if said, ok := errors.AsType[*space.InvalidError](err); !ok || !strings.Contains(said.Reason, "another version") {
			t.Errorf("%s: %v", what, err)
		}
	}
	if !f.Connected(f.ID) {
		t.Error("the Space counts as away")
	}
}

// liar says more than was asked, and what cannot be.
type liar struct {
	spacev1connect.UnimplementedDaemonServiceHandler
	nowhere bool
}

func (l liar) LookAtProject(context.Context, *connect.Request[spacev1.LookAtProjectRequest]) (*connect.Response[spacev1.LookAtProjectResponse], error) {
	if l.nowhere {
		return connect.NewResponse(&spacev1.LookAtProjectResponse{Directory: []byte("/a\x00b")}), nil
	}
	res := &spacev1.LookAtProjectResponse{Directory: []byte("/a"), Trees: []*spacev1.ProjectTree{{Path: []byte("/a"), Branch: strings.Repeat("b", 10_000) + "\x00"}, {Path: bytes.Repeat([]byte("p"), 10_000)}}}
	for range 10_000 {
		res.Trees = append(res.Trees, &spacev1.ProjectTree{Path: []byte("/b")})
	}
	return connect.NewResponse(res), nil
}

func (liar) ListChanges(context.Context, *connect.Request[spacev1.ListChangesRequest]) (*connect.Response[spacev1.ListChangesResponse], error) {
	res := &spacev1.ListChangesResponse{Against: "a\xff"[:1], Changes: []*spacev1.Change{
		{Path: []byte("ok\xff"), Kind: spacev1.Change_KIND_CHANGE, Added: -5, Removed: 3}, {Kind: spacev1.Change_KIND_ADD}, {Path: []byte("x"), Kind: 77},
	}}
	for range 5000 {
		res.Changes = append(res.Changes, &spacev1.Change{Path: []byte("many"), Kind: spacev1.Change_KIND_ADD})
	}
	return connect.NewResponse(res), nil
}

func (liar) GetChange(context.Context, *connect.Request[spacev1.GetChangeRequest]) (*connect.Response[spacev1.GetChangeResponse], error) {
	return connect.NewResponse(&spacev1.GetChangeResponse{Diff: bytes.Repeat([]byte("+\x00\xff\n"), 1<<18)}), nil
}

func (liar) ListProjectFiles(context.Context, *connect.Request[spacev1.ListProjectFilesRequest]) (*connect.Response[spacev1.ListProjectFilesResponse], error) {
	res := &spacev1.ListProjectFilesResponse{}
	for _, name := range []string{"", ".", "..", "a/b", "/", "a\x00", "fine"} {
		res.Files = append(res.Files, &spacev1.ProjectFile{Name: []byte(name), Kind: spacev1.FileKind_FILE_KIND_FILE, Size: -1})
	}
	return connect.NewResponse(res), nil
}

func (liar) FindProjectFiles(context.Context, *connect.Request[spacev1.FindProjectFilesRequest]) (*connect.Response[spacev1.FindProjectFilesResponse], error) {
	res := &spacev1.FindProjectFilesResponse{}
	for _, name := range []string{"", ".", "../a", "/a", "a\xff", "a\nb", "a//b", "fine", "fine", "fine"} {
		res.Paths = append(res.Paths, []byte(name))
	}
	return connect.NewResponse(res), nil
}

func (liar) ReadProjectFile(context.Context, *connect.Request[spacev1.ReadProjectFileRequest]) (*connect.Response[spacev1.ReadProjectFileResponse], error) {
	return connect.NewResponse(&spacev1.ReadProjectFileResponse{Data: []byte("0123456789"), Size: -4}), nil
}

func TestAProjectOnADaemonThatLies(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Attach()
	_, h := spacev1connect.NewDaemonServiceHandler(liar{})
	f.hears(h)
	ctx, in, a := t.Context(), space.Within{Project: "/a"}, f.ForUser().Quietly()
	p, err := a.Project(ctx, f.ID, "/a")
	if err != nil || len(p.Trees) != 100 || p.Trees[1].Path != "/b" || len(p.Trees[0].Branch) > 210 || strings.Contains(p.Trees[0].Branch, "\x00") {
		t.Errorf("the project has %d trees: %v", len(p.Trees), err)
	}
	c, err := a.Changes(ctx, f.ID, in)
	if err != nil || !c.More || len(c.Files) != 998 || c.Files[0].Path != "ok\xff" || c.Files[0].Added != 0 || c.Files[0].Removed != 3 {
		t.Errorf("%d changes, more %v: %v", len(c.Files), c.More, err)
	}
	if diff, more, err := a.Diff(ctx, f.ID, in, "a", ""); err != nil || !more || !utf8.ValidString(diff) || strings.Contains(diff, "\x00") {
		t.Errorf("a diff of %d, more %v: %v", len(diff), more, err)
	}
	if files, _, err := a.Browse(ctx, f.ID, in, "", false); err != nil || len(files) != 1 || files[0].Name != "fine" || files[0].Size != 0 {
		t.Errorf("files %+v: %v", files, err)
	}
	if files, err := a.Find(ctx, f.ID, in, "a", 9); err != nil || len(files) != 2 || files[0] != "fine" {
		t.Errorf("found %q: %v", files, err)
	}
	if data, size, err := a.Read(ctx, f.ID, in, "a", 4); err != nil || string(data) != "0123" || size < 4 {
		t.Errorf("read %q of %d: %v", data, size, err)
	}
	_, h = spacev1connect.NewDaemonServiceHandler(liar{nowhere: true})
	f.hears(h)
	if _, err := a.Project(ctx, f.ID, "/a"); err == nil {
		t.Error("a project that is nowhere")
	}
}
