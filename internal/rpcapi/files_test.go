package rpcapi_test

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

// got is the answer to a request.
type got struct {
	StatusCode int
	Header     http.Header
}

// fetch makes a request for or with a file, and returns the answer with all of
// its body, or the code of the error in it.
func (c *core) fetch(t *testing.T, h *http.Client, method, path string, body io.Reader, header map[string]string) (got, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, c.URL+rpcapi.FilesPath+path, body)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := h.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode >= 400 && res.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		_, rest, _ := strings.Cut(string(b), `"code":"`)
		code, _, _ := strings.Cut(rest, `"`)
		return got{res.StatusCode, res.Header}, code
	}
	return got{res.StatusCode, res.Header}, string(b)
}

func (c *core) send(t *testing.T, h *http.Client, name string, what []byte) *letterativ1.File {
	t.Helper()
	res, got := c.fetch(t, h, http.MethodPost, "?name="+name, bytes.NewReader(what), nil)
	f := &letterativ1.File{}
	if err := protojson.Unmarshal([]byte(got), f); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("send %s: %d %s", name, res.StatusCode, got)
	}
	return f
}

// What somebody sent never runs as a page of Letterati's.
func TestAFileIsNoPage(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	for name, what := range map[string]string{
		"a.html": "<!doctype html><script>alert(1)</script>", "a.svg": `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"a.xml": `<?xml version="1.0"?><a/>`, "a.js": "alert(1)", "a.png": "<html>", "a.pdf": "%PDF-1.7", "a.bmp": "BM", "empty": "",
	} {
		f := c.send(t, h, name, []byte(what))
		for _, q := range []string{"", "?small", "?download"} {
			res, got := c.fetch(t, h, http.MethodGet, f.GetId()+q, nil, nil)
			if got != what || res.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment;") ||
				res.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "default-src 'none'; sandbox") {
				t.Errorf("%s%s: %q, %v", name, q, got, res.Header)
			}
		}
	}
}

func TestWhoMayHaveFiles(t *testing.T) {
	c := serve(t)
	p, h := c.page()
	c.login(t, h)
	f := c.send(t, h, "a.txt", []byte("mine"))
	_, nobody := c.page()
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		path := map[string]string{http.MethodGet: f.GetId(), http.MethodPost: "?name=b"}[method]
		if res, code := c.fetch(t, nobody, method, path, nil, nil); code != "unauthenticated" || res.Header.Get("Content-Disposition") != "" {
			t.Errorf("%s without a session: %s", method, code)
		}
		if _, code := c.fetch(t, h, method, path, nil, map[string]string{"Origin": "http://evil.example"}); method == http.MethodPost && code != "permission_denied" {
			t.Errorf("%s from another site: %s", method, code)
		}
	}
	if err := c.auth.Check(t.Context(), p.cookie.Value); err != nil {
		t.Error(err)
	}
	for _, id := range []string{uuid.NewString(), "x", "../files/" + f.GetId() + "x"} {
		if res, _ := c.fetch(t, h, http.MethodGet, id, nil, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", id, res.StatusCode)
		}
	}
	var n int
	if err := c.pool.QueryRow(t.Context(), "SELECT count(*) FROM files").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d files, %v", n, err)
	}
}
