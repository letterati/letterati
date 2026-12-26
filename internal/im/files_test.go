package im_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/imtest"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/speech"
	"github.com/letterati/letterati/internal/tests3"
)

// most is the size of the biggest file that the core of a test takes.
const most = 1000

// stored gives the core a storage that can be away.
func (w *world) stored(log *slog.Logger) {
	w.t.Helper()
	at, err := url.Parse(tests3.New(w.t).URL)
	w.must(err)
	there := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: at.Scheme, Host: at.Host})
	between := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if w.away.Load() {
			rw.WriteHeader(http.StatusBadGateway)
			return
		}
		there.ServeHTTP(rw, r)
	}))
	w.t.Cleanup(between.Close)
	at.Host = strings.TrimPrefix(between.URL, "http://")
	w.store, err = files.New(files.Options{Pool: w.pool, Clock: w.clock, Log: log, URL: at.String(), Max: most})
	w.must(err)
}

func (w *world) file(name, content string) events.File {
	w.t.Helper()
	f, err := w.store.Take(w.t.Context(), name, int64(len(content)), strings.NewReader(content))
	w.must(err)
	return f
}

// content is what is in the latest file of a name.
func (w *world) content(name string) string {
	w.t.Helper()
	var id uuid.UUID
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT id FROM files WHERE name = $1 AND state = 'kept' ORDER BY number DESC LIMIT 1", name).Scan(&id))
	r, err := w.store.Open(w.t.Context(), id)
	w.must(err)
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	w.must(err)
	return string(b)
}

// opened counts how often a file is fetched.
func opened(f im.Attachment, n *atomic.Int32) im.Attachment {
	open := f.Open
	f.Open = func(ctx context.Context) (io.ReadCloser, int64, error) { n.Add(1); return open(ctx) }
	return f
}

func with(text string, all ...im.Attachment) im.Incoming {
	return im.Incoming{From: kim, Text: text, At: start, Files: all}
}

func TestFilesComeWithTheirMessage(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.ada, "pigeon", "p1", &kim)
	var n atomic.Int32
	png := string(tests3.PNG(6, 4))
	one, two := with("Look.", opened(imtest.File("", png), &n)), with("", opened(imtest.File("../plan.txt", "the plan"), &n))
	one.Group, two.Group = "g", "g" // of an album
	stranger := with("", opened(imtest.File("bad.exe", "x"), &n))
	stranger.From = im.Person{ID: "lee"}
	for account, p := range map[string]*imtest.Platform{"c1": w.carrier, "p1": w.pigeon} {
		p.Write(account, from(kim, "First."), one, two, stranger, with("", opened(imtest.File("", "\x00"), &n), opened(imtest.File("b", ""), &n)), from(kim, "Last."))
	}
	w.until("all is heard", func() bool { return strings.Count(w.heard(w.ada), "Last.") == 2 })
	for _, name := range []string{"Carrier", "Pigeon"} {
		var got []string
		for one := range strings.SplitSeq(w.heard(w.ada), "|") {
			if of, ok := strings.CutPrefix(one, name+": "); ok {
				got = append(got, of)
			}
		}
		if want := []string{"First.", "Look. [picture.png]", " [plan.txt]", " [file] [b]", "Last."}; !slices.Equal(got, want) {
			t.Errorf("%s: heard %q", name, got)
		}
	}
	if w.content("picture.png") != png || w.content("plan.txt") != "the plan" {
		t.Error("they are not what was sent")
	}
	if n := w.count("events WHERE payload #>> '{files,0,name}' = 'picture.png' AND (payload #>> '{files,0,width}')::int = 6"); n != 2 {
		t.Error("nobody knows that it is a picture")
	}
	// What is brought once more is not fetched once more.
	w.pigeon.Again("p1")
	w.pigeon.Write("p1", from(kim, "Really."))
	w.until("more", func() bool { return strings.HasSuffix(w.heard(w.ada), "Really.") })
	if n.Load() != 8 || strings.Count(w.heard(w.ada), "plan.txt") != 2 {
		t.Errorf("fetched %d, heard %s", n.Load(), w.heard(w.ada))
	}
}

