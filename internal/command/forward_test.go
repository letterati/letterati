package command_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/forward"
	"github.com/letterati/letterati/internal/space"
)

// TestForward: an agent opens, lists and closes its links by the command, and hears
// why when that does not work.
func TestForward(t *testing.T) {
	b := newBench(t)
	ada, eve := b.somebody("Ada", "ada"), b.somebody("Eve", "eve")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	b.Give(b.ID, eve.ID, space.Authorized)
	links := func(url string) *forward.Service {
		s, err := forward.New(forward.Options{Pool: b.Pool, Clock: clock.Real{}, Log: slog.New(slog.DiscardHandler), Bell: b.Bell, Spaces: b.Manager, URL: url, PublicURL: "https://letterati.example"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	_, there := b.room(false, ada, eve)
	b.commands.Handle("forward", command.Forward(links("")))
	if c := b.runs(ada, there[0], "letterati forward open 3000"); c.ExitCode != 1 || !strings.Contains(c.Output, "server.forward_url") {
		t.Errorf("without a domain: %+v", c)
	}
	ready := links("https://links.example")
	b.commands.Handle("forward", command.Forward(ready))
	for _, step := range []struct {
		line string
		code int32
		want string
	}{
		{"letterati forward open 3000", 0, "https://p3000.links.example/"},
		{"mkdir -p site && cd site && echo hi > 'My page.html' && letterati forward serve 'My page.html'", 0, "https://my-page.links.example/"},
		{"letterati forward serve site --name notes", 0, "https://notes.links.example/"},
		{"letterati forward serve nowhere", 1, "there is no " + b.Machine.Home + "/nowhere in this Space"},
		{"mkdir 页 && letterati forward serve 页", 1, "Give it one with --name"},
		{"letterati forward open 3000 --name A_b", 1, "“A_b” cannot be a name"},
		{"letterati forward open 70000", 1, "from 1 to 65535"},
		{"letterati forward open 4000 --name p3000", 1, "has that name already"},
		{"letterati --agent eve forward open 4000 --name p3000", 1, "has that name already"},
		{"letterati --agent eve forward close p3000", 1, "you have no port forward “p3000” in this Space"},
		{"letterati --agent eve forward list", 0, "You have no port forwards in this Space."},
		{"letterati forward list", 0, "3 port forwards in this Space:\n- p3000: port 3000, only the user can open it"},
		{"letterati forward close p3000", 0, "Closed p3000 (port 3000)"},
		{"letterati forward close p3000", 1, "Not closed"},
	} {
		c := b.runs(ada, there[0], step.line)
		if int32(c.ExitCode) != step.code || !strings.Contains(c.Output, step.want) { //nolint:gosec // an exit code
			t.Errorf("%s: %d %q", step.line, c.ExitCode, c.Output)
		}
	}
	all, err := ready.List(t.Context(), ada.ID)
	if err != nil || len(all) != 2 {
		t.Fatal(all, err)
	}
	if err := ready.SetPublic(t.Context(), all[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if c := b.runs(ada, there[0], "letterati forward list"); !strings.Contains(c.Output, "public: anybody can open it, https://my-page") || !strings.Contains(c.Output, "only the user can open it, https://notes") {
		t.Errorf("it lists %q", c.Output)
	}
	// Eve can say here that she is Ada, and learns nothing of a Space she does not have.
	attic, _ := b.AttachAnother("Attic")
	b.Give(attic.ID, ada.ID, space.Exclusive)
	if _, err := ready.Open(t.Context(), ada.ID, attic.ID, space.ForwardTo{Port: 5000}, "secret"); err != nil {
		t.Fatal(err)
	}
	if c := b.runs(eve, there[1], "letterati --agent ada forward list; letterati --agent ada forward close secret"); strings.Contains(c.Output, "5000") || !strings.Contains(c.Output, "Not closed") {
		t.Errorf("from another Space: %q", c.Output)
	}
}
