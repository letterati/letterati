package wake_test

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/imtest"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/tests3"
	"github.com/letterati/letterati/internal/vault"
)

// messaging is a house with two platforms.
type messaging struct {
	*house
	carrier, pigeon *imtest.Platform
	// atTheWeb says that the user is at a page while an agent thinks.
	atTheWeb atomic.Bool
	// page is one of the user's that shows a private chat, and looks counts its reports.
	page  uuid.UUID
	looks int64
}

// present has a page say that the user did something there just now.
func (m *messaging) present() {
	m.pages.Report(presence.Report{Page: uuid.New(), Number: 1, Visible: true, Uses: 1})
}

var there = im.Person{ID: "kim", Name: "Kim", Handle: "kim_k"}

func newMessaging(t *testing.T, names ...string) *messaging {
	t.Helper()
	return newHouse(t, names...).messaging()
}

// messaging starts the core again with two platforms.
func (h *house) messaging() *messaging {
	h.t.Helper()
	h.stop()
	m := &messaging{house: h, page: uuid.New()}
	m.carrier, m.pigeon = imtest.Two()
	h.adapters = map[string]im.Adapter{"carrier": m.carrier, "pigeon": m.pigeon}
	var err error
	if h.secrets, err = vault.Open(filepath.Join(h.t.TempDir(), "key"), slog.New(slog.DiscardHandler)); err != nil {
		h.t.Fatal(err)
	}
	m.before = func(context.Context, string, llm.Request) error {
		if m.atTheWeb.Load() {
			m.present()
		}
		return nil
	}
	h.run()
	m.undisturbed()
	return m
}

// connect gives an agent a bot that is called as it is. Whoever it is paired with
// from the start has been told so by then, and that is left out of what was sent.
func (m *messaging) connect(name, platform string, peer *im.Person) {
	m.t.Helper()
	if err := m.im.Connect(m.t.Context(), m.ids[name], im.Bot{Platform: platform, Account: name, Name: name, Credential: []byte("secret")}, peer); err != nil {
		m.t.Fatal(err)
	}
	if peer == nil {
		return
	}
	p := map[string]*imtest.Platform{"carrier": m.carrier, "pigeon": m.pigeon}[platform]
	m.until("they are told", func() bool { return p.Greeted(name) })
	m.until("it is written down", func() bool {
		return m.count("SELECT count(*) FROM im_outgoing WHERE key LIKE 'im:paired:%' AND state <> 'sent'") == 0
	})
	if _, err := m.pool.Exec(m.t.Context(), "DELETE FROM im_outgoing WHERE key LIKE 'im:paired:%'"); err != nil {
		m.t.Fatal(err)
	}
}

func incoming(id, text string) im.Incoming {
	return im.Incoming{ID: id, From: there, Text: text, At: start}
}

func sent(all []im.Outgoing) string {
	var out []string
	for _, one := range all {
		out = append(out, one.Text)
	}
	return strings.Join(out, "|")
}