// What does not get here is told of, with nothing of its message passed on, and
// what comes after it goes on.
func TestFilesThatDoNotGetHere(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	var n atomic.Int32
	fails := func(err error) im.Attachment {
		return opened(im.Attachment{Name: "secret plan.pdf", Open: func(context.Context) (io.ReadCloser, int64, error) { return nil, 0, err }}, &n)
	}
	unread := opened(im.Attachment{Open: func(context.Context) (io.ReadCloser, int64, error) {
		return io.NopCloser(readers(func([]byte) (int, error) { t.Error("it is read"); return 0, io.EOF })), most + 1, nil
	}}, &n)
	unread.Name = "a" // one without a name is looked into
	many := slices.Repeat([]im.Attachment{imtest.File("a", "a")}, events.MaxFiles+1)
	w.pigeon.Write("p1",
		with("Caption one.", imtest.File("a", "a"), fails(im.ErrTooBig)), with("Caption two.", many...),
		with("", unread), with("", opened(imtest.File("a", strings.Repeat("a", most+1)), &n)),
		with("", fails(fmt.Errorf("%w: it was deleted", im.ErrNoFile))), from(kim, "Well?"))
	w.until("what follows is heard", func() bool { return w.heard(w.ada) == "Pigeon: Well?" })
	w.until("all is told", func() bool { return len(w.pigeon.Sent("p1")) == 5 })
	for i, m := range w.pigeon.Sent("p1") {
		if want := []string{"on the web", "on the web", "bigger than Letterati takes", "bigger than Letterati takes", "send it again"}[i]; !m.System || !strings.HasPrefix(m.Text, "This was not passed on to Ada:") || !strings.Contains(m.Text, want) {
			t.Errorf("%d: %+v", i, m)
		}
	}
	if n := w.count("notices n JOIN im_outgoing o ON o.id = n.outgoing_id WHERE n.kind = 'file' AND n.agent_id IS NOT NULL AND n.platform_name = 'Pigeon'"); n != 3 {
		t.Errorf("%d notices of it", n)
	}
	w.pigeon.Again("p1")
	w.pigeon.Write("p1", from(kim, "Hello?"))
	w.until("more", func() bool { return strings.HasSuffix(w.heard(w.ada), "Hello?") })
	if n.Load() != 4 || len(w.pigeon.Sent("p1")) != 5 {
		t.Errorf("fetched %d times, told %+v", n.Load(), w.pigeon.Sent("p1"))
	}
	if w.count("notices WHERE details::text LIKE '%secret%'") != 0 || w.count("notices WHERE count > 2") != 0 {
		t.Error("a notice has the name of a file, or counts it again")
	}
	if strings.Contains(w.log.String(), "secret plan") {
		t.Error("the log has the name of a file")
	}
}

// A core that is killed when it has a file and has not said so fetches it again,
// and says it once.
func TestKilledBetweenFetchingAndSaying(t *testing.T) {
	for _, platform := range []string{"carrier", "pigeon"} {
		t.Run(platform, func(t *testing.T) {
			w := newWorld(t)
			w.connect(w.ada, platform, "b", &kim)
			var n atomic.Int32
			begun := make(chan struct{}, 10)
			second := im.Attachment{Name: "b.txt", Open: func(ctx context.Context) (io.ReadCloser, int64, error) {
				if begun <- struct{}{}; n.Load() == 1 {
					<-ctx.Done()
					return nil, 0, ctx.Err()
				}
				return io.NopCloser(strings.NewReader("b")), 1, nil
			}}
			p := map[string]*imtest.Platform{"carrier": w.carrier, "pigeon": w.pigeon}[platform]
			p.Write("b", with("Both.", opened(imtest.File("a.txt", "a"), &n), second), from(kim, "Last."))
			<-begun
			w.stop()
			if got := w.heard(w.ada); got != "" {
				t.Errorf("heard %s", got)
			}
			w.run()
			w.until("all is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Last.") })
			if got := w.heard(w.ada); got != p.Called+": Both. [a.txt] [b.txt]|"+p.Called+": Last." || n.Load() != 2 {
				t.Errorf("heard %s after %d", got, n.Load())
			}
		})
	}
}

// service is what turns recordings into words in these tests: hear answers with a
// status and words.
type service struct {
	hear  atomic.Pointer[func(r *http.Request) (int, string)]
	asked atomic.Int32
	names atomic.Value
	// none says that nobody is connected.
	none atomic.Bool
}

