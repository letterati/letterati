package wake_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/voices"
)

// speaker is a provider of voices. One that is not in refusals speaks.
type speaker struct {
	*httptest.Server
	mu       sync.Mutex
	asked    []string // the voice, and what it was to say
	refusals map[string]string
	// begun is told of each time it is asked, and the answer comes once held is closed.
	begun, held chan struct{}
}

func speaks(t *testing.T) *speaker {
	t.Helper()
	sound, err := os.ReadFile("../voices/opus/testdata/tone.mp3")
	if err != nil {
		t.Fatal(err)
	}
	s := &speaker{refusals: map[string]string{}, begun: make(chan struct{}, 10)}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/generations" {
			_, _ = io.WriteString(w, `{"status":200,"data":[]}`)
			return
		}
		var body struct {
			Contents []struct{ VoiceID, Text string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Contents) != 1 {
			t.Errorf("asked %+v: %v", body, err)
			return
		}
		c := body.Contents[0]
		s.mu.Lock()
		s.asked = append(s.asked, c.VoiceID+": "+c.Text)
		no, held := s.refusals[c.VoiceID], s.held
		s.mu.Unlock()
		s.begun <- struct{}{}
		if held != nil {
			select {
			case <-held:
			case <-r.Context().Done():
			}
		}
		if no != "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": http.StatusBadRequest, "code": no, "message": "no: " + c.Text})
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(sound)
	}))
	t.Cleanup(s.Close)
	return s
}

// was is what it was asked since the last time.
func (s *speaker) was() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := strings.Join(s.asked, "|")
	s.asked = nil
	return out
}

func (s *speaker) refuse(voice, code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusals[voice] = code
}

func aloud(text string) llm.ToolCall { return call("say", map[string]any{"text": text, "voice": true}) }

// voices connects the provider, and gives an agent voices of it.
func (m *messaging) voices(s *speaker, name string, ids ...string) {
	m.t.Helper()
	log := slog.New(slog.DiscardHandler)
	providers := models.New(m.pool, m.secrets, m.clock, log)
	if err := providers.Connect(m.t.Context(), llm.ProviderVocu, "key", s.URL); err != nil {
		m.t.Fatal(err)
	}
	var list []voices.Voice
	for _, id := range ids {
		list = append(list, voices.Voice{Provider: llm.ProviderVocu, ID: id})
	}
	if err := voices.New(voices.Options{Pool: m.pool, Log: log, Models: providers, Files: m.files}).Set(m.t.Context(), m.ids[name], list); err != nil {
		m.t.Fatal(err)
	}
}

// recording is the voice of the message with a text; false when there is none.
func (h *house) recording(room uuid.UUID, text string) (events.File, bool) {
	h.t.Helper()
	list, _, err := events.Before(h.t.Context(), h.pool, room, 0, 100)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, e := range list {
		var m events.Message
		if e.Kind != events.KindMessage {
			continue
		}
		if err := e.Decode(&m); err != nil {
			h.t.Fatal(err)
		}
		if m.Text == text && len(m.Files) == 1 {
			return m.Files[0], true
		}
	}
	return events.File{}, false
}

