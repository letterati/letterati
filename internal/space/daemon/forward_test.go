package daemon_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/letterati/letterati/internal/space/daemon"
)

// TestForward: a request with the header goes where that says, and the daemon's own
// calls are as they were.
func TestForward(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, st := s.start(0)
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", st.Socket)
	}}
	t.Cleanup(tr.CloseIdleConnections)
	ask := func(to string) (what, body string, status int) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://space/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(daemon.ForwardHeader, to)
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.Header.Get(daemon.ForwardHeader), string(b), res.StatusCode
	}
	if err := os.WriteFile(filepath.Join(s.home, "page.html"), []byte("page"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Many a server listens at only one of the two addresses of the loopback.
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		ln, err := net.Listen("tcp", address)
		if err != nil {
			t.Logf("this computer has no %s: %v", address, err)
			continue
		}
		srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(daemon.ForwardHeader, daemon.ForwardListing)
			_, _ = io.WriteString(w, address)
		})}}
		srv.Start()
		t.Cleanup(srv.Close)
		port := ln.Addr().(*net.TCPAddr).Port
		if what, body, status := ask(daemon.Forward{Port: port}.String()); what != "" || body != address || status != http.StatusOK {
			t.Errorf("%s: %q %q %d", address, what, body, status)
		}
		if what, _, _ := ask(daemon.Forward{Port: port, Check: true}.String()); what != daemon.ForwardThere {
			t.Errorf("%s: %q", address, what)
		}
		srv.Close()
		if what, _, _ := ask(daemon.Forward{Port: port}.String()); what != daemon.ForwardSilent {
			t.Errorf("%s once nothing listens: %q", address, what)
		}
	}
	page := filepath.Join(s.home, "page.html")
	if what, body, _ := ask(daemon.Forward{Path: page}.String()); what != daemon.ForwardFile || body != "page" {
		t.Errorf("a file: %q %q", what, body)
	}
	for _, bad := range []string{"x", "port=0", "port=" + strconv.Itoa(1<<16), "path=page.html", "%zz"} {
		if what, _, status := ask(bad); what != "" || status != http.StatusBadRequest {
			t.Errorf("%s: %q %d", bad, what, status)
		}
	}
	if id := spaceID(t, c); id == "" {
		t.Error("the daemon does not answer")
	}
}