func (w *world) listens(log *slog.Logger) *speech.Service {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if _, _, err := r.FormFile("file"); err != nil {
			return // it is given up while it comes
		}
		w.ears.asked.Add(1)
		w.ears.names.Store(strings.Join(r.MultipartForm.Value["keywords[]"], ", "))
		status, words := (*w.ears.hear.Load())(r)
		rw.WriteHeader(status)
		_, _ = fmt.Fprintf(rw, `{"text":%q}`, words)
	}))
	w.t.Cleanup(srv.Close)
	w.hears(http.StatusOK, "It rains.")
	return speech.New(speech.Options{
		Pool: w.pool, Clock: w.clock, Log: log,
		Access: func(context.Context, string) (llm.Access, error) { return llm.Access{Key: "k", BaseURL: srv.URL}, nil },
		Models: func(context.Context) ([]llm.Target, error) {
			if w.ears.none.Load() {
				return nil, nil
			}
			return llm.Transcribers[1:2], nil
		},
	})
}

func (w *world) hears(status int, words string) {
	fn := func(*http.Request) (int, string) { return status, words }
	w.ears.hear.Store(&fn)
}

const spoken = "OggS and what else there is"

// voice is one that somebody records there.
func voice(text string) im.Incoming {
	f := imtest.File("audio.ogg", spoken)
	f.Voice = true
	return with(text, f)
}

// became says what the user's messages with files say of them.
func (w *world) became(agent uuid.UUID) string {
	w.t.Helper()
	list, _, err := events.Before(w.t.Context(), w.pool, w.home[agent], 0, 100)
	w.must(err)
	var out []string
	for _, e := range list {
		var m events.Message
		w.must(e.Decode(&m))
		for _, f := range m.Files {
			out = append(out, f.Name+": "+f.Voice)
		}
	}
	return strings.Join(out, ", ")
}

func TestAVoiceMessageIsWhatTheUserSays(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	stranger := voice("")
	stranger.From = im.Person{ID: "lee"}
	w.pigeon.Write("p1", from(kim, "First."), voice(""), stranger, with("A song.", imtest.File("song.ogg", spoken)), voice("Below it."), from(kim, "Last."))
	w.until("all is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Last.") })
	if got, want := w.heard(w.ada), "Pigeon: First.|Pigeon: It rains. [audio.ogg]|Pigeon: A song. [song.ogg]|Pigeon: It rains.\n\nBelow it. [audio.ogg]|Pigeon: Last."; got != want {
		t.Errorf("heard %q", got)
	}
	if got := w.became(w.ada); got != "audio.ogg: heard, song.ogg: , audio.ogg: heard" || w.ears.asked.Load() != 2 {
		t.Errorf("%s, after %d", got, w.ears.asked.Load())
	}
	if names := w.ears.names.Load(); names != "Ada, Kim" {
		t.Errorf("with the names %s", names)
	}
	if w.content("audio.ogg") != spoken {
		t.Error("the recording is not kept")
	}
	// Given once more it is known.
	w.pigeon.Again("p1")
	w.pigeon.Write("p1", from(kim, "Hello?"))
	w.until("more", func() bool { return strings.HasSuffix(w.heard(w.ada), "Hello?") })
	if w.ears.asked.Load() != 2 {
		t.Error("it was sent to the service again")
	}
	if strings.Contains(w.log.String(), "rains") {
		t.Error("the log has what was said")
	}
}

// Whose voice it is does not matter: one that was forwarded is turned into words as
// well. Whether one of the two said it first is told by the account, not by a name.
func TestForwardedMessages(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	forward := func(m im.Incoming, o im.Origin) im.Incoming {
		m.Forwarded = &o
		return m
	}
	w.pigeon.Write("p1", forward(voice(""), im.Origin{Account: "lee", Kind: events.OriginPerson, Name: "Lee"}), forward(with("", imtest.File("song.ogg", spoken)), im.Origin{Name: "Kim"}),
		forward(from(kim, "My own."), im.Origin{Account: "kim", Name: "Kim"}), forward(from(kim, "Hers."), im.Origin{Account: "p1", Name: "p1’s"}), forward(from(kim, "Whose?"), im.Origin{}), from(kim, "Last."))
	w.until("all is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Last.") })
	if got := w.heard(w.ada); got != "Pigeon: It rains. [audio.ogg]|Pigeon:  [song.ogg]|Pigeon: My own.|Pigeon: Hers.|Pigeon: Whose?|Pigeon: Last." {
		t.Errorf("heard %q", got)
	}
	list, _, err := events.Before(t.Context(), w.pool, w.home[w.ada], 0, 100)
	w.must(err)
	var got []string
	for _, e := range list {
		var m events.Message
		w.must(e.Decode(&m))
		if m.ForwardedFrom != nil {
			got = append(got, fmt.Sprintf("%s:%s", m.ForwardedFrom.By, m.ForwardedFrom.Name))
		}
	}
	if want := ":Lee :Kim user:Kim agent:p1’s :"; strings.Join(got, " ") != want {
		t.Errorf("from %q, not %q", got, want)
	}
}

