package rpcapi_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

const spoken = "OggS\x00 and what else there is"

// openAI takes the key "good", and hears the same in every recording, or with no
// words what is in the way.
func openAI(t *testing.T, words *string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer good" || *words == "":
			http.Error(w, `{"error":{"message":"no such key"}}`, http.StatusUnauthorized)
		case r.URL.Path == "/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"m-1"}]}`)
		default:
			_, _ = io.WriteString(w, `{"text":"`+*words+`"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestAPageHasTheUsersWords(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	hear := func(h *http.Client, query, what string) (int, string) {
		t.Helper()
		res, got := c.fetch(t, h, http.MethodPost, "hear"+query, strings.NewReader(what), nil)
		return res.StatusCode, strings.ReplaceAll(got, " ", "")
	}
	if _, code := hear(h, "", spoken); code != "unauthenticated" {
		t.Errorf("without a session: %s", code)
	}
	c.login(t, h)
	if _, code := hear(h, "", spoken); code != "failed_precondition" {
		t.Errorf("without a service: %s", code)
	}
	words := "Itrains."
	models := letterativ1connect.NewModelServiceClient(h, c.URL+rpcapi.Prefix)
	usage := func() string {
		t.Helper()
		res, err := models.GetModels(t.Context(), connect.NewRequest(&letterativ1.GetModelsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for _, m := range res.Msg.GetHearing().GetModels() {
			all = append(all, m.GetProvider()+" "+m.GetModel())
		}
		return strings.Join(all, ", ")
	}
	if got := usage(); got != "" {
		t.Errorf("%s transcribes", got)
	}
	if _, err := models.Connect(t.Context(), connect.NewRequest(&letterativ1.ConnectRequest{Provider: "openai", Key: "good", BaseUrl: openAI(t, &words)})); err != nil {
		t.Fatal(err)
	}
	if got := usage(); got != "openai gpt-transcribe" {
		t.Errorf("%q transcribes", got)
	}
	if status, got := hear(h, "?around=0b5b1f0e-52b0-4d2c-8c3c-0a4f0f6d5a10", spoken); status != http.StatusOK || got != `{"text":"Itrains."}` {
		t.Errorf("%d %s", status, got)
	}
	for what, query := range map[string]string{"": "", "no recording, but words": "", spoken: "?around=me"} {
		if _, code := hear(h, query, what); code != "invalid_argument" {
			t.Errorf("%q%s: %s", what, query, code)
		}
	}
	// One that comes without its length.
	if _, code := c.fetch(t, h, http.MethodPost, "hear", io.MultiReader(strings.NewReader(spoken)), nil); code != "invalid_argument" {
		t.Error(code)
	}
	words = ""
	if _, code := hear(h, "", spoken); code != "invalid_argument" {
		t.Errorf("a key that is refused: %s", code)
	}
	var kept int
	if err := c.pool.QueryRow(context.Background(), "SELECT count(*) FROM files").Scan(&kept); err != nil || kept != 0 {
		t.Errorf("%d files are kept, %v", kept, err)
	}
	set := func(list ...*letterativ1.ChosenModel) error {
		_, err := models.SetModels(t.Context(), connect.NewRequest(&letterativ1.SetModelsRequest{Usage: "hearing", List: &letterativ1.ModelList{Models: list}}))
		return err
	}
	if err := set(&letterativ1.ChosenModel{Provider: "anthropic", Model: "m-1"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Error(err)
	}
	if err := set(); err != nil || usage() != "" {
		t.Errorf("%v, %s transcribes", err, usage())
	}
	// One that was chosen is still shown without its provider, and hears nothing.
	if err := set(&letterativ1.ChosenModel{Provider: "openai", Model: "gpt-transcribe"}); err != nil {
		t.Fatal(err)
	}
	if _, err := models.Disconnect(t.Context(), connect.NewRequest(&letterativ1.DisconnectRequest{Provider: "openai"})); err != nil {
		t.Fatal(err)
	}
	if _, code := hear(h, "", spoken); code != "failed_precondition" || usage() != "openai gpt-transcribe" {
		t.Errorf("%s, and there is %q", code, usage())
	}
}

func TestAPagePlaysAVoiceMessage(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	mp4 := "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom and so on"
	for what, kind := range map[string]string{
		spoken: "audio/ogg", "ID3 and so on": "audio/mpeg", "\x1a\x45\xdf\xa3 and so on": "audio/webm", mp4: "audio/mp4",
		"<!doctype html><script>alert(1)</script>": "application/octet-stream", "RIFF    AVI LIST": "application/octet-stream",
	} {
		f := c.send(t, h, "a", []byte(what))
		res, got := c.fetch(t, h, http.MethodGet, f.GetId()+"?play", nil, map[string]string{"Range": "bytes=1-3"})
		if res.StatusCode != http.StatusPartialContent || got != what[1:4] || res.Header.Get("Content-Type") != kind || res.Header.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") || !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "default-src 'none'; sandbox") {
			t.Errorf("%q: %d %q %v", what, res.StatusCode, got, res.Header)
		}
		if res, got := c.fetch(t, h, http.MethodGet, f.GetId(), nil, nil); !bytes.Equal([]byte(got), []byte(what)) || res.Header.Get("Content-Type") != "application/octet-stream" {
			t.Errorf("%q unasked: %v", what, res.Header)
		}
		if kind != "audio/webm" {
			continue
		}
		// The same as a sticker is a picture that moves.
		if _, err := c.pool.Exec(t.Context(), "INSERT INTO custom_emoji (platform, emoji_id, file_id, is_of) VALUES ('telegram', '7', $1, '{}')", f.GetId()); err != nil {
			t.Fatal(err)
		}
		if res, _ := c.fetch(t, h, http.MethodGet, f.GetId()+"?play", nil, nil); res.Header.Get("Content-Type") != "video/webm" {
			t.Errorf("a sticker: %v", res.Header)
		}
	}
}
