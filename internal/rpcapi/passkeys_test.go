package rpcapi_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/testpasskey"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestPasskeysWorkAtThePublicURLAlone(t *testing.T) {
	c := serve(t)
	for _, one := range []struct {
		public, origin string
		works          bool
	}{
		{"https://letterati.example.com/", "https://letterati.example.com", true},
		{"https://Letterati.example.com:443", "https://letterati.example.com", true},
		{"http://localhost:7882", "http://localhost:7882", true},
		{"https://letterati.example.com", "https://blog.letterati.example.com", false},
		{"https://letterati.example.com", "https://letterati.example.com:8443", false},
		{"https://letterati.example.com", "", false},
		{"https://192.0.2.1", "https://192.0.2.1", false},
		{"http://letterati.example.com", "http://letterati.example.com", false},
		{"", "http://localhost:7880", false},
	} {
		h := rpcapi.Handler(rpcapi.Options{Auth: c.auth, Clock: c.clock, Log: slog.New(slog.DiscardHandler), PublicURL: one.public})
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, rpcapi.Prefix+letterativ1connect.AuthServiceBeginPasskeyLoginProcedure, strings.NewReader("{}"))
		r.Host = strings.TrimPrefix(strings.TrimPrefix(one.origin, "https://"), "http://")
		r.Header.Set("Content-Type", "application/json")
		if one.origin != "" {
			r.Header.Set("Origin", one.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if (w.Code == http.StatusOK) != one.works {
			t.Errorf("%q from %q: %d %s", one.public, one.origin, w.Code, w.Body)
		}
	}
}

// at has a page say where it was opened.
type at struct {
	http.RoundTripper
	origin string
}

func (a at) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("Origin", a.origin)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return a.RoundTripper.RoundTrip(r)
}

func TestTheUserIsToldOfEveryPasskey(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, base := t.Context(), c.URL+rpcapi.Prefix
	// The user is known to two bots at one platform, and to none at the other.
	for i, name := range []string{"Ferney", "Voltaire"} {
		id := uuid.New()
		if _, err := letterativ1connect.NewAgentServiceClient(h, base).
			WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id.String(), Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
		if _, err := c.pool.Exec(ctx, `INSERT INTO im_accounts (id, agent_id, platform, account, name, handle, credential, connected_at, peer_id, paired_at, spoke_at)
			VALUES ($1, $1, 'telegram', $2, $2, $2, '', $3, '7', $3, $4)`, id, name, start, start.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	h.Transport = at{h.Transport, "https://letterati.example"}
	api := letterativ1connect.NewPasskeyServiceClient(h, base)
	for range 2 {
		begun, err := api.BeginPasskey(ctx, connect.NewRequest(&letterativ1.BeginPasskeyRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		k, asked := testpasskey.New(t, "https://letterati.example"), begun.Msg.GetChallenge()
		if _, err := api.FinishPasskey(ctx, connect.NewRequest(&letterativ1.FinishPasskeyRequest{
			Answer: &letterativ1.PasskeyAnswer{ChallengeId: asked.GetId(), CredentialJson: k.Create(t, []byte(asked.GetOptionsJson()))}, FallbackName: "Firefox",
		})); err != nil {
			t.Fatal(err)
		}
	}
	list, err := api.ListPasskeys(ctx, connect.NewRequest(&letterativ1.ListPasskeysRequest{}))
	if err != nil || len(list.Msg.GetPasskeys()) != 2 || !list.Msg.GetPasskeys()[0].GetUsable() {
		t.Fatalf("%v, %v", list, err)
	}
	if _, err := api.DeletePasskey(ctx, connect.NewRequest(&letterativ1.DeletePasskeyRequest{Id: list.Msg.GetPasskeys()[0].GetId()})); err != nil {
		t.Fatal(err)
	}

	told, err := letterativ1connect.NewNoticeServiceClient(h, base).ListNotices(ctx, connect.NewRequest(&letterativ1.ListNoticesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	var added, deleted int
	for _, n := range told.Msg.GetNotices() {
		if p := n.GetPasskeyChange(); p.GetName() != "Firefox" || n.GetSending().GetPlatform() != "Telegram" {
			t.Errorf("%v", n)
		} else if p.GetDeleted() {
			deleted++
		} else {
			added++
		}
	}
	if added != 2 || deleted != 1 {
		t.Errorf("%d added and %d deleted are among the system messages", added, deleted)
	}
	var sent, by int
	if err := c.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE i.name = 'Voltaire') FROM im_outgoing o JOIN im_accounts i ON i.id = o.account_id
		WHERE o.text LIKE '%Firefox%' AND o.event_id IS NULL`).Scan(&sent, &by); err != nil || sent != 3 || by != 3 {
		t.Errorf("%d were sent, %d by the bot they spoke to last: %v", sent, by, err)
	}
}
