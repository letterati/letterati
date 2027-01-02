package daemon_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

// seen follows a terminal from an offset until what it shows has want in it, and says
// where the output ends then.
func seen(t *testing.T, c spacev1connect.DaemonServiceClient, stream string, count, offset int64, want string) (string, int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s, err := c.FollowTerminal(ctx, connect.NewRequest(&spacev1.FollowTerminalRequest{Id: "a", Page: "page", Stream: stream, Count: count, Offset: offset}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var out strings.Builder
	for s.Receive() {
		if o := s.Msg().GetOutput(); o != nil {
			out.Write(o.GetData())
			offset = o.GetEnd()
		}
		if strings.Contains(out.String(), want) {
			return out.String(), offset
		}
	}
	t.Fatalf("%q does not come after %q: %v", want, out.String(), s.Err())
	return "", 0
}

// What is typed once is done once, however often it is sent, and a terminal goes on
// under another daemon. Once ended, nothing of it runs and nothing starts there.
func TestTerminal(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	open := func() (*spacev1.OpenTerminalResponse, error) {
		res, err := c.OpenTerminal(t.Context(), connect.NewRequest(&spacev1.OpenTerminalRequest{Id: "a", Columns: 80, Rows: 24}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	if res, err := open(); err != nil || !res.GetStarted() || string(res.GetTerminal().GetDirectory()) != s.home {
		t.Fatalf("opened %v, %v", res, err)
	}
	write := func(stream string, number int64, line string) error {
		_, err := c.WriteTerminal(t.Context(), connect.NewRequest(&spacev1.WriteTerminalRequest{Id: "a", Page: "page", Stream: stream, Number: number, Data: []byte(line)}))
		return err
	}
	seen(t, c, "one", 1, 0, "")
	// The answer to the first is lost on the way.
	for range 2 {
		if err := write("one", 1, "echo x >> typed; sleep 1000 & echo $! > sleeps; wc -l < typed | sed s/^/lines=/\r"); err != nil {
			t.Fatal(err)
		}
	}
	_, at := seen(t, c, "two", 2, 0, "lines=1")
	if err := write("one", 2, "echo late\r"); connect.CodeOf(err) != connect.CodeAborted {
		t.Errorf("a connection that was replaced types: %v", err)
	}

	c, _ = s.start(1)
	if res, err := open(); err != nil || res.GetStarted() {
		t.Fatalf("another daemon opens it anew: %v, %v", res, err)
	}
	seen(t, c, "three", 3, at, "")
	if err := write("three", 1, "wc -l < typed | sed s/^/still=/\r"); err != nil {
		t.Fatal(err)
	}
	if out, _ := seen(t, c, "four", 4, at, "still=1"); strings.Contains(out, "lines=1") {
		t.Errorf("what the page has comes again: %q", out)
	}
	if err := write("four", 1, "mkdir deeper; cd deeper; echo in=$((40 + 2))\r"); err != nil {
		t.Fatal(err)
	}
	seen(t, c, "five", 5, at, "in=42")
	if all, err := c.ListTerminals(t.Context(), connect.NewRequest(&spacev1.ListTerminalsRequest{})); err != nil || len(all.Msg.GetTerminals()) != 1 || string(all.Msg.GetTerminals()[0].GetNow()) != filepath.Join(s.home, "deeper") {
		t.Errorf("its shell is said to be at %v, %v", all, err)
	}
	b, err := os.ReadFile(filepath.Join(s.home, "sleeps"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || !runs(pid) {
		t.Fatalf("nothing runs in it: %d, %v", pid, err)
	}

	if _, err := c.EndTerminals(t.Context(), connect.NewRequest(&spacev1.EndTerminalsRequest{Ids: []string{"a"}})); err != nil {
		t.Fatal(err)
	}
	if runs(pid) {
		t.Error("what was started in it still runs")
	}
	if _, err := open(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("it begins again after it was ended: %v", err)
	}
}
