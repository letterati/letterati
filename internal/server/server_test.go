package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/letterati/letterati/internal/server"
)

func get(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, path, nil))
	return w
}

func handler(health error) http.Handler {
	return server.Handler(http.NotFoundHandler(), "/rpc", fstest.MapFS{
		"index.html":       {Data: []byte("<html><head></head><body>app</body></html>")},
		"favicon.svg":      {Data: []byte("<svg/>")},
		"assets/a-1234.js": {Data: []byte("1")},
	}, func(context.Context) error { return health })
}

func TestPagesCarryTheirNonce(t *testing.T) {
	h := handler(nil)
	seen := map[string]bool{}
	for _, path := range []string{"/", "/settings", "/index.html"} {
		w := get(t, h, http.MethodGet, path)
		_, rest, ok := strings.Cut(w.Body.String(), `name="csp-nonce" content="`)
		nonce, _, _ := strings.Cut(rest, `"`)
		if w.Code != http.StatusOK || !ok || nonce == "" {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "'nonce-"+nonce+"'") {
			t.Errorf("%s: the policy does not name the page's nonce", path)
		}
		if seen[nonce] {
			t.Errorf("%s: nonce used twice", path)
		}
		seen[nonce] = true
	}
}

func TestFiles(t *testing.T) {
	h := handler(nil)
	for path, want := range map[string]struct {
		code  int
		cache string
	}{
		"/assets/a-1234.js": {http.StatusOK, "public, max-age=31536000, immutable"},
		"/assets/gone.js":   {http.StatusNotFound, ""},
		"/favicon.svg":      {http.StatusOK, "no-cache"},
	} {
		if w := get(t, h, http.MethodGet, path); w.Code != want.code || w.Header().Get("Cache-Control") != want.cache {
			t.Errorf("%s: %d %q, want %+v", path, w.Code, w.Header().Get("Cache-Control"), want)
		}
	}
	if w := get(t, h, http.MethodPost, "/"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d", w.Code)
	}
}

func TestHealth(t *testing.T) {
	if w := get(t, handler(nil), http.MethodGet, "/healthz"); w.Code != http.StatusOK {
		t.Errorf("healthy: %d", w.Code)
	}
	if w := get(t, handler(errors.New("down")), http.MethodGet, "/healthz"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("unhealthy: %d", w.Code)
	}
}
