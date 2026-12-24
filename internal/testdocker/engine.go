package testdocker

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// engine passes what the keeper asks on to Docker, so that a test can have it
// break at one step of what the keeper does.
type engine struct {
	mu sync.Mutex
	// left is how many requests still get through; none counts them when it is
	// negative.
	left   int
	broken bool
	// lost is closed when the last of them was done.
	lost chan struct{}
}

func (k *Keeper) listenAsDocker(dir string) {
	e := &engine{left: -1}
	k.engine = e
	k.Docker = filepath.Join(dir, "docker.sock")
	ln, err := (&net.ListenConfig{}).Listen(k.t.Context(), "unix", k.Docker)
	if err != nil {
		k.t.Fatal(err)
	}
	to := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", Socket)
	}}
	proxy := &httputil.ReverseProxy{Transport: to, FlushInterval: -1, Rewrite: func(r *httputil.ProxyRequest) {
		r.Out.URL.Scheme, r.Out.URL.Host = "http", "docker"
	}, ErrorHandler: func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) }}
	srv := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		through, lost := e.next()
		if through {
			proxy.ServeHTTP(w, r)
			return
		}
		if lost != nil {
			// Docker does it, but the answer does not arrive. A stream is not
			// even begun: nobody would end it.
			if !strings.HasSuffix(r.URL.Path, "/start") || !strings.Contains(r.URL.Path, "/exec/") {
				out := r.Clone(context.WithoutCancel(r.Context()))
				out.RequestURI, out.URL.Scheme, out.URL.Host = "", "http", "docker"
				if res, err := to.RoundTrip(out); err == nil {
					_, _ = io.Copy(io.Discard, res.Body)
					_ = res.Body.Close()
				}
			}
			close(lost)
		}
		panic(http.ErrAbortHandler)
	})}
	go func() { _ = srv.Serve(ln) }()
	k.t.Cleanup(func() { _ = srv.Close() })
}

// next says whether a request gets through, and for the first that does not
// what to close once it is done.
func (e *engine) next() (through bool, lost chan struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.broken:
		return false, nil
	case e.left < 0:
		return true, nil
	case e.left > 1:
		e.left--
		return true, nil
	}
	e.broken = true
	return false, e.lost
}

// LoseAt has the keeper cut off in the middle of what it does next, as if it was
// killed there: Docker still does the nth thing it is asked for, but the answer
// is lost, and so is everything after it until Listen. The channel is closed
// when it has come to that.
func (k *Keeper) LoseAt(n int) <-chan struct{} {
	e := k.engine
	e.mu.Lock()
	defer e.mu.Unlock()
	e.left, e.broken, e.lost = n, false, make(chan struct{})
	return e.lost
}

func (e *engine) mend() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.left, e.broken = -1, false
}
