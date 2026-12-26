package speech_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/speech"
	"github.com/letterati/letterati/internal/testpg"
)

const secret = "nobody else shall read this"

// world is a service that does its steps in turn, the last one again and again, and
// what it was asked.
type world struct {
	*speech.Service
	pool  *pgxpool.Pool
	clock *clock.Fake
	log   bytes.Buffer // read once all is over
	mu    sync.Mutex
	names []string
	asked int
	home  uuid.UUID
}

type step func(w http.ResponseWriter, r *http.Request)

func says(text string) step {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"text":"`+text+`"}`) }
}

func fails(status int) step {
	return func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"`+secret+`"}}`, status)
	}
}

func hangs(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

func newWorld(t *testing.T, within time.Duration, steps ...step) *world {
	t.Helper()
	w := &world{pool: testpg.Pool(t), clock: clock.NewFake(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)), home: uuid.New()}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			return // it is given up while it comes
		}
		w.mu.Lock()
		w.names = r.MultipartForm.Value["keywords[]"]
		do := steps[min(w.asked, len(steps)-1)]
		w.asked++
		w.mu.Unlock()
		do(rw, r)
	}))
	t.Cleanup(srv.Close)
	list := llm.Transcribers[1:2]
	if len(steps) == 0 {
		list = nil
	}
	w.Service = speech.New(speech.Options{
		Pool: w.pool, Clock: w.clock, Log: slog.New(slog.NewTextHandler(&w.log, nil)), Within: within,
		Access: func(context.Context, string) (llm.Access, error) { return llm.Access{Key: "k", BaseURL: srv.URL}, nil },
		Models: func(context.Context) ([]llm.Target, error) { return list, nil }, Dir: t.TempDir(),
	})
	return w
}

func recorded(content string) speech.Recording {
	return speech.Recording{Size: int64(len(content)), Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(content)), nil
	}}
}

const ogg = "OggS and what else there is"

// passes lets time go by until fn has returned.
func (w *world) passes(fn func()) {
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	for {
		select {
		case <-done:
			return
		case <-time.After(2 * time.Millisecond):
			w.clock.Advance(time.Second)
		}
	}
}

func TestWhatBecomesOfAVoiceMessage(t *testing.T) {
	t.Parallel()
	broken := speech.Recording{Size: 100, Open: func(context.Context) (io.ReadCloser, error) { return nil, errors.New("the storage is away") }}
	halfway := speech.Recording{Size: 100, Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(strings.NewReader(ogg), readers(func([]byte) (int, error) { return 0, errors.New("the storage is away") }))), nil
	}}
	for name, c := range map[string]struct {
		steps  []step
		of     speech.Recording
		words  string
		became string
		asked  int
	}{
		"words":            {[]step{says(" Good morning. ")}, recorded(ogg), "Good morning.", events.VoiceHeard, 1},
		"silence":          {[]step{says(" ")}, recorded(ogg), "", events.VoiceSilent, 1},
		"the second time":  {[]step{fails(503), says("Good morning.")}, recorded(ogg), "Good morning.", events.VoiceHeard, 2},
		"too often":        {[]step{fails(429), says("Good morning.")}, recorded(ogg), "Good morning.", events.VoiceHeard, 2},
		"never":            {[]step{fails(500)}, recorded(ogg), "", string(llm.KindUnavailable), 2},
		"the key":          {[]step{fails(401), says("No.")}, recorded(ogg), "", string(llm.KindAuth), 1},
		"no credit":        {[]step{fails(402), says("No.")}, recorded(ogg), "", string(llm.KindLimit), 1},
		"refused":          {[]step{fails(400), says("No.")}, recorded(ogg), "", string(llm.KindBadRequest), 1},
		"no service":       {nil, recorded(ogg), "", string(llm.KindNotConnected), 0},
		"too long":         {[]step{says("No.")}, speech.Recording{Size: 25_000_001}, "", events.VoiceLong, 0},
		"too many words":   {[]step{says(strings.Repeat("a", 40_001))}, recorded(ogg), "", events.VoiceLong, 1},
		"something else":   {[]step{says("No.")}, recorded("<html>and so on</html>"), "", events.VoiceFailed, 0},
		"next to nothing":  {[]step{says("No.")}, recorded("OggS"), "", events.VoiceFailed, 0},
		"without storage":  {[]step{says("No.")}, broken, "", events.VoiceFailed, 0},
		"half the storage": {[]step{says("No.")}, halfway, "", events.VoiceFailed, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, 0, c.steps...)
			w.passes(func() {
				words, became, err := w.Message(t.Context(), c.of, w.home)
				if words != c.words || became != c.became || err != nil {
					t.Errorf("%.50q, %s, %v", words, became, err)
				}
			})
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.asked != c.asked {
				t.Errorf("asked %d times", w.asked)
			}
			if log := w.log.String(); strings.Contains(log, secret) || strings.Contains(log, "morning") {
				t.Errorf("the log has what was said: %s", log)
			}
		})
	}
}

