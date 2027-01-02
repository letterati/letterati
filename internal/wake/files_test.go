package wake_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/tests3"
)

func (h *house) stores(name string, what []byte) events.File {
	h.t.Helper()
	f, err := h.files.Take(h.t.Context(), name, int64(len(what)), bytes.NewReader(what))
	if err != nil {
		h.t.Fatal(err)
	}
	return f
}

// shows tells something with files, and waits until everybody rests.
func (h *house) shows(room uuid.UUID, text string, fs ...events.File) {
	h.t.Helper()
	m := agents.Said{Conversation: room, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai"}
	for _, f := range fs {
		m.Files = append(m.Files, f.ID)
	}
	if err := h.agents.Say(h.t.Context(), m); err != nil {
		h.t.Fatal(err)
	}
	h.passed()
}

// sent are the names of the files that were said in a conversation, a list for
// each message that has any.
func (h *house) sent(room uuid.UUID) string {
	h.t.Helper()
	list, _, err := events.Before(h.t.Context(), h.pool, room, 0, 100)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		var m events.Message
		if e.Kind == events.KindMessage {
			if err := e.Decode(&m); err != nil {
				h.t.Fatal(err)
			}
		}
		var names []string
		for _, f := range m.Files {
			names = append(names, f.Name)
		}
		if names != nil {
			out = append(out, strings.Join(names, ","))
		}
	}
	return strings.Join(out, "|")
}

// pictures are those a request shows, all with what is in them.
func pictures(t *testing.T, req llm.Request) []string {
	t.Helper()
	var out []string
	for _, m := range req.Messages {
		for _, p := range m.Pictures {
			if len(p.Data) == 0 || len(p.Data) != p.Size {
				t.Errorf("%d bytes of a picture of %d", len(p.Data), p.Size)
			}
			out = append(out, p.ID)
		}
	}
	return out
}

// sayWith says something with files of the Space.
func sayWith(text string, files ...string) llm.ToolCall {
	there := make([]string, len(files))
	for i, f := range files {
		there[i] = "Test:" + f
	}
	return call("say", map[string]any{"text": text, "files": there})
}

func TestAnAgentSeesPictures(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	home := h.home("Ada").Conversation
	cat, plan := h.stores("cat.png", tests3.PNG(60, 40)), h.stores("plan.txt", []byte("the plan"))
	h.shows(home, "", cat, plan)
	seen := latest(h.asked("Ada"))
	if got := last(seen); got != fmt.Sprintf("<message time=\"2026-12-23 Wed 17:00\" from=\"Kim\">\n<file id=\"file_%d\" name=\"cat.png\" kind=\"picture\" pixels=\"60 × 40\" size=\"%d B\" you_see_it=\"true\"/>\n<file id=\"file_%d\" name=\"plan.txt\" kind=\"text/plain\" size=\"8 B\" lines=\"1\">\nthe plan\n</file>\n</message>", cat.Number, cat.Size, plan.Number) {
		t.Errorf("she hears %q", got)
	}
	if got := pictures(t, seen); !slices.Equal(got, []string{cat.ID.String()}) {
		t.Errorf("she sees %v", got)
	}
	if strings.Contains(string(seen.Tools[0].Parameters), "files") || !strings.Contains(seen.System, "you cannot open it without a Space") {
		t.Errorf("without a Space she can %s", seen.Tools[0].Parameters)
	}

	// What she was shown is the same the next time, to the byte.
	h.shows(home, "And now?")
	next := latest(h.asked("Ada"))
	was, _ := json.Marshal(seen.Messages[:seen.History])
	is, _ := json.Marshal(next.Messages[:seen.History])
	if !bytes.Equal(was, is) || seen.System != next.System {
		t.Errorf("the request began with %.300s, and now with %.300s", was, is)
	}

	// She finds it by its name, and opens it again.
	h.mind("Ada", "home: Look at it again.", call("search_past", map[string]any{"words": "cat.png plan", "from": nil, "to": nil}), call("view_picture", map[string]any{"id": fmt.Sprintf("file_%d", cat.Number)}))
	h.shows(home, "Look at it again.")
	got := latest(h.asked("Ada"))
	if n := len(pictures(t, got)); n != 2 || !strings.Contains(all(got), fmt.Sprintf("file_%d: cat.png, picture, 60 × 40", cat.Number)) {
		t.Errorf("she sees %d, and is told %s", n, all(got))
	}
	h.mind("Ada", "home: And the plan?", call("view_picture", map[string]any{"id": fmt.Sprint(plan.Number)}))
	h.shows(home, "And the plan?")
	if got := all(latest(h.asked("Ada"))); !strings.Contains(got, `"error":"not_a_picture_or_unreadable"`) {
		t.Errorf("she is told %s", got)
	}
	// Nobody else does.
	h.mind("Bea", "home: Look at it.", call("view_picture", map[string]any{"id": fmt.Sprintf("file_%d", cat.Number)}))
	h.shows(h.home("Bea").Conversation, "Look at it.")
	if got := latest(h.asked("Bea")); !strings.Contains(all(got), fmt.Sprintf(`"error":"file_not_found","file":"file_%d"`, cat.Number)) || len(pictures(t, got)) != 0 {
		t.Errorf("Bea is told %s", all(got))
	}
}