func TestAVoiceMessageWithoutWords(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	send := func(want string) {
		t.Helper()
		before := w.became(w.ada)
		w.pigeon.Write("p1", voice(""), from(kim, "Next."))
		w.passes(time.Second, "it is heard", func() bool { return w.became(w.ada) != before && strings.HasSuffix(w.heard(w.ada), "Next.") })
		if got := strings.TrimPrefix(strings.TrimPrefix(w.became(w.ada), before), ", "); got != "audio.ogg: "+want {
			t.Errorf("%s, not %s", got, want)
		}
	}
	w.hears(http.StatusOK, "")
	send("silent")
	w.hears(http.StatusUnauthorized, "")
	send("auth")
	w.hears(http.StatusServiceUnavailable, "")
	send("unavailable")
	w.ears.none.Store(true)
	send("not_connected")
	if got := w.heard(w.ada); strings.Count(got, "Pigeon:  [audio.ogg]|Pigeon: Next.") != 4 {
		t.Errorf("heard %q", got)
	}
	if n, sent := w.ears.asked.Load(), w.pigeon.Sent("p1"); n != 4 || len(sent) != 0 {
		t.Errorf("asked %d times, the user is told %+v", n, sent)
	}
}

// A core that is killed while the service listens asks it again, and there is one
// message.
func TestKilledWhileItListens(t *testing.T) {
	for _, platform := range []string{"carrier", "pigeon"} {
		t.Run(platform, func(t *testing.T) {
			w := newWorld(t)
			w.connect(w.ada, platform, "b", &kim)
			begun := make(chan struct{}, 1)
			hangs := func(r *http.Request) (int, string) {
				begun <- struct{}{}
				<-r.Context().Done()
				return http.StatusOK, "Too late."
			}
			w.ears.hear.Store(&hangs)
			p := map[string]*imtest.Platform{"carrier": w.carrier, "pigeon": w.pigeon}[platform]
			p.Write("b", voice(""), from(kim, "Last."))
			<-begun
			w.stop()
			if got := w.heard(w.ada); got != "" {
				t.Errorf("heard %s", got)
			}
			w.hears(http.StatusOK, "It rains.")
			w.run()
			w.until("all is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Last.") })
			if got := w.heard(w.ada); got != p.Called+": It rains. [audio.ogg]|"+p.Called+": Last." {
				t.Errorf("heard %s", got)
			}
		})
	}
}

type readers func([]byte) (int, error)

func (r readers) Read(p []byte) (int, error) { return r(p) }

// While the storage is away what came waits, in its order, but not for ever.
func TestTheStorageIsAway(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	var n atomic.Int32
	w.away.Store(true)
	w.carrier.Write("c1", from(kim, "one"), with("two", opened(imtest.File("a.txt", "a"), &n)), from(kim, "three"))
	w.passes(500*time.Millisecond, "three tries", func() bool { return n.Load() >= 3 })
	if got := w.heard(w.ada); got != "Carrier: one" {
		t.Errorf("heard %s", got)
	}
	w.away.Store(false)
	w.passes(500*time.Millisecond, "it is back", func() bool { return w.heard(w.ada) == "Carrier: one|Carrier: two [a.txt]|Carrier: three" })
	if got := w.carrier.Sent("c1"); len(got) != 0 {
		t.Errorf("told %+v", got)
	}

	w.away.Store(true)
	n.Store(0)
	began := w.clock.Now()
	w.carrier.Write("c1", with("four", opened(imtest.File("b.txt", "b"), &n)), from(kim, "five"))
	w.passes(time.Second, "it is given up", func() bool { return strings.HasSuffix(w.heard(w.ada), "three|Carrier: five") })
	// The last bit of time goes by before it is noticed.
	if took := w.clock.Now().Sub(began); took < 2*time.Minute || n.Load() < 4 || n.Load() > 10 {
		t.Errorf("after %s and %d tries", took, n.Load())
	}
	w.until("it is told", func() bool { return len(w.carrier.Sent("c1")) == 1 })
	if got := w.carrier.Sent("c1")[0].Text; !strings.Contains(got, "send it again") {
		t.Errorf("told %s", got)
	}
}

