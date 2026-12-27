package command_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/tests3"
)

// TestDraw: a picture is drawn from pictures of the Space, by the model that was named, and
// is put there over nothing. Whatever can be found wrong is found before a model is asked,
// and one that draws nothing is asked once, and no other after it.
func TestDraw(t *testing.T) {
	b := newBench(t)
	ada, eve := b.somebody("Ada", "ada"), b.somebody("Eve", "eve")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	b.Give(b.ID, eve.ID, space.Authorized)
	_, there := b.room(false, ada, eve)
	store, _ := tests3.Files(t, b.Pool, clock.Real{}, 1<<20)
	picture := tests3.PNG(60, 80)
	var asked atomic.Int64
	var meanwhile atomic.Value // what happens in the Space while a model draws
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"someone/broken"`)) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"No such sight."}}`)
			return
		}
		if path, _ := meanwhile.Load().(string); path != "" {
			if _, err := b.Manager.As(ada.ID).WriteFile(r.Context(), b.ID, path, strings.NewReader("mine\n"), 0, true); err != nil {
				t.Error(err)
			}
		}
		if bytes.Contains(body, []byte("like this")) != bytes.Contains(body, []byte("data:image/")) {
			t.Error("a reference did not come along, or came by itself")
		}
		_, _ = fmt.Fprintf(w, `{"data":[{"b64_json":%q,"media_type":"image/png"}],"usage":{"cost":0.04}}`, base64.StdEncoding.EncodeToString(picture))
	}))
	defer provider.Close()
	log := slog.New(slog.NewTextHandler(logged(func(line string) {
		if strings.Contains(line, "cat") || strings.Contains(line, "sight") {
			t.Errorf("logged what was to be drawn, or the provider's words: %s", line)
		}
	}), nil))
	line := []llm.Target{{Provider: llm.ProviderOpenRouter, Model: "someone/painter"}, {Provider: llm.ProviderOpenRouter, Model: "someone/broken"}}
	b.commands.Handle("draw", command.Draw(command.Drawings{
		Pool: b.Pool, Clock: clock.Real{}, Log: log, Files: store, Spaces: b.Manager, Dir: t.TempDir(),
		Client: llm.NewClient(func(context.Context, string) (llm.Access, error) {
			return llm.Access{Key: "sk-secret", BaseURL: provider.URL}, nil
		}, log),
		Models: func(_ context.Context, agent uuid.UUID) ([]llm.Target, error) {
			if agent != ada.ID {
				t.Errorf("the models of %s", agent)
			}
			return line, nil
		},
	}))
	b.runs(ada, there[0], "echo "+base64.StdEncoding.EncodeToString(tests3.PNG(30, 20))+" | base64 -d > cat.png; echo words > words.txt; mkdir out; echo mine > out/there.png")
	home := b.Machine.Home
	painter := "Model: openrouter:someone/painter. It cost $0.0400."
	steps := func(steps []drawn) {
		t.Helper()
		for _, step := range steps {
			before := asked.Load()
			c := b.runs(ada, there[0], step.line)
			if c.ExitCode != step.code || !strings.Contains(c.Output, step.want) {
				t.Errorf("%s: %d %q", step.line, c.ExitCode, c.Output)
			}
			if n := asked.Load() - before; n != step.asked {
				t.Errorf("%s: a model was asked %d times", step.line, n)
			}
		}
	}
	steps([]drawn{
		{"letterati draw 'A quiet cat, like this' --ref cat.png --aspect 3:4 --out out/a.png", 0, "saved at " + home + "/out/a.png (image/png).\n" + painter, 1},
		{"base64 -w0 out/a.png", 0, base64.StdEncoding.EncodeToString(picture), 0},
		{"cd out && echo 'A cat.' | letterati draw --model someone/painter", 0, "saved at " + home + "/out/draw-", 1},
		{"letterati draw 'A cat.' --out out", 0, "saved at " + home + "/out/draw-", 1},
		{"letterati draw 'A cat.' --out out/there.png", 1, "is there already", 0},
		{"letterati draw 'A cat.' --ref none.png", 1, "there is no " + home + "/none.png", 0},
		{"letterati draw 'A cat.' --ref words.txt", 1, "is not a PNG", 0},
		{"letterati draw 'A cat.' --out /proc/a.png", 1, "could not be saved there", 0},
		{"letterati draw 'A cat.' --aspect wide", 1, "is no aspect", 0},
		{"letterati draw 'A cat.' --model someone/else", 1, "There are: openrouter:someone/painter, openrouter:someone/broken.", 0},
		{"letterati draw 'A cat.' --model someone/broken", 1, "The provider of openrouter:someone/broken refused the request. Its provider says: “No such sight.”. No other model was asked instead. You can call it again and name one of these with --model: openrouter:someone/painter.", 1},
	})
	meanwhile.Store(home + "/out/late.png")
	steps([]drawn{
		{"letterati draw 'A cat.' --out out/late.png", 1, "is lost, and has to be paid for.\n" + painter, 1},
		{"cat out/late.png out/there.png", 0, "mine\nmine", 0},
	})
	meanwhile.Store("")
	line = nil
	steps([]drawn{{"letterati draw 'A cat.'", 1, "no model for drawing is chosen", 0}})
	line = []llm.Target{{Provider: llm.ProviderOpenRouter, Model: "someone/painter"}}
	// It runs no commands then, but what it started before may go on.
	for _, away := range []string{"dormant_since", "goodbye_at"} {
		b.exec("UPDATE agents SET dormant_since = NULL, goodbye_at = NULL WHERE person_id = $1", ada.ID)
		b.exec("UPDATE agents SET "+away+" = now() WHERE person_id = $1", ada.ID)
		before := asked.Load()
		if c := b.runs(eve, there[1], "letterati --agent ada draw 'A cat.'"); c.ExitCode != 1 || asked.Load() != before {
			t.Errorf("with %s: %d %q", away, c.ExitCode, c.Output)
		}
	}
}

// drawn is a command, how it ends, and how often a model was asked for it.
type drawn struct {
	line  string
	code  int
	want  string
	asked int64
}

// logged is given each line of a log.
type logged func(line string)

func (l logged) Write(p []byte) (int, error) {
	l(string(p))
	return len(p), nil
}