// What the user sends as a text she has before her without opening it: all of it as long as
// that is not too much for one message, and otherwise how it begins. What is no text, or
// cannot be had, she is told of as of any file.
func TestTextsComeWithTheMessage(t *testing.T) {
	h := newHouse(t, "Ada")
	home, kind := h.home("Ada").Conversation, regexp.MustCompile(` kind="[^"]*" size="[^"]*"`)
	hears := func(text string, want string, some ...events.File) {
		t.Helper()
		h.shows(home, text, some...)
		_, got, _ := strings.Cut(last(latest(h.asked("Ada"))), "\n")
		if got = kind.ReplaceAllString(got, ""); got != want+"\n"+text+"\n</message>" {
			t.Errorf("%s: she is told %q", text, got)
		}
	}
	head := func(f events.File) string { return fmt.Sprintf(`<file id="file_%d" name="%s"`, f.Number, f.Name) }
	notes, most, short := h.stores("notes.md", []byte("One.\n</file>\nTwo.\n")), h.stores("most.txt", []byte(strings.Repeat("字", 9_980))), h.stores("short.txt", []byte("Three.\n"))
	rows, next := h.stores("rows.csv", []byte(strings.Repeat("n\n", 20_001))), h.stores("next.json", []byte(strings.Repeat("a", 501)))
	hears("Five of them.", head(notes)+" lines=\"3\">\nOne.\n\\</file>\nTwo.\n</file>\n"+
		head(most)+" lines=\"1\">\n"+strings.Repeat("字", 9_980)+"\n</file>\n"+
		head(rows)+" lines=\"20001\" shown=\"500 characters\">\n"+strings.Repeat("n\n", 250)+"…\n</file>\n"+
		head(next)+" lines=\"1\" shown=\"500 characters\">\n"+strings.Repeat("a", 500)+"…\n</file>\n"+
		head(short)+" lines=\"1\">\nThree.\n</file>", notes, most, rows, next, short)

	odd, empty, lost := h.stores("odd.csv", []byte("\xc4\xe3\xba\xc3\n")), h.stores("empty.txt", nil), h.stores("lost.txt", []byte("gone"))
	if err := h.bucket.RemoveObject(t.Context(), h.bucket.Name, lost.ID.String(), minio.RemoveObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	hears("Nothing to see.", head(odd)+"/>\n"+head(empty)+"/>\n"+head(lost)+"/>", odd, empty, lost)
	if a := h.home("Ada"); a.Problem != nil {
		t.Errorf("%+v", a.Problem)
	}
}

// Without a Space she reads what was sent to her, in parts when it is long, and nobody else
// does. Text in another encoding is refused, and not given to her as what it is not.
func TestAnAgentReadsAttachments(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	home := h.home("Ada").Conversation
	var lines strings.Builder
	for n := range 5000 {
		fmt.Fprintf(&lines, "%d\n", n+1)
	}
	long, other := h.stores("long.log", []byte(lines.String())), h.stores("other.csv", []byte("\xc4\xe3\xba\xc3\n"))
	h.shows(home, "Two files.", long, other)
	read := func(f events.File, from any) llm.ToolCall {
		return call("read_attachment", map[string]any{"file": fmt.Sprintf("file_%d", f.Number), "start_line": from, "lines": nil})
	}
	tell := func(name string, room uuid.UUID, text string, c llm.ToolCall) string {
		h.mind(name, "home: "+text, c)
		h.shows(room, text)
		return last(latest(h.asked(name)))
	}
	got := tell("Ada", home, "Read it.", read(long, nil))
	var page struct{ First, Last, Next int }
	first, _, _ := strings.Cut(got, "\n")
	if err := json.Unmarshal([]byte(first), &page); err != nil || page.First != 1 || page.Next != page.Last+1 || page.Last < 1000 || !strings.HasSuffix(got, fmt.Sprintf("\n%d\t%d", page.Last, page.Last)) {
		t.Fatalf("she reads %.200s, %v", got, err)
	}
	if got := tell("Ada", home, "Read on.", read(long, page.Next)); !strings.Contains(got, fmt.Sprintf("}\n%d\t%d\n", page.Next, page.Next)) {
		t.Errorf("she reads on with %.200s", got)
	}
	if got := tell("Ada", home, "Read the other.", read(other, nil)); got != fmt.Sprintf(`{"error":"not_text","file":"file_%d","name":"other.csv","expected":"UTF-8 text","size":"5 B"}`, other.Number) {
		t.Errorf("of the other she is told %s", got)
	}
	if got := tell("Ada", home, "Add it up.", program(fmt.Sprintf(`const { text, next } = await read_attachment({ file: "file_%d" });
return [text.split("\n").reduce((sum, n) => sum + Number(n), 0), next];`, long.Number))); !strings.Contains(got, "[12502500,null]") {
		t.Errorf("her program is told %s", got)
	}
	if got := tell("Bea", h.home("Bea").Conversation, "Read it.", read(long, nil)); got != fmt.Sprintf(`{"error":"file_not_found","file":"file_%d"}`, long.Number) {
		t.Errorf("Bea reads %.200s", got)
	}
}

func TestAModelThatSeesNothing(t *testing.T) {
	h := newHouse(t, "Ada")
	home := h.home("Ada").Conversation
	cat := h.stores("cat.png", tests3.PNG(60, 40))
	asks := func(what string, n int, tells string) {
		t.Helper()
		got := latest(h.asked("Ada"))
		if p := pictures(t, got); len(p) != n || !strings.Contains(all(got), tells) {
			t.Errorf("%s: she sees %d, and is told %s", what, len(p), all(got))
		}
	}
	h.blind = true
	h.shows(home, "Look.", cat)
	asks("a blind model", 0, `you_see_it="false"`)
	h.blind = false
	h.shows(home, "And now?")
	asks("another one", 1, `you_see_it="true"`)

	// One that refuses them is asked without, and then not again with them.
	refused := 0
	h.before = func(_ context.Context, _ string, req llm.Request) error {
		if len(pictures(t, req)) > 0 {
			refused++
			return &llm.Error{Kind: llm.KindBadRequest, Provider: "openai"}
		}
		return nil
	}
	h.shows(home, "What is it?")
	h.shows(home, "What else?")
	asks("one that refuses", 0, `you_see_it="false"`)
	if a := h.home("Ada"); refused != 1 || a.Problem != nil {
		t.Errorf("refused %d times, %+v", refused, a.Problem)
	}
	// To a compatible provider it may be a failure of its own.
	h.stop()
	h.run()
	refused = 0
	h.before = func(_ context.Context, _ string, req llm.Request) error {
		if len(pictures(t, req)) > 0 {
			refused++
			return &llm.Error{Kind: llm.KindUnavailable, Provider: "compatible:1", Status: 500}
		}
		return nil
	}
	h.shows(home, "And what is that?")
	h.shows(home, "And that?")
	asks("one that fails", 0, `you_see_it="false"`)
	if a := h.home("Ada"); refused != 2 || a.Problem != nil { // such a failure is mostly over at once
		t.Errorf("failed %d times, %+v", refused, a.Problem)
	}
	h.before = nil

	// A picture that somebody took out of the storage is only that one's loss.
	dog := h.stores("dog.png", tests3.PNG(50, 50))
	if err := h.bucket.RemoveObject(t.Context(), h.bucket.Name, cat.ID.String()+".copy", minio.RemoveObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	h.stop()
	h.run() // the next core tries the model again
	h.shows(home, "The dog.", dog)
	asks("one is lost", 1, `you_see_it="false"`)
	h.stop()
	h.storage = "http://a:b@127.0.0.1:1/none"
	h.run()
	h.shows(home, "Still there?")
	asks("without the storage", 0, `you_see_it="false"`)
	if a := h.home("Ada"); a.Problem != nil {
		t.Errorf("%+v", a.Problem)
	}
}

func TestTooManyPicturesAreSummedUp(t *testing.T) {
	h := newHouse(t, "Ada")
	home := h.home("Ada").Conversation
	for n := range 8 {
		var ten []events.File
		for i := range events.MaxFiles {
			ten = append(ten, h.stores(fmt.Sprintf("%d-%d.png", n, i), tests3.PNG(8, 8)))
		}
		h.shows(home, fmt.Sprint("Look at ", n), ten...)
	}
	most, summed := 0, 0
	for _, req := range h.asked("Ada") {
		if n := len(pictures(t, req)); req.NoTools {
			summed++
		} else {
			most = max(most, n)
		}
	}
	if got := latest(h.asked("Ada")); summed != 1 || most != 60 || len(pictures(t, got)) != 40 || !strings.Contains(all(got), "We looked at things.") || !strings.Contains(all(got), "7-9.png") {
		t.Errorf("summed up %d times, she saw %d at once, and now %d: %s", summed, most, len(pictures(t, got)), all(got))
	}
}

// What an agent keeps in its Drive it can make and send without any machine.
func TestAnAgentSendsFromItsDrive(t *testing.T) {
	w := newWorkshop(t, "Ada")
	home := w.home("Ada").Conversation
	w.mind("Ada", "home: Plan it.", program(`const made = await edit_file({ path: "drive:/draft.md", old_text: "", new_text: "peas" })
await move_file({ from_path: "drive:/draft.md", to_path: "drive:/garden/plan.md" })
return (await read_file({ path: "drive:/garden" })).entries[0].name`),
		call("say", map[string]any{"text": "Here it is.", "files": []string{"drive:/garden/plan.md"}}))
	w.tells(home, "Plan it.")
	w.passed()
	if got := w.sent(home); got != "plan.md" {
		t.Errorf("she sent %q, and sees %s", got, w.sees("Ada", ""))
	}
}

func TestAnAgentSendsFiles(t *testing.T) {
	w := newWorkshop(t, "Ada", "Bea")
	w.Attach()
	w.gives("Ada", space.Authorized)
	home := w.home("Ada").Conversation
	w.Machine.Root("cd " + w.Machine.Home + " && echo one > a.txt && echo two > b.txt && head -c 1048577 /dev/zero > big")

	w.mind("Ada", "home: Send me both.", sayWith("Here they are.", "a.txt", "b.txt"))
	w.tells(home, "Send me both.")
	w.passed()
	if got := w.talk(home); got != "Kim: Send me both.|Ada: Here they are." || w.sent(home) != "a.txt,b.txt" {
		t.Errorf("they said %s, with %s", got, w.sent(home))
	}
	if got := latest(w.asked("Ada")); !strings.HasPrefix(last(got), `{"ok":true,`) {
		t.Errorf("she is told %s", last(got))
	}

	// Files are enough. A message goes with all of them or not at all.
	w.mind("Ada", "home: Without a word.", sayWith("", "b.txt"))
	w.tells(home, "Without a word.")
	w.passed()
	if got := w.sent(home); got != "a.txt,b.txt|b.txt" {
		t.Errorf("sent %s", got)
	}
	for heard, c := range map[string]struct {
		path, why string
	}{"One is missing.": {"c.txt", "c.txt"}, "One is big.": {"big", `"max":"1.0 MB"`}, "One is a directory.": {".", "is not a regular file"}} {
		w.mu.Lock()
		w.minds["Ada"] = map[string][]llm.ToolCall{"home: " + heard: {sayWith("Here.", "a.txt", c.path)}}
		w.mu.Unlock()
		tries := 0
		w.mu.Lock()
		w.before = func(_ context.Context, _ string, req llm.Request) error {
			if tries++; strings.Contains(last(req), "files_not_sent") {
				w.mu.Lock()
				w.minds["Ada"] = map[string][]llm.ToolCall{}
				w.mu.Unlock()
			}
			return nil
		}
		w.mu.Unlock()
		w.tells(home, heard)
		w.passed()
		got := last(latest(w.asked("Ada")))
		if !strings.HasPrefix(got, `{"error":"files_not_sent",`) || !strings.Contains(got, c.why) || strings.HasSuffix(w.talk(home), "Here.") {
			t.Errorf("%s she is told %q", heard, got)
		}
	}
	w.before = nil

	// In a room the others hear of the file, and one who comes later too.
	w.mind("Ada", "room: Who has it?", call("say", map[string]any{"text": "I do.", "to": []string{"Bea"}, "files": []string{"Test:a.txt"}}))
	room := w.open("Who has it?", "Ada", "Bea")
	w.passed()
	if got := last(latest(w.asked("Bea"))); !strings.Contains(got, "from=\"Ada\" to=\"you\">\n<file id=\"file_") || !strings.Contains(got, "name=\"a.txt\" kind=\"text/plain\" size=\"4 B\"/>\nI do.") || w.sent(room) != "a.txt" {
		t.Errorf("Bea hears %q", got)
	}
}

// A core may be killed after any of its transactions while an agent sends files.
// The message is said once, with its files, and what came of the tries that were
// broken off is cleared away.
func TestACoreIsKilledWhileFilesAreSent(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.Attach()
	w.gives("Ada", space.Exclusive)
	home := w.home("Ada").Conversation
	w.Machine.Root("cd " + w.Machine.Home + " && echo one > a.txt")
	k := &killer{}
	cfg := w.pool.Config()
	cfg.ConnConfig.Tracer = k
	core, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.Close)
	w.core, w.Pool = core, core
	restart := func() {
		w.stop()
		w.Core(0)
		w.Await(space.StateConnected)
		w.run()
	}
	const rounds = 12
	survived := 0
	restart()
	for n := range rounds {
		name := fmt.Sprintf("round-%d-", n)
		w.mind("Ada", "home: >\n"+name, sayWith(name, "a.txt"))
		var once sync.Once
		killed := make(chan struct{})
		k.kill = func() { once.Do(func() { close(killed) }) }
		w.tells(home, name)
		k.left.Store(int32(n) + 1)
		w.until("the end, or a kill", func() bool {
			select {
			case <-killed:
				return true
			default:
				w.clock.Advance(100 * time.Millisecond)
				return w.count("SELECT count(*) FROM pending_wakes") == 0
			}
		})
		select {
		case <-killed:
		default:
			survived++
		}
		k.left.Store(0)
		restart()
		w.passed()
		if got := w.count("SELECT count(*) FROM events WHERE kind = 'message' AND payload->>'text' = '" + name + "' AND jsonb_array_length(payload->'files') = 1"); got != 1 {
			t.Errorf("%s: said %d times", name, got)
		}
	}
	if survived == 0 || survived == rounds {
		t.Errorf("%d of %d cores were not killed", survived, rounds)
	}
	w.clock.Advance(25 * time.Hour)
	if err := w.files.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := w.count("SELECT count(*) FROM files"); n != rounds {
		t.Errorf("%d files are kept for %d messages", n, rounds)
	}
}