// One that is slow comes in, however long that takes; one that stands still is
// broken off, and tried again.
func TestAFileThatStandsStill(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	waits, step := make(chan struct{}), make(chan struct{})
	slow := im.Attachment{Name: "slow", Open: func(ctx context.Context) (io.ReadCloser, int64, error) {
		left := 10
		return io.NopCloser(readers(func(p []byte) (int, error) {
			select {
			case waits <- struct{}{}:
				<-step
			case <-ctx.Done():
				return 0, ctx.Err()
			}
			if left == 0 {
				return 0, io.EOF
			}
			left--
			p[0] = 'a'
			return 1, nil
		})), -1, nil
	}}
	w.pigeon.Write("p1", with("", slow))
	for range 11 {
		<-waits
		w.clock.Advance(50 * time.Second)
		step <- struct{}{}
	}
	w.until("it is heard", func() bool { return w.heard(w.ada) == "Pigeon:  [slow]" })
	if got := w.content("slow"); got != "aaaaaaaaaa" {
		t.Errorf("it is %q", got)
	}

	var n atomic.Int32
	still := opened(im.Attachment{Name: "still", Open: func(ctx context.Context) (io.ReadCloser, int64, error) {
		if n.Load() > 1 {
			return io.NopCloser(strings.NewReader("b")), 1, nil
		}
		return io.NopCloser(readers(func([]byte) (int, error) { <-ctx.Done(); return 0, ctx.Err() })), 1, nil
	}}, &n)
	began := w.clock.Now()
	w.pigeon.Write("p1", with("", still))
	w.passes(time.Second, "it comes after all", func() bool { return strings.HasSuffix(w.heard(w.ada), "[still]") })
	if took := w.clock.Now().Sub(began); took < time.Minute || n.Load() != 2 {
		t.Errorf("after %s and %d tries", took, n.Load())
	}
	if !strings.Contains(w.log.String(), "nothing of the file moved any more") {
		t.Error("the log does not say why")
	}

	// One that never moves again is not waited for either.
	n.Store(0)
	never := opened(im.Attachment{Open: func(ctx context.Context) (io.ReadCloser, int64, error) { <-ctx.Done(); return nil, 0, ctx.Err() }}, &n)
	w.pigeon.Write("p1", with("", never), from(kim, "Go on."))
	w.passes(time.Second, "it goes on", func() bool { return strings.HasSuffix(w.heard(w.ada), "Go on.") })
	if n.Load() < 2 || n.Load() > 3 {
		t.Errorf("%d tries", n.Load())
	}
}

// Everything an agent sends goes in its order, each file by itself, and only what
// is too big is named.
func TestFilesAreSent(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	png := string(tests3.PNG(6, 4))
	big := strings.Repeat("a", 101)
	w.sends(w.ada, "Here.", w.file("cat.png", png), w.file("big.txt", big), w.file("plan.txt", "the plan"))
	w.sends(w.ada, "", w.file("only.txt", "alone"))
	w.sends(w.ada, "After.")
	w.until("all of it is sent", func() bool { return w.count("im_outgoing WHERE state <> 'sent'") == 0 })
	var got []string
	for _, m := range w.pigeon.Sent("p1") {
		if m.File == nil {
			got = append(got, m.Text)
			continue
		}
		if m.To != "kim" || m.Text != "" || m.System || (m.File.Name == "cat.png") != (m.File.Type == "image/png" && m.File.Width == 6 && m.File.Height == 4) {
			t.Errorf("%+v", m)
		}
		got = append(got, m.File.Name+"="+w.pigeon.Content("p1", m))
	}
	if want := []string{"Here.", "cat.png=" + png, "plan.txt=the plan", "Sent by Ada, to be seen in Letterati on the web: big.txt", "only.txt=alone", "After."}; !slices.Equal(got, want) {
		t.Errorf("sent %q", got)
	}
}