func TestATalkOnAPlatform(t *testing.T) {
	m := newMessaging(t, "Ada", "Bea")
	m.mind("Ada", "home: Hello from afar.", say("Hello yourself."))
	m.mind("Ada", "home: On the web.", say("On the web as well."))
	m.mind("Bea", "home: Hello from afar.", say("I am Bea."))
	m.tells(m.home("Ada").Conversation, "Good morning.")
	m.passed()
	m.connect("Ada", "carrier", nil)
	m.connect("Bea", "carrier", &there)
	secret, _, _, err := m.im.Link(t.Context(), m.ids["Ada"], "carrier")
	if err != nil {
		t.Fatal(err)
	}
	before := len(m.asked("Ada"))
	m.carrier.Write("Ada", im.Incoming{From: there, Secret: secret})
	m.until("Ada is paired", func() bool { return len(m.carrier.Sent("Ada")) == 1 })
	if m.count("SELECT count(*) FROM pending_wakes") != 0 {
		t.Error("it is a reason to wake")
	}
	m.carrier.Write("Ada", incoming("1", "Hello from afar."))
	m.carrier.Write("Bea", incoming("1", "Hello from afar."))
	m.until("both hear", func() bool { return m.count("SELECT count(*) FROM pending_wakes") == 2 })
	m.passed()
	m.until("both answer there", func() bool {
		return strings.HasSuffix(sent(m.carrier.Sent("Ada")), "|Hello yourself.") && sent(m.carrier.Sent("Bea")) == "I am Bea."
	})
	asked := m.asked("Ada")[before:]
	if len(asked) != 2 {
		t.Fatalf("asked %d times", len(asked))
	}
	got := all(asked[0])
	for _, want := range []string{
		"You have a bot on Carrier now, Ada, so that Kim can talk with you there too.", "Kim is now paired with your bot Ada on Carrier, by the account Kim (@kim_k)", "Kim, on Carrier]\nHello from afar.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("she does not read %q in %s", want, got)
		}
	}
	if got := last(asked[1]); !strings.HasPrefix(got, "Said. It is being sent to Kim on Carrier, and stands on the web as well. Do not say it again") {
		t.Errorf("told %q", got)
	}
	// What she was shown before is as it was, so that it need not be read anew.
	if first := m.asked("Ada")[before-1]; first.System != asked[0].System || first.CacheKey != asked[0].CacheKey {
		t.Error("another context began")
	}
	m.atTheWeb.Store(true)
	m.tells(m.home("Ada").Conversation, "On the web.")
	m.passed()
	if got := last(m.asked("Ada")[len(m.asked("Ada"))-1]); !strings.HasPrefix(got, "Said, on the web only, since Kim is there now.") {
		t.Errorf("told %q", got)
	}
	if got := m.talk(m.home("Ada").Conversation); got != "Kim: Good morning.|Kim: Hello from afar.|Ada: Hello yourself.|Kim: On the web.|Ada: On the web as well." {
		t.Errorf("on the web %s", got)
	}
	if got := sent(m.carrier.Sent("Ada")); strings.Contains(got, "web as well") {
		t.Errorf("sent %s", got)
	}
}

// Several messages of one call arrive one by one and in their order, on the web and on
// the platform, and are said again only as a whole.
func TestSeveralMessagesAtOnce(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	several := func(texts ...string) llm.ToolCall { return call("say", map[string]any{"text": texts}) }
	m.mind("Ada", "home: Tell me.", several("One.", " ", "Two\nlines.", "Three."), several("One.", "Two\nlines.", "Three."), note(nil, "- Kim asks."), several("Three.", "Four."), several(" "))
	m.carrier.Write("Ada", incoming("1", "Tell me."))
	m.until("she hears", func() bool { return m.count("SELECT count(*) FROM pending_wakes") == 1 })
	m.passed()
	m.until("all is sent", func() bool { return m.count("SELECT count(*) FROM im_outgoing WHERE state <> 'sent'") == 0 })
	if got := sent(m.carrier.Sent("Ada")); got != "One.|Two\nlines.|Three.|Three.|Four." {
		t.Errorf("sent %q", got)
	}
	if got := m.talk(m.home("Ada").Conversation); got != "Kim: Tell me.|Ada: One.|Ada: Two\nlines.|Ada: Three.|Ada: Three.|Ada: Four." {
		t.Errorf("on the web %q", got)
	}
	var results []string
	for _, one := range latest(m.asked("Ada")).Messages {
		if one.Result != nil {
			results = append(results, one.Result.Text)
		}
	}
	for i, want := range []string{"Said.", "Not said again", "", "Said.", "Nothing was said: text is empty"} {
		if i >= len(results) || !strings.HasPrefix(results[i], want) {
			t.Fatalf("told %q", results)
		}
	}
}

