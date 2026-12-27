package daemon_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/letterati/letterati/internal/space/daemon"
)

// held is a port that nothing listens at, and that no other test nor a program one
// starts can have meanwhile: a socket is bound to it on both addresses of the
// loopback. unless is the one left out.
func held(t *testing.T, unless string) int {
	t.Helper()
	bind := func(family int, to syscall.Sockaddr) (int, error) {
		syscall.ForkLock.RLock()
		fd, err := syscall.Socket(family, syscall.SOCK_STREAM, 0)
		if err == nil {
			syscall.CloseOnExec(fd)
		}
		syscall.ForkLock.RUnlock()
		if err != nil {
			return -1, err
		}
		if err := syscall.Bind(fd, to); err != nil {
			_ = syscall.Close(fd)
			return -1, err
		}
		return fd, nil
	}
	four, six := [4]byte{127, 0, 0, 1}, [16]byte{15: 1}
	for range 100 {
		fd, err := bind(syscall.AF_INET, &syscall.SockaddrInet4{Addr: four})
		if err != nil {
			t.Fatal(err)
		}
		at, err := syscall.Getsockname(fd)
		if err != nil {
			t.Fatal(err)
		}
		port := at.(*syscall.SockaddrInet4).Port
		other, err := bind(syscall.AF_INET6, &syscall.SockaddrInet6{Addr: six, Port: port})
		if errors.Is(err, syscall.EADDRINUSE) {
			_ = syscall.Close(fd)
			continue
		}
		for address, fd := range map[string]int{"127.0.0.1": fd, "::1": other} {
			switch {
			case fd < 0: // this computer has no such address
			case address == unless:
				_ = syscall.Close(fd)
			default:
				t.Cleanup(func() { _ = syscall.Close(fd) })
			}
		}
		return port
	}
	t.Fatal("no port is free on both addresses")
	return 0
}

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
	for _, address := range []string{"127.0.0.1", "::1"} {
		port := held(t, address)
		ln, err := net.Listen("tcp", net.JoinHostPort(address, strconv.Itoa(port)))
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
		if what, body, status := ask(daemon.Forward{Port: port}.String()); what != "" || body != address || status != http.StatusOK {
			t.Errorf("%s: %q %q %d", address, what, body, status)
		}
		if what, _, _ := ask(daemon.Forward{Port: port, Check: true}.String()); what != daemon.ForwardThere {
			t.Errorf("%s: %q", address, what)
		}
	}
	if what, _, _ := ask(daemon.Forward{Port: held(t, "")}.String()); what != daemon.ForwardSilent {
		t.Errorf("where nothing listens: %q", what)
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
