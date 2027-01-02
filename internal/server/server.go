// Package server is the HTTP front: the Connect API, a health check, and the
// Web UI's static files under a strict content security policy.
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"time"
)

// policy forbids inline scripts and any foreign origin. <style> elements
// apply only with the page's nonce: Base UI inserts some, and the front end
// hands it the nonce from the csp-nonce meta. Style attributes are allowed,
// since the design system draws light and portraits with them; they cannot
// load anything the other directives forbid.
func policy(nonce string) string {
	return "default-src 'self'; script-src 'self'; style-src 'self' 'nonce-" + nonce + "'; style-src-attr 'unsafe-inline'; " +
		"img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; frame-src 'self'; object-src 'none'; " +
		"base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
}

// TerminalPath is where the pages are that show one terminal. Such a page is a document
// of its own, since what draws a terminal is a WebAssembly program, which no other page
// may run, and it stands within the pages of Letterati, which nothing else may frame.
// What a coding agent made and the user runs (RunPath) has an origin of its own, so that
// it is no such page and cannot reach into this one.
const TerminalPath = "/terminal/"

func terminalPolicy(nonce string) string {
	p := strings.Replace(policy(nonce), "script-src 'self'", "script-src 'self' 'wasm-unsafe-eval'", 1)
	return strings.Replace(p, "frame-ancestors 'none'", "frame-ancestors 'self'", 1)
}

// Handler assembles the routes: those given, by pattern, the health check and
// the Web UI. health reports whether the core can serve.
func Handler(routes map[string]http.Handler, assets fs.FS, health func(context.Context) error) http.Handler {
	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.Handle(pattern, h)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if err := health(r.Context()); err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET "+RunPath, serveRun)
	pages := spa{fs: assets}
	mux.HandleFunc("GET "+TerminalPath, func(w http.ResponseWriter, r *http.Request) { pages.servePage(w, r, "terminal.html", terminalPolicy) })
	mux.Handle("/", pages)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		mux.ServeHTTP(w, r)
	})
}

// spa serves the built files and falls back to index.html for the addresses
// the client routes itself. Hashed files under assets/ are cached for good;
// everything else is revalidated.
type spa struct{ fs fs.FS }

func (s spa) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if info, err := fs.Stat(s.fs, name); err == nil && !info.IsDir() && name != "index.html" && name != "terminal.html" {
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if strings.HasSuffix(name, ".js") {
			// A worker goes by the policy of its own file and not by the page's. It
			// may load more of the scripts here, and reach nothing else.
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; frame-ancestors 'none'")
		}
		if name == "sw.js" {
			// It is one file, shows notifications with a picture of its own, and asks for
			// what the pages load in their place.
			w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		}
		http.ServeFileFS(w, r, s.fs, name) //nolint:gosec // name is cleaned, and an embedded fs.FS has nothing outside it
		return
	}
	// A page left open asks for an older build's file: answering with HTML
	// would be a confusing failure.
	if strings.HasPrefix(name, "assets/") {
		http.NotFound(w, r)
		return
	}
	s.servePage(w, r, "index.html", policy)
}

// servePage serves one of the pages with a fresh nonce, in the header and in a
// csp-nonce meta. The body differs every time, so it is never stored.
func (s spa) servePage(w http.ResponseWriter, r *http.Request, name string, policy func(nonce string) string) {
	page, err := fs.ReadFile(s.fs, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	nonce := rand.Text()
	page = bytes.Replace(page, []byte("</head>"), []byte(`<meta name="csp-nonce" content="`+nonce+`" /></head>`), 1)
	h := w.Header()
	h.Set("Content-Security-Policy", policy(nonce))
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(page) //nolint:gosec // a page of the embedded build, and a random nonce
}

// Run serves until ctx ends, then shuts down. Request contexts derive from a
// base context that is cancelled first, so open streams end instead of
// holding the shutdown up.
func Run(ctx context.Context, addr string, h http.Handler, log *slog.Logger) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return base },
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("listening", "addr", ln.Addr().String())

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	cancelBase()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
