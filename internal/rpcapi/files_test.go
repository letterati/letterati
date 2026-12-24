package rpcapi_test

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/tests3"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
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

func TestAPageSendsAndGetsFiles(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	picture := tests3.PNG(3000, 200)
	cat := c.send(t, h, "%E5%AE%A2%E5%8E%85%20%22a%22.png", picture)
	if cat.GetName() != `客厅 "a".png` || cat.GetType() != "image/png" || cat.GetWidth() != 3000 || cat.GetHeight() != 200 || !cat.GetSmall() || cat.GetSize() != int64(len(picture)) {
		t.Errorf("it is told %v", cat)
	}
	res, got := c.fetch(t, h, http.MethodGet, cat.GetId(), nil, nil)
	if got != string(picture) || res.Header.Get("Content-Type") != "image/png" {
		t.Errorf("%d bytes back, %v", len(got), res.Header)
	}
	if how, with, err := mime.ParseMediaType(res.Header.Get("Content-Disposition")); err != nil || how != "inline" || with["filename"] != cat.GetName() {
		t.Errorf("%s, %v", res.Header.Get("Content-Disposition"), err)
	}
	if res, _ := c.fetch(t, h, http.MethodGet, cat.GetId()+"?download", nil, nil); !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment;") {
		t.Errorf("%v", res.Header)
	}
	if res, got := c.fetch(t, h, http.MethodGet, cat.GetId()+"?small", nil, nil); len(got) == 0 || got == string(picture) || !strings.HasPrefix(res.Header.Get("Content-Type"), "image/") {
		t.Errorf("%d bytes back, %v", len(got), res.Header)
	}

	// A part of it, and nothing when the browser has it.
	if res, got := c.fetch(t, h, http.MethodGet, cat.GetId(), nil, map[string]string{"Range": "bytes=1-3"}); res.StatusCode != http.StatusPartialContent || got != "PNG" {
		t.Errorf("a part: %d %q", res.StatusCode, got)
	}
	if res, _ := c.fetch(t, h, http.MethodGet, cat.GetId(), nil, map[string]string{"Range": "bytes=99999999-"}); res.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("a part there is not: %d", res.StatusCode)
	}
	if res, got := c.fetch(t, h, http.MethodGet, cat.GetId(), nil, map[string]string{"If-None-Match": res.Header.Get("ETag")}); res.StatusCode != http.StatusNotModified || got != "" {
		t.Errorf("once more: %d", res.StatusCode)
	}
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

func TestFilesThatDoNotGo(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	big := make([]byte, 10<<20+1)
	if _, code := c.fetch(t, h, http.MethodPost, "?name=a", bytes.NewReader(big), nil); code != "resource_exhausted" {
		t.Errorf("too big: %s", code)
	}
	if _, code := c.fetch(t, h, http.MethodPost, "?name=a", io.MultiReader(bytes.NewReader(big)), nil); code != "resource_exhausted" { // of no length that is told
		t.Errorf("too big, as it turns out: %s", code)
	}
	f := c.send(t, h, "a", nil)
	// The page is told what does not work.
	c.URL += "/broken"
	for method, path := range map[string]string{http.MethodGet: f.GetId(), http.MethodPost: "?name=a"} {
		if res, code := c.fetch(t, h, method, path, nil, nil); code != "unavailable" || res.Header.Get("Content-Disposition") != "" {
			t.Errorf("%s without the storage: %s", method, code)
		}
	}
}

func TestAPageSaysFiles(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx := t.Context()
	people, talks := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix), letterativ1connect.NewConversationServiceClient(h, c.URL+rpcapi.Prefix)
	if _, err := people.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: uuid.NewString(), Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	var room string
	if err := c.pool.QueryRow(ctx, "UPDATE agents SET awake_at = now() RETURNING main_conversation_id").Scan(&room); err != nil {
		t.Fatal(err)
	}
	say := func(id string, files ...string) error {
		_, err := talks.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{ConversationId: room, Id: id, FileIds: files, TimeZone: "Asia/Shanghai"}))
		return err
	}
	a, b := c.send(t, h, "a.png", tests3.PNG(20, 10)), c.send(t, h, "b.txt", []byte("b"))
	id := uuid.NewString()
	for range 2 { // the page did not hear that it was said
		if err := say(id, a.GetId(), b.GetId()); err != nil {
			t.Fatal(err)
		}
	}
	list, err := talks.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: room}))
	if err != nil {
		t.Fatal(err)
	}
	events := list.Msg.GetEvents()
	if got := events[len(events)-1].GetMessage().GetFiles(); len(events) != 2 || len(got) != 2 || got[0].GetName() != "a.png" || got[0].GetWidth() != 20 || got[1].GetId() != b.GetId() || got[1].GetSize() != 1 {
		t.Errorf("%d events, with %v", len(events), got)
	}
	var many []string
	for range 11 {
		many = append(many, uuid.NewString())
	}
	for want, files := range map[connect.Code][]string{connect.CodeAborted: {a.GetId()}, connect.CodeInvalidArgument: many} {
		if err := say(uuid.NewString(), files...); connect.CodeOf(err) != want {
			t.Errorf("%d files: %v", len(files), err)
		}
	}
}