// Files get to a platform and from it. Of one that it does not take the user
// learns there that it is on the web, and the agent that this is all.
func TestFilesOnAPlatform(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.Attach()
	w.gives("Ada", space.Authorized)
	w.Machine.Root("echo one > " + w.Machine.Home + "/a.txt; head -c 101 /dev/zero > " + w.Machine.Home + "/b.txt")
	m := w.messaging()
	m.connect("Ada", "pigeon", &there)
	home := m.home("Ada").Conversation
	const line = "Sent by Ada, to be seen in Letterati on the web: b.txt"
	const only = " Pigeon does not take “b.txt”: that is on the web only, and Letterati says so there."
	hears := func(asked, text string, files []string, ask func(), wantSent, wantTold string) {
		t.Helper()
		before := len(m.pigeon.Sent("Ada"))
		m.mind("Ada", "home: "+asked, sayWith(text, files...))
		ask()
		m.until("she hears", func() bool { return m.count("SELECT count(*) FROM pending_wakes") == 1 })
		m.passed()
		m.until("it is sent", func() bool { return m.count("SELECT count(*) FROM im_outgoing WHERE state <> 'sent'") == 0 })
		got := ""
		for _, one := range m.pigeon.Sent("Ada")[before:] {
			if got += one.Text + "|"; one.File != nil {
				got += one.File.Name + "=" + m.pigeon.Content("Ada", one)
			}
		}
		if got != wantSent {
			t.Errorf("%s: sent %s", asked, got)
		}
		if got := last(latest(m.asked("Ada"))); !strings.HasPrefix(got, wantTold+" Do not say it again") {
			t.Errorf("%s: told %q", asked, got)
		}
	}
	pigeon := func(asked string) func() { return func() { m.pigeon.Write("Ada", incoming(asked, asked)) } }
	web := func(asked string) func() { return func() { m.tells(home, asked) } }
	both := []string{"a.txt", "b.txt"}
	hears("Send them.", "Here they are.", both, pigeon("Send them."), "Here they are.||a.txt=one\n"+line+"|", "Said. It is being sent to Kim on Pigeon, and stands on the web as well."+only)
	hears("Without a word.", "", both[:1], pigeon("Without a word."), "|a.txt=one\n", "Said. It is being sent to Kim on Pigeon, and stands on the web as well.")
	hears("I am off.", "", both[1:], web("I am off."), line+"|", "Said. Since Kim is not at the web now, it is being sent to Pigeon too."+only)
	m.atTheWeb.Store(true)
	hears("I am here.", "", both, web("I am here."), "", "Said, on the web only, since Kim is there now.")
	if got := m.sent(home); got != "a.txt,b.txt|a.txt|b.txt|a.txt,b.txt" {
		t.Errorf("on the web %s", got)
	}

	// One of the user's comes with what they wrote, as one from the web does.
	m.mind("Ada", "home: Look.", say("I see."))
	one := incoming("picture", "Look.")
	one.Files = []im.Attachment{imtest.File("", string(tests3.PNG(6, 4)))}
	m.pigeon.Write("Ada", one)
	m.until("she hears", func() bool { return m.count("SELECT count(*) FROM pending_wakes") == 1 })
	m.passed()
	n := len(m.asked("Ada")) - 2
	if got := all(m.asked("Ada")[n]); !strings.Contains(got, "Kim, on Pigeon") || !strings.Contains(got, "picture.png") {
		t.Errorf("she reads %s", got)
	}
}