// several is a service with the models of a script, in their order: each does its steps
// in turn, the last one again and again. asked is who was, with what.
type several struct {
	*world
	asked []string
	heard map[string]string
}

type model struct {
	of    llm.Target
	steps []step
}

func inOrder(t *testing.T, within time.Duration, models ...model) *several {
	t.Helper()
	s := &several{world: newWorld(t, within), heard: map[string]string{}}
	at := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		file, _, err := r.FormFile("file")
		if err != nil {
			return // it is given up while it comes
		}
		content, _ := io.ReadAll(file)
		name := r.FormValue("model")
		i := slices.IndexFunc(models, func(m model) bool { return m.of.Model == name })
		s.mu.Lock()
		s.asked, s.heard[name] = append(s.asked, name), string(content)
		do := models[i].steps[min(at[name], len(models[i].steps)-1)]
		at[name]++
		s.mu.Unlock()
		do(rw, r)
	}))
	t.Cleanup(srv.Close)
	var list []llm.Target
	for _, m := range models {
		list = append(list, m.of)
	}
	s.Access = func(_ context.Context, provider string) (llm.Access, error) {
		if provider == "compatible:lost" {
			return llm.Access{}, &llm.Error{Kind: llm.KindNotConnected, Provider: provider}
		}
		return llm.Access{Key: "k", BaseURL: srv.URL}, nil
	}
	s.Models = func(context.Context) ([]llm.Target, error) { return list, nil }
	o := s.Options
	s.Service = speech.New(o)
	return s
}

func (s *several) wereAsked(t *testing.T, want string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := strings.Join(s.asked, " "); got != want {
		t.Errorf("asked %q, not %q", got, want)
	}
	for name, content := range s.heard {
		if content != ogg {
			t.Errorf("%s got %q", name, content)
		}
	}
	if log := s.log.String(); strings.Contains(log, secret) || strings.Contains(log, "morning") {
		t.Errorf("the log has what was said: %s", log)
	}
}

