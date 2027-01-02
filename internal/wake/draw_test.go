package wake_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/tests3"
)

// drawn is the picture that every model draws.
var drawn = tests3.PNG(60, 80)

// paints has two models draw in a world from now on, of which one never succeeds. Each of them
// is asked over the network as real ones are. It returns what they were asked for so far.
// before is what happens while a model is at it.
func (w *world) paints(before func(r *http.Request, what string)) (asked func() []string) {
	w.t.Helper()
	var mu sync.Mutex
	var all []string
	provider := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var is struct {
			Model, Prompt string
			References    []any `json:"input_references"`
		}
		if err := json.NewDecoder(r.Body).Decode(&is); err != nil {
			w.t.Error(err)
		}
		mu.Lock()
		all = append(all, is.Prompt)
		mu.Unlock()
		if strings.Contains(is.Prompt, "like this") != (len(is.References) == 1) {
			w.t.Errorf("for %q it is given %d pictures to go by", is.Prompt, len(is.References))
		}
		if before != nil {
			before(r, is.Prompt)
		}
		if is.Model == "someone/broken" {
			rw.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(rw, `{"error":{"message":"No such sight."}}`)
			return
		}
		_, _ = fmt.Fprintf(rw, `{"data":[{"b64_json":%q,"media_type":"image/png"}],"usage":{"cost":0.04}}`, base64.StdEncoding.EncodeToString(drawn))
	}))
	w.t.Cleanup(provider.Close)
	client := llm.NewClient(func(context.Context, string) (llm.Access, error) {
		return llm.Access{Key: "sk-secret", BaseURL: provider.URL}, nil
	}, slog.New(slog.DiscardHandler))
	dir := w.t.TempDir()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.painters = []llm.Target{{Provider: llm.ProviderOpenRouter, Model: "someone/painter"}, {Provider: llm.ProviderOpenRouter, Model: "someone/broken"}}
	w.draws = func(ctx context.Context, t llm.Target, d llm.Drawing) (*llm.Drawn, error) {
		return client.Draw(ctx, t, d, dir)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(all)
	}
}

// draw is a call that has a picture drawn.
func draw(what, path string, more map[string]any) llm.ToolCall {
	args := map[string]any{"prompt": what, "references": nil, "aspect": nil, "model": nil, "path": path}
	for k, v := range more {
		args[k] = v
	}
	c := call("draw_picture", args)
	c.ID = "draw " + what
	return c
}

// logged is given each line of a log.
type logged func(line string)

func (l logged) Write(p []byte) (int, error) {
	l(string(p))
	return len(p), nil
}