// A context that begins later tells how things stand then, and what is said in
// rooms goes nowhere.
func TestAContextTellsWhereElseToTalk(t *testing.T) {
	m := newMessaging(t, "Ada", "Bea")
	m.connect("Ada", "carrier", &there)
	m.connect("Ada", "pigeon", nil)
	m.mind("Ada", "room: Which colour?", sayTo("Blue."))
	room := m.open("Which colour?", "Ada", "Bea")
	m.passed()
	if got := m.talk(room); got != "Kim: Which colour?|Ada: Blue." || len(m.carrier.Sent("Ada")) != 0 {
		t.Errorf("%s, sent %+v", got, m.carrier.Sent("Ada"))
	}
	if asked := m.asked("Ada"); strings.Contains(asked[len(asked)-1].System, "Carrier") {
		t.Error("the room speaks of it")
	}
	// Another language is another context.
	if err := m.agents.SetLanguage(t.Context(), m.ids["Ada"], "zh-Hans"); err != nil {
		t.Fatal(err)
	}
	m.tells(m.home("Ada").Conversation, "在吗？")
	m.passed()
	asked := m.asked("Ada")
	got := asked[len(asked)-1].System
	for _, want := range []string{"# 网页以外", "- Carrier：你的 bot 是 Ada，已经和Kim配对，用的账号是 Kim (@kim_k)。", "- Pigeon：你的 bot 是 Ada，Kim还没有和它配对，两边的话都过不去。"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	// It is Ada's alone.
	m.tells(m.home("Bea").Conversation, "Are you there?")
	m.passed()
	if bea := m.asked("Bea"); !strings.Contains(bea[len(bea)-1].System, "You are") || strings.Contains(bea[len(bea)-1].System, "Carrier") {
		t.Errorf("Bea, who has no account, begins with %s", bea[len(bea)-1].System)
	}
}

func TestTroubleIsToldOnceOnThePlatform(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	var broken atomic.Bool
	broken.Store(true)
	m.before = func(context.Context, string, llm.Request) error {
		if broken.Load() {
			return &llm.Error{Kind: llm.KindLimit, Provider: "openai"}
		}
		return nil
	}
	fails := func(n int) func() bool {
		return func() bool {
			m.clock.Advance(time.Minute)
			return len(m.asked("Ada")) >= n
		}
	}
	// On the web the page shows it.
	n := len(m.asked("Ada"))
	m.tells(m.home("Ada").Conversation, "Hello?")
	m.until("two tries", fails(n+2))
	if got := m.carrier.Sent("Ada"); len(got) != 0 {
		t.Errorf("told %+v", got)
	}
	noted := func(where string) int {
		return m.count("SELECT count(*) FROM notices n LEFT JOIN im_outgoing o ON o.id = n.outgoing_id WHERE n.kind = 'unanswered' AND n.details->>'error' = 'limit' AND n.details->>'error_id' <> '' AND n.agent_id IS NOT NULL AND " + where)
	}
	m.until("the user can read of it", func() bool { return noted("n.count > 1 AND o.id IS NULL") == 1 })
	m.mind("Ada", "home: Is anybody there?", say("Here I am."))
	m.carrier.Write("Ada", incoming("1", "Is anybody there?"))
	m.until("it is told", func() bool { m.clock.Advance(time.Minute); return len(m.carrier.Sent("Ada")) == 1 })
	n = len(m.asked("Ada"))
	m.until("three more tries", fails(n+3))
	if got := m.carrier.Sent("Ada"); len(got) != 1 || !got[0].System || !strings.Contains(got[0].Text, "used up") {
		t.Errorf("told %+v", got)
	}
	if noted("o.state = 'sent' AND n.platform_name = 'Carrier'") != 1 {
		t.Error("nobody can read that it was told")
	}
	broken.Store(false)
	m.until("she answers", func() bool { m.clock.Advance(time.Minute); return len(m.carrier.Sent("Ada")) == 2 })
	m.passed()
	broken.Store(true)
	m.carrier.Write("Ada", incoming("2", "And now?"))
	m.until("another trouble is told", func() bool { m.clock.Advance(time.Minute); return len(m.carrier.Sent("Ada")) == 3 })
}

// Passing on that does not stop is told the user, once for each time that it begins.
func TestPassingWithoutEndIsToldOnce(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	pass := make([]llm.ToolCall, rooms.MostPasses+1)
	for i := range pass {
		pass[i] = call("pass_on", map[string]any{"text": "And now?"})
	}
	m.mind("Ada", "room: Go on.", pass...)
	room := m.open("Wait.", "Ada")
	m.passed()
	rounds := func(n int) {
		for range n {
			m.tells(room, "Go on.")
			m.passed()
			m.clock.Advance(8 * time.Minute)
		}
	}
	told := func(want int) {
		t.Helper()
		m.passed()
		if got := m.count("SELECT count(*) FROM im_outgoing WHERE key LIKE 'im:passing:%'"); got != want {
			t.Fatalf("told %d times, not %d", got, want)
		}
	}
	rounds(4)
	told(0)
	if got := m.count("SELECT sum(count) FROM notices WHERE kind = 'passing' AND outgoing_id IS NULL"); got < 4 {
		t.Errorf("%d are written down", got)
	}
	rounds(3)
	told(1)
	m.until("it is sent", func() bool { return len(m.carrier.Sent("Ada")) == 1 })
	if got := m.carrier.Sent("Ada")[0]; !got.System || !strings.Contains(got.Text, "over half an hour") {
		t.Errorf("told %+v", got)
	}
	if got := m.count("SELECT count(*) FROM notices n JOIN im_outgoing o ON o.id = n.outgoing_id WHERE n.kind = 'passing' AND n.platform_name = 'Carrier'"); got != 1 {
		t.Errorf("%d say that it was told", got)
	}
	m.clock.Advance(10 * time.Minute)
	rounds(4)
	told(1)
	rounds(1)
	told(2)
}

func TestWhatDidNotArriveIsTold(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	m.carrier.Answer(im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked})
	m.mind("Ada", "home: Hello.", say("Hello yourself."))
	m.carrier.Write("Ada", incoming("1", "Hello."))
	m.until("it is refused", func() bool {
		m.clock.Advance(time.Second)
		return m.count("SELECT count(*) FROM events WHERE payload->>'what' = 'not_arrived'") == 1
	})
	m.passed()
	n := len(m.asked("Ada"))
	m.tells(m.home("Ada").Conversation, "Are you there?")
	m.passed()
	if got := all(m.asked("Ada")[n]); !strings.Contains(got, "Something you said did not get to Carrier, or not all of it: “Hello yourself.”. The bot is blocked there") {
		t.Errorf("she reads %s", got)
	}
}