func TestOneModelAfterAnother(t *testing.T) {
	t.Parallel()
	good := says("Good morning.")
	a, b, lost := llm.Target{Provider: "compatible:1", Model: "a"}, llm.Target{Provider: "compatible:2", Model: "b"}, llm.Target{Provider: "compatible:lost", Model: "lost"}
	for name, c := range map[string]struct {
		models []model
		words  string
		became string
		asked  string
		// page is what a page gets, and pageAsked who is asked for it.
		page, pageAsked string
	}{
		"the first does":            {[]model{{a, []step{good}}, {b, []step{good}}}, "Good morning.", events.VoiceHeard, "a", "", "a"},
		"its key is refused":        {[]model{{a, []step{fails(401)}}, {b, []step{good}}}, "Good morning.", events.VoiceHeard, "a b", "", "a b"},
		"it refuses the request":    {[]model{{a, []step{fails(400)}}, {b, []step{good}}}, "Good morning.", events.VoiceHeard, "a b", "", "a b"},
		"it is not connected":       {[]model{{lost, nil}, {b, []step{good}}}, "Good morning.", events.VoiceHeard, "b", "", "b"},
		"it hears nobody":           {[]model{{a, []step{says(" ")}}, {b, []step{good}}}, "", events.VoiceSilent, "a", "", "a"},
		"it never answers":          {[]model{{a, []step{hangs}}, {b, []step{good}}}, "Good morning.", events.VoiceHeard, "a b", "", "a b"},
		"neither does":              {[]model{{a, []step{fails(401)}}, {b, []step{fails(402)}}}, "", string(llm.KindAuth), "a b", string(llm.KindAuth), "a b"},
		"one does the second time":  {[]model{{a, []step{fails(401)}}, {b, []step{fails(503), good}}}, "Good morning.", events.VoiceHeard, "a b b", string(llm.KindAuth), "a b"},
		"none does the second time": {[]model{{a, []step{fails(503), fails(402)}}, {b, []step{fails(401)}}}, "", string(llm.KindLimit), "a b a", string(llm.KindUnavailable), "a b"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := inOrder(t, 4*time.Second, c.models...)
			s.passes(func() {
				words, became, err := s.Message(t.Context(), recorded(ogg), s.home)
				if words != c.words || became != c.became || err != nil {
					t.Errorf("%.50q, %s, %v", words, became, err)
				}
			})
			s.wereAsked(t, c.asked)

			// A page sends its recording only once, however many have to read it.
			s = inOrder(t, 4*time.Second, c.models...)
			once := recorded(ogg)
			sent := 0
			open := once.Open
			once.Open = func(ctx context.Context) (io.ReadCloser, error) { sent++; return open(ctx) }
			words, err := s.Hear(t.Context(), once)
			e, _ := errors.AsType[*llm.Error](err)
			if c.page == "" && (err != nil || words != c.words) || c.page != "" && (e == nil || string(e.Kind) != c.page) || sent != 1 {
				t.Errorf("a page gets %q, %v, and sent it %d times", words, err, sent)
			}
			s.wereAsked(t, c.pageAsked)
			if left, err := os.ReadDir(s.Dir); err != nil || len(left) > 0 {
				t.Errorf("%v is kept, %v", left, err)
			}
		})
	}
}

// One takes less than another, and a recording is too long only when it is for all.
func TestARecordingThatIsTooLongForOne(t *testing.T) {
	t.Parallel()
	gemini, b := llm.Transcribers[0], llm.Target{Provider: "compatible:2", Model: "b"}
	long := speech.Recording{Size: 15 << 20, Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(strings.NewReader("OggS"), strings.NewReader(strings.Repeat("a", 15<<20-4)))), nil
	}}
	s := inOrder(t, 0, model{gemini, []step{says("No.")}}, model{b, []step{says("Hello."), fails(402)}})
	if words, err := s.Hear(t.Context(), long); words != "Hello." || err != nil {
		t.Errorf("%q %v", words, err)
	}
	// What another one says of it is worth more than that it is too long for the first.
	if _, became, err := s.Message(t.Context(), long, s.home); became != string(llm.KindLimit) || err != nil {
		t.Errorf("%s %v", became, err)
	}
	if _, err := inOrder(t, 0, model{gemini, []step{says("No.")}}).Hear(t.Context(), long); !errors.Is(err, speech.ErrTooLong) {
		t.Error(err)
	}
}

type readers func([]byte) (int, error)

func (r readers) Read(p []byte) (int, error) { return r(p) }

func TestAVoiceMessageDoesNotWaitForEver(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 300*time.Millisecond, hangs)
	if _, became, err := w.Message(t.Context(), recorded(ogg), w.home); became != events.VoiceLate || err != nil {
		t.Errorf("%s %v", became, err)
	}
	// When the core stops, nothing is said of it.
	ctx, stop := context.WithCancel(t.Context())
	w = newWorld(t, 0, func(rw http.ResponseWriter, r *http.Request) { stop(); hangs(rw, r) })
	if _, became, err := w.Message(ctx, recorded(ogg), w.home); became != "" || !errors.Is(err, context.Canceled) {
		t.Errorf("%s %v", became, err)
	}
}