// A picture is drawn by the model that was named and is put where the agent wants it, over
// nothing. Whatever can be found wrong is found before a model is asked, and one that draws
// nothing is asked once, and no other after it. What was paid for is never lost without a word.
func TestAnAgentHasAPictureDrawn(t *testing.T) {
	w := newWorkshop(t, "Ada")
	home := w.home("Ada").Conversation
	if got := latest(w.asked("Ada")); strings.Contains(toolNames(got), "draw_picture") || strings.Contains(got.System, "draw_picture") {
		t.Errorf("with no model that draws she can %s, and is told %s", toolNames(got), got.System)
	}
	asked := w.paints(func(_ *http.Request, what string) {
		if what == "late" {
			w.as("cd; echo mine > out/late.png")
		}
	})
	w.stop()
	w.logs = slog.NewTextHandler(logged(func(line string) {
		if strings.Contains(line, "a quiet cat") || strings.Contains(line, "sight") || strings.Contains(line, ".png") {
			t.Errorf("logged what was to be drawn, where it is or the provider's words: %s", line)
		}
	}), nil)
	w.run()

	// It needs no Space.
	w.mind("Ada", "home: First.", draw("a quiet cat", "drive:/cat.png", nil), draw("again", "drive:/cat.png", nil))
	w.tells(home, "First.")
	w.passed()
	ada := latest(w.asked("Ada"))
	if got := results(ada, "draw_picture"); len(got) != 2 || !strings.HasPrefix(got[0], `{"ok":true,"path":"drive:/cat.png","model":"openrouter:someone/painter","cost":"$0.0400","picture":"60 × 80"`) || got[1] != `{"error":"file_exists","path":"drive:/cat.png"}` {
		t.Errorf("in her Drive she is told %s", got)
	}
	if got := pictures(t, ada); len(got) != 1 {
		t.Errorf("she sees %d pictures", len(got))
	}

	w.Attach()
	w.gives("Ada", space.Authorized)
	w.as("cd; echo words > words.txt; mkdir out; echo mine > out/there.png; ln -s ~/gone out/link.png")
	at := "Test:" + w.Machine.Home
	steps := []struct {
		call  llm.ToolCall
		asked bool
		want  string
	}{
		{draw("one like this", "Test:~/out/a.png", map[string]any{"references": []string{"drive:/cat.png"}, "aspect": "3:4", "model": "someone/painter"}), true, `{"ok":true,"path":"` + at + `/out/a.png"`},
		{draw("into a directory", "Test:~/out/", nil), true, `{"ok":true,"path":"` + at + `/out/draw-`},
		{draw("there", "Test:~/out/there.png", nil), false, `{"error":"file_exists"`},
		{draw("proc", "Test:/proc/a.png", nil), false, `{"error":`},
		{draw("nowhere", "Attic:~/a.png", nil), false, `{"error":"space_not_found"`},
		{draw("no path", "", nil), false, `{"error":`},
		{draw("none", "Test:~/b.png", map[string]any{"references": []string{"Test:~/none.png"}}), false, `{"error":"file_not_found"`},
		{draw("words", "Test:~/b.png", map[string]any{"references": []string{"Test:~/words.txt"}}), false, `{"error":"not_a_picture"`},
		{draw("aspect", "Test:~/b.png", map[string]any{"aspect": "wide"}), false, `{"error":"invalid_aspect"`},
		{draw("model", "Test:~/b.png", map[string]any{"model": "someone/else"}), false, `{"error":"unknown_model","given":"someone/else","allowed":["openrouter:someone/painter","openrouter:someone/broken"]}`},
		{draw("broken", "Test:~/b.png", map[string]any{"model": "someone/broken"}), true, `{"error":"drawing_failed","reason":"refused","model":"openrouter:someone/broken","others":["openrouter:someone/painter"],"detail":"No such sight."}`},
		{draw("late", "Test:~/out/late.png", nil), true, `{"error":"drawn_but_not_saved","reason":`},
	}
	before := len(asked())
	var plan []llm.ToolCall
	var should []string
	for _, step := range steps {
		if plan = append(plan, step.call); step.asked {
			should = append(should, strings.TrimPrefix(step.call.ID, "draw "))
		}
	}
	w.mind("Ada", "home: Then.", plan...)
	w.tells(home, "Then.")
	w.passed()
	ada = latest(w.asked("Ada"))
	got := results(ada, "draw_picture")[2:]
	for i, step := range steps {
		if i >= len(got) || !strings.HasPrefix(got[i], step.want) {
			t.Errorf("%s: she is told %s", step.call.ID, got[i:])
		}
	}
	if got := asked()[before:]; !slices.Equal(got, should) {
		t.Errorf("models were asked for %q, and not for %q", got, should)
	}
	if late := got[len(got)-1]; !strings.Contains(late, `"cost":"$0.0400"`) || len(pictures(t, ada)) != 4 {
		t.Errorf("of the one that is lost she is told %s, and sees %d pictures", late, len(pictures(t, ada)))
	}
	if got := w.as("cd; cat out/late.png out/there.png; ls | xargs; base64 -w0 out/a.png"); !strings.HasPrefix(got, "mine\nmine\nout words.txt\n"+base64.StdEncoding.EncodeToString(drawn)) {
		t.Errorf("there is %s", got)
	}
}