// cutter ends a core right after some transaction of its own: from then on
// nothing it does reaches the database, though what it sends is sent.
type cutter struct {
	left atomic.Int32
	gone atomic.Bool
}

func (c *cutter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if c.gone.Load() {
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		return ctx
	}
	return context.WithValue(ctx, tracedKey{}, d.SQL)
}

func (c *cutter) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	sql, _ := ctx.Value(tracedKey{}).(string)
	// What says that a message is on its way is a transaction of one statement.
	if (strings.EqualFold(sql, "commit") || strings.Contains(sql, "name: BeginOutgoing ")) && c.left.Add(-1) == 0 {
		c.gone.Store(true)
	}
}

// dies ends a core that was cut off. What it is sending goes out, and it cannot say
// so any more.
func (m *messaging) dies() {
	m.t.Helper()
	over := make(chan struct{})
	go func() { m.stop(); close(over) }()
	m.until("the end of the core", func() bool {
		m.clock.Advance(time.Second)
		select {
		case <-over:
			return true
		default:
			return false
		}
	})
}

// A core may be killed after any of its transactions, while it takes in what the
// user says on a platform, answers, and sends that. All is heard once and said
// once. It is sent once where the platform can tell; where it cannot, it is sent
// once at most, and what may be lost is marked.
func TestACoreIsKilledWhileItReceivesAndSends(t *testing.T) {
	t.Parallel()
	const kills = 40
	var survived, lost atomic.Int32
	// Which transaction is the first, the second and so on differs from run to run.
	// So the last core is killed for certain while what an agent said is on its way,
	// to the platform that cannot tell what is sent again.
	for n := range int32(kills + 1) {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			m := newMessaging(t, "Ada", "Bea")
			platforms := map[string]*imtest.Platform{"Ada": m.carrier, "Bea": m.pigeon}
			m.connect("Ada", "carrier", &there)
			m.connect("Bea", "pigeon", nil)
			secret, _, _, err := m.im.Link(t.Context(), m.ids["Bea"], "pigeon")
			if err != nil {
				t.Fatal(err)
			}
			m.stop()
			m.pigeon.Limit.Text = 40 // so that both send in parts
			says := func(name string) string {
				return "three " + name + ", and some more\n\nfour " + name + ", and some more"
			}
			m.pigeon.Write("Bea", im.Incoming{ID: "0", From: there, Secret: secret})
			for name, p := range platforms {
				m.mind(name, "home: two", say(says(name)))
				p.Write(name, incoming("1", "one"), incoming("2", "two"), im.Incoming{ID: "3", From: there, Other: true})
			}
			c := &cutter{}
			if n < kills {
				c.left.Store(n + 1)
			} else {
				m.carrier.Sending = func(o im.Outgoing) {
					if strings.Contains(o.Text, "three") {
						c.gone.Store(true)
					}
				}
			}
			cfg := m.pool.Config()
			cfg.ConnConfig.Tracer = c
			core, err := pgxpool.NewWithConfig(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			done := func() bool {
				return m.count("SELECT count(*) FROM events WHERE kind = 'message' AND payload->>'text' LIKE 'three%'") == 2 &&
					m.count("SELECT count(*) FROM im_outgoing WHERE state IN ('waiting', 'sending')") == 0 && m.count("SELECT count(*) FROM pending_wakes") == 0
			}
			m.core = core
			m.run()
			m.until("the end, or a kill", func() bool { m.clock.Advance(100 * time.Millisecond); return c.gone.Load() || done() })
			if !c.gone.Load() {
				survived.Add(1)
			}
			m.dies()
			core.Close()
			m.core = nil
			m.pigeon.Again("Bea")
			m.run()
			m.until("all is done", func() bool { m.clock.Advance(100 * time.Millisecond); return done() })
			for name, p := range platforms {
				if got, want := m.talk(m.home(name).Conversation), "Kim: one|Kim: two|"+name+": "+says(name); got != want {
					t.Errorf("%s: %s", name, got)
				}
				got := sent(p.Sent(name))
				if n := strings.Count(got, "not passed on"); n > 1 || n == 0 && name == "Bea" {
					t.Errorf("%s: said %d times that it cannot take that", name, n)
				}
				bad, err := m.im.Undelivered(t.Context(), m.home(name).Conversation)
				if err != nil {
					t.Fatal(err)
				}
				for _, word := range []string{"three", "four"} {
					if n := strings.Count(got, word); n > 1 || n == 0 && len(bad) == 0 {
						t.Errorf("%s: %q was sent %d times", name, word, n)
					}
				}
				if name == "Bea" && (len(bad) > 0 || strings.Count(got, "Paired with") != 1 || strings.Index(got, "three") > strings.Index(got, "four")) {
					t.Errorf("Bea: %s, %+v", got, bad)
				}
				if len(bad) > 1 || len(bad) == 1 && bad[0].Reason != im.ReasonUnknown {
					t.Errorf("%s: %+v", name, bad)
				}
				lost.Add(int32(len(bad))) //nolint:gosec // one at most
				told := m.count("SELECT count(*) FROM events WHERE payload->>'what' = 'not_arrived' AND author_id = '" + m.home(name).Member.String() + "'")
				if told != len(bad) {
					t.Errorf("%s was told %d times of %+v", name, told, bad)
				}
			}
		})
	}
	t.Cleanup(func() {
		if survived.Load() == 0 {
			t.Errorf("there are more than %d transactions", kills)
		}
		if lost.Load() == 0 {
			t.Error("none was killed while it was sending")
		}
	})
}