func TestAPageIsToldWhatIsWrong(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 0, says("Hello."), fails(503), says("Not again."))
	if words, err := w.Hear(t.Context(), recorded("\x1a\x45\xdf\xa3 and what else there is")); words != "Hello." || err != nil {
		t.Errorf("%q %v", words, err)
	}
	_, err := w.Hear(t.Context(), recorded(ogg))
	if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != llm.KindUnavailable || w.asked != 2 {
		t.Errorf("asked %d times: %v", w.asked, err)
	}
	if _, err := w.Hear(t.Context(), speech.Recording{Size: 25_000_001}); !errors.Is(err, speech.ErrTooLong) {
		t.Error(err)
	}
	if _, err := w.Hear(t.Context(), recorded("what is written by hand")); !errors.Is(err, speech.ErrUnknown) {
		t.Error(err)
	}
	_, err = newWorld(t, 0).Hear(t.Context(), recorded(ogg))
	if e, ok := errors.AsType[*llm.Error](err); !ok || e.Kind != llm.KindNotConnected || e.Provider != "" {
		t.Error(err)
	}
}

// What the service is told of the user is how some names are written, and nothing
// that anybody said.
func TestWhichNamesGoAlong(t *testing.T) {
	t.Parallel()
	w := newWorld(t, 0, says("Hello."))
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := w.pool.Exec(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	room := uuid.New()
	exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, 'The <old>  house', now())", room)
	ids := map[string]uuid.UUID{}
	for _, name := range []string{"Ada", "Bea", "Cy", "Dora"} {
		id, home := uuid.New(), uuid.New()
		ids[name] = id
		exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', $2, now())", id, name)
		exec("INSERT INTO conversations (id, created_at) VALUES ($1, now())", home)
		exec("INSERT INTO agents (person_id, main_conversation_id, about, user_name, language) VALUES ($1, $2, '', $3, 'en')", id, home, "Kim of "+name)
		exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now())", uuid.New(), home, id)
		if name != "Dora" {
			exec("INSERT INTO members (id, conversation_id, person_id, joined_at, left_at) VALUES ($1, $2, $3, now(), CASE WHEN $4 THEN now() END)", uuid.New(), room, id, name == "Cy")
		}
		if name == "Ada" {
			w.home = home
		}
	}
	// Two rooms that the user opened, which are called what they said there first
	// until one gets another name.
	user, asked, renamed := uuid.New(), uuid.New(), uuid.New()
	exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'user', '', now())", user)
	for id, topic := range map[uuid.UUID]string{asked: "What do I tell Lee?", renamed: "Lee"} {
		member := uuid.New()
		exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, $2, now())", id, topic)
		exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now())", member, id, user)
		exec("INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES ($1, 'message', $2, $3, '{}', now(), 'UTC')", id.String(), id, member)
		if id == renamed {
			exec("INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES ($1, 'renamed', $2, $3, '{}', now(), 'UTC')", "renamed", id, member)
		}
	}
	for _, c := range []struct {
		around []uuid.UUID
		want   []string
	}{
		{[]uuid.UUID{asked}, nil}, {[]uuid.UUID{renamed}, []string{"Lee"}},
		{nil, nil}, {[]uuid.UUID{w.home}, []string{"Ada", "Kim of Ada"}}, {[]uuid.UUID{ids["Dora"]}, []string{"Dora", "Kim of Dora"}},
		{[]uuid.UUID{room}, []string{"Ada", "Bea", "Kim of Ada", "Kim of Bea", "The old house"}},
	} {
		if _, err := w.Hear(t.Context(), recorded(ogg), c.around...); err != nil {
			t.Fatal(err)
		}
		got := slices.Sorted(slices.Values(w.names))
		if !slices.Equal(got, c.want) {
			t.Errorf("%q, not %q", got, c.want)
		}
	}
}