// What an agent says aloud is one message with its words and a recording, of which the
// platform gets the recording alone. Whatever goes wrong, the words are never written there
// in its place, and the agent is told.
func TestAnAgentSpeaksAloud(t *testing.T) {
	s, h := speaks(t), newHouse(t, "Ada", "Bea")
	h.speaks = true
	m := h.messaging()
	m.carrier.Limit.Takes = func(events.File) bool { return true }
	m.connect("Ada", "carrier", &there)
	m.voices(s, "Ada", "lost", "warm")
	home := m.home("Ada").Conversation
	hears := func(text string, calls ...llm.ToolCall) string {
		t.Helper()
		m.mind("Ada", "home: "+text, calls...)
		m.carrier.Write("Ada", incoming(text, text))
		m.until("she hears it", func() bool { return strings.Contains(m.talk(home), "Kim: "+text) })
		m.passed()
		return last(latest(m.asked("Ada")))
	}

	// The first voice is not there any more, so the next one is taken, with both texts.
	s.refuse("lost", "VOICE_NOT_FOUND")
	told := hears("Tell me something.", call("say", map[string]any{"text": []string{"The rain", " has stopped."}, "voice": true}))
	if got := s.was(); got != "lost: The rain\nhas stopped.|warm: The rain\nhas stopped." {
		t.Errorf("the provider was asked %q, and she was told %q", got, told)
	}
	f, ok := m.recording(home, "The rain\nhas stopped.")
	if !ok || f.Voice != events.VoiceSaid || f.Type != "application/ogg" || f.Length <= 0 {
		t.Errorf("a message with %+v, in %q", f, m.talk(home))
	}
	m.until("it is sent", func() bool { return len(m.carrier.Sent("Ada")) == 1 })
	if one := m.carrier.Sent("Ada")[0]; one.Text != "" || one.File == nil || one.File.Voice != events.VoiceSaid || !strings.HasPrefix(m.carrier.Content("Ada", one), "OggS") {
		t.Errorf("sent %+v", one)
	}

	// Nobody can say this, and nobody is asked.
	if got := hears("A table?", aloud("| a | b |\n|---|---|\n| 1 | 2 |")); !strings.Contains(got, `"error":"not_spoken","reason":"table_or_code"`) || s.was() != "" {
		t.Errorf("told %q", got)
	}
	// The first voice is left alone for a minute after it failed. Without credit another
	// one of the same account is not asked.
	m.clock.Advance(time.Minute)
	s.refuse("lost", "BILLING_INSUFFICIENT_CREDIT")
	if got := hears("And now?", aloud("The secret words.")); !strings.Contains(got, `"error":"not_spoken","reason":"quota_used_up"`) || strings.Contains(got, "secret words") {
		t.Errorf("told %q", got)
	}
	if got := s.was(); got != "lost: The secret words." {
		t.Errorf("the provider was asked %q", got)
	}
	s.refuse("lost", "")
	m.carrier.Answer(im.Answer{Outcome: im.Refused, Reason: im.ReasonNoVoice})
	s.was()
	hears("Once more.", aloud(quote(m.event("And now?"))+"It is late."))
	if got := s.was(); !strings.HasSuffix(got, ": It is late.") {
		t.Errorf("the provider was asked %q", got)
	}
	m.until("it is refused", func() bool {
		return m.count("SELECT count(*) FROM im_outgoing WHERE state = 'failed'") > 0
	})
	hears("Are you there?")
	if got := all(latest(m.asked("Ada"))); !strings.Contains(got, `"said_aloud":true,"sent_in_writing_instead":false,"reason":"voice_messages_not_taken_there"`) {
		t.Errorf("told %q", got)
	}
	if got, sent := m.talk(home), m.carrier.Sent("Ada"); strings.Contains(got, "secret words") || strings.Contains(got, "|---|") || len(sent) != 1 {
		t.Errorf("said %q, and sent %+v", got, sent)
	}

	// One without a voice does not hear of it.
	m.tells(m.home("Bea").Conversation, "Good evening.")
	m.passed()
	if req := latest(m.asked("Bea")); strings.Contains(string(req.Tools[0].Parameters), `"voice"`) {
		t.Errorf("Bea can %s", req.Tools[0].Parameters)
	}
	if req := latest(m.asked("Ada")); !strings.Contains(string(req.Tools[0].Parameters), `"voice"`) {
		t.Errorf("Ada can %s", req.Tools[0].Parameters)
	}
}

// A core that is killed while a provider speaks does not ask it again on its own, since that
// is paid for. The agent is told that nothing was said.
func TestACoreIsKilledWhileAnAgentSpeaks(t *testing.T) {
	s, h := speaks(t), newHouse(t, "Ada")
	h.speaks = true
	m := h.messaging()
	m.voices(s, "Ada", "warm")
	s.held = make(chan struct{})
	home := m.home("Ada").Conversation
	m.mind("Ada", "home: Speak.", aloud("Here I am."))
	m.tells(home, "Speak.")
	m.until("she speaks", func() bool {
		m.clock.Advance(100 * time.Millisecond)
		return len(s.begun) > 0
	})
	m.stop()
	if got := s.was(); got != "warm: Here I am." {
		t.Errorf("asked %q", got)
	}
	// Told what became of it, she leaves it.
	m.mu.Lock()
	m.minds["Ada"] = map[string][]llm.ToolCall{}
	m.mu.Unlock()
	m.run()
	m.passed()
	if got := last(latest(m.asked("Ada"))); !strings.HasPrefix(got, `{"error":"interrupted","ran":false}`) {
		t.Errorf("told %q", got)
	}
	if got := s.was(); got != "" || strings.Contains(m.talk(home), "Here I am.") {
		t.Errorf("asked %q again, and said %q", got, m.talk(home))
	}
	if n := m.count("SELECT count(*) FROM files"); n != 0 {
		t.Errorf("%d recordings of nothing", n)
	}
}