// Nothing is taken back when some of it did not arrive. The page and the agent
// learn of each file by its name, and once of the words.
func TestSomeOfItDoesNotArrive(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	yes, no := im.Answer{Outcome: im.Sent}, im.Answer{Outcome: im.Refused, Detail: "Not that."}
	w.carrier.Answer(yes, yes, no, yes)
	w.sends(w.ada, "Three.", w.file("a.txt", "a"), w.file("b.txt", "b"), w.file("c.txt", "c"))
	w.until("all is tried", func() bool { return w.count("im_outgoing WHERE state IN ('waiting', 'sending')") == 0 })
	if got := w.undelivered(w.ada); got != "b.txt: rejected Not that." || len(w.carrier.Sent("c1")) != 3 {
		t.Errorf("%s, sent %+v", got, w.carrier.Sent("c1"))
	}
	if got := w.told(w.ada); len(got) != 2 || got[1].What != events.IMNotArrived || got[1].File != "b.txt" || got[1].Text != "" || got[1].Reason != im.ReasonRejected {
		t.Errorf("told %+v", got)
	}
	// Nobody knows of one, and another is not in the storage any more.
	lost, there := w.file("lost.txt", "x"), w.file("there.txt", "y")
	w.exec("UPDATE files SET id = $1 WHERE id = $2", uuid.Max, lost.ID)
	lost.ID = uuid.Max
	w.carrier.Answer(no, no, im.Answer{})
	w.sends(w.ada, strings.Repeat("word ", 7)+"\n\n"+strings.Repeat("more ", 7), lost, there)
	w.until("all is tried", func() bool { return w.count("im_outgoing WHERE state IN ('waiting', 'sending')") == 0 })
	if got := w.undelivered(w.ada); got != "rejected Not that.|lost.txt: gone|there.txt: unknown|b.txt: rejected Not that." {
		t.Error(got)
	}
	if got := w.told(w.ada); len(got) != 5 || got[2].File != "" || got[3].File != "lost.txt" || got[4].File != "there.txt" {
		t.Errorf("told %+v", got)
	}
}

// While a file cannot be sent it is tried again, and counts as on its way.
func TestAFileIsSentLater(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	f := w.file("a.txt", "a")
	w.away.Store(true)
	w.sends(w.ada, "Here.", f)
	w.until("a try", func() bool { return w.carrier.Tried() == 2 && w.count("im_outgoing WHERE state = 'waiting'") == 1 })
	if got := w.undelivered(w.ada); got != "a.txt:" {
		t.Errorf("%q", got)
	}
	w.away.Store(false)
	w.passes(500*time.Millisecond, "it is sent", func() bool { return len(w.carrier.Sent("c1")) == 2 && w.undelivered(w.ada) == "" })

	// One that stands still is broken off, and one that is on its way when the core
	// stops: neither has arrived.
	var held atomic.Int32
	w.stop()
	w.carrier.Hold = func(ctx context.Context) {
		if held.Add(1) <= 2 {
			<-ctx.Done()
		}
	}
	w.run()
	w.sends(w.ada, "", w.file("b.txt", "b"))
	w.passes(time.Second, "it is tried again", func() bool { return held.Load() == 2 })
	w.stop()
	if n := w.count("im_outgoing WHERE state = 'waiting' AND asked_at IS NULL"); n != 1 || len(w.carrier.Sent("c1")) != 2 {
		t.Errorf("%d wait", n)
	}
	w.run()
	w.passes(time.Second, "it is sent", func() bool { return len(w.carrier.Sent("c1")) == 3 && w.undelivered(w.ada) == "" })
}

// A core that was killed while it sent a file does what it does with words.
func TestKilledWhileAFileWasSent(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.bea, "pigeon", "p1", &kim)
	w.stop()
	w.sends(w.ada, "", w.file("a.txt", "a"))
	w.sends(w.bea, "", w.file("b.txt", "b"))
	w.exec("UPDATE im_outgoing SET state = 'sending', tries = 1, asked_at = $1", w.clock.Now())
	w.run()
	w.passes(time.Second, "both are over", func() bool {
		return w.undelivered(w.ada) == "a.txt: unknown" && w.undelivered(w.bea) == "" && len(w.pigeon.Sent("p1")) == 1
	})
	if len(w.carrier.Sent("c1")) != 0 {
		t.Error("it may be there twice")
	}
}