// A program has several drawn at once, each in a file of its own, and no more than a few: it
// is done before the agent can think about what they cost.
func TestAProgramHasPicturesDrawn(t *testing.T) {
	w := newWorkshop(t, "Ada")
	home := w.home("Ada").Conversation
	var together sync.WaitGroup // none of them is done before all are begun
	together.Add(5)
	asked := w.paints(func(*http.Request, string) { together.Done(); together.Wait() })
	w.mind("Ada", "home: Draw.", program(`const all = await Promise.allSettled([1, 2, 3, 4, 5, 6].map((n) => draw_picture({ prompt: "cat " + n, references: null, aspect: null, model: null, path: "drive:/cats/" })));
const done = all.filter((a) => a.value).map((a) => a.value);
console.log("new", new Set(done.map((a) => a.path)).size, "cost", done[0].cost, "then", String(all.find((a) => a.reason).reason));
console.log("there", (await read_file({ path: "drive:/cats" })).entries.length);`))
	w.tells(home, "Draw.")
	w.passed()
	ada := latest(w.asked("Ada"))
	got := strings.Join(results(ada, "run_js"), "\n")
	for _, want := range []string{"new 5 cost 0.04 then ", "too_many_drawings", "there 5"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if n := len(asked()); n != 5 {
		t.Errorf("models were asked %d times", n)
	}
}

// What a killed core was having drawn is not drawn again by itself, since it may have been paid
// for, and the agent is told that nobody knows. The same goes for what a program had begun.
func TestACoreIsKilledDuringADrawing(t *testing.T) {
	w := newWorkshop(t, "Ada")
	home := w.home("Ada").Conversation
	reached := make(chan string, 9)
	asked := w.paints(func(r *http.Request, what string) {
		reached <- what
		<-r.Context().Done()
	})
	for i, one := range []struct {
		call llm.ToolCall
		want string
	}{
		{draw("alone", "drive:/a.png", nil), `{"error":"interrupted","drawn":"unknown","cost":"unknown"}`},
		{program(`await draw_picture({ prompt: "in a program", references: null, aspect: null, model: null, path: "drive:/b.png" });`), `{"error":"interrupted","calls":1,"done":0,"unknown":1}`},
	} {
		about := fmt.Sprintf("Number %d.", i)
		w.mind("Ada", "home: "+about, one.call)
		w.tells(home, about)
		w.until("a model draws", func() bool { w.clock.Advance(100 * time.Millisecond); return len(reached) == 1 })
		<-reached
		w.stop()
		w.run()
		w.passed()
		if got := results(latest(w.asked("Ada")), one.call.Name); len(got) != 1 || !strings.HasPrefix(got[0], one.want) || !strings.HasSuffix(got[0], `{"error":"interrupted","drawn":"unknown","cost":"unknown"}`) {
			t.Errorf("of %s she is told %s", about, got)
		}
		if n := len(asked()); n != i+1 {
			t.Errorf("models were asked %d times", n)
		}
	}
}

// What an agent makes of its avatar: a wrong picture changes nothing, every version is there to
// go back to, and none is written over a file. Of the user's it gets no earlier one.
func TestAnAgentChangesItsAvatar(t *testing.T) {
	w := newWorkshop(t, "Ada")
	home := w.home("Ada").Conversation
	w.paints(nil)
	w.mind("Ada", "home: Your avatar.", program(`const tried = async (name, call) => { try { console.log(name, JSON.stringify(await call)); } catch (e) { console.log(name, "throws", String(e)); } };
await draw_picture({ prompt: "me", references: null, aspect: null, model: null, path: "drive:/me.png" });
await edit_file({ path: "drive:/words.png", old_text: "", new_text: "words" });
await tried("none", save_avatar({ whose: "you", version: null, path: "drive:/old.jpg" }));
await tried("first", change_avatar({ path: "drive:/me.png", restore: null }));
await tried("words", change_avatar({ path: "drive:/words.png", restore: null }));
await tried("second", change_avatar({ path: "drive:/me.png", restore: null }));
await tried("back", change_avatar({ path: null, restore: 1 }));
await tried("never", change_avatar({ path: null, restore: 7 }));
await tried("list", change_avatar({ path: null, restore: 0 }));
await tried("save", save_avatar({ whose: "you", version: 2, path: "drive:/old.jpg" }));
await tried("over", save_avatar({ whose: "you", version: 1, path: "drive:/old.jpg" }));
await tried("user", save_avatar({ whose: "user", version: null, path: "drive:/user.jpg" }));
await tried("dig", save_avatar({ whose: "user", version: 1, path: "drive:/user.jpg" }));`))
	w.tells(home, "Your avatar.")
	w.passed()
	got := "\n" + strings.Join(results(latest(w.asked("Ada")), "run_js"), "\n")
	for name, want := range map[string]string{
		"none": "no_avatar", "first": `{"ok":true,"version":1,`, "words": "not_a_picture", "second": `{"ok":true,"version":2,`, "back": `{"ok":true,"version":3,"restored_from":1}`,
		"never": "version_not_found", "list": `"version":3`, "save": `{"ok":true,"path":"drive:/old.jpg"`, "over": "file_exists", "user": "no_avatar", "dig": "only_current_avatar",
	} {
		_, line, _ := strings.Cut(got, "\n"+name+" ")
		if line, _, _ = strings.Cut(line, "\n"); !strings.Contains(line, want) {
			t.Errorf("%s: no %s in %s", name, want, line)
		}
	}
	if all, err := w.agents.Avatars(t.Context(), w.ids["Ada"]); err != nil || len(all) != 3 || !all[0].BySelf {
		t.Errorf("she has had %+v, %v", all, err)
	}
}

// A room works in the directory that an agent of it says there, once and for good, and in no
// Space that the agent does not have.
func TestAnAgentSaysWhereARoomWorks(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.Attach()
	w.gives("Ada", space.Authorized)
	w.as("cd; mkdir work other")
	places := func(path string) string {
		return fmt.Sprintf("try { console.log(JSON.stringify(await set_room_directory({ path: %q }))); } catch (e) { console.log(String(e)); }\n", path)
	}
	w.mind("Ada", "room: Build it.", program(places("Attic:~/work")+places("drive:/work")+places("Test:~/none")+places("Test:~/work")+places("Test:~/other")))
	id := w.open("Build it.", "Ada")
	w.passed()
	var got string
	for _, req := range w.asked("Ada") {
		got += strings.Join(results(req, "run_js"), "\n")
	}
	at := w.Machine.Home + "/work"
	for what, times := range map[string]int{"space_not_found": 2, "directory_not_found": 1, `{"ok":true,"path":"Test:` + at + `"}`: 1, "directory_fixed": 1} {
		if n := strings.Count(got, what); n != times {
			t.Errorf("%s is there %d times in %s", what, n, got)
		}
	}
	if place, err := rooms.PlaceOf(t.Context(), w.Pool, id); err != nil || place.Space != w.ID || place.Directory != at {
		t.Errorf("it works in %+v, %v", place, err)
	}
}
