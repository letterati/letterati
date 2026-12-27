package codingagent_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/tests3"
)

func (d *desk) keep(name string, what []byte) events.File {
	d.T.Helper()
	f, err := d.files.Take(d.T.Context(), name, int64(len(what)), bytes.NewReader(what))
	if err != nil {
		d.T.Fatal(err)
	}
	return f
}

func (d *desk) shows(text string, fs ...events.File) {
	d.T.Helper()
	var ids []uuid.UUID
	for _, f := range fs {
		ids = append(ids, f.ID)
	}
	if err := d.tryToSay(text, ids...); err != nil {
		d.T.Fatal(err)
	}
}

// hears waits for the program to say back what it was told.
func (d *desk) hears() string {
	d.T.Helper()
	var said string
	d.until("what it heard", func() bool {
		all := strings.Split(d.talk(), "|")
		said = all[len(all)-1]
		return strings.HasPrefix(said, "It: heard: ") && d.agent().Turn == nil
	})
	return said
}

// sent are the names and what is in the files of the last message.
func (d *desk) sent() string {
	d.T.Helper()
	list, _, err := events.Before(d.T.Context(), d.Pool, d.room, 0, 1)
	if err != nil {
		d.T.Fatal(err)
	}
	var m events.Message
	if err := list[0].Decode(&m); err != nil {
		d.T.Fatal(err)
	}
	var out []string
	for _, f := range m.Files {
		r, err := d.files.Open(d.T.Context(), f.ID)
		if err != nil {
			d.T.Fatal(err)
		}
		b, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			d.T.Fatal(err)
		}
		out = append(out, f.Name+"="+strings.TrimSpace(string(b)))
	}
	return m.Text + ": " + strings.Join(out, ",")
}

// What the user sends lies on its machine when its turn begins.
func TestFilesForACodingAgent(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		picture := tests3.PNG(60, 40)
		cat, plan := d.keep("a cat.png", picture), d.keep("Plan für Oslo.txt", []byte("the plan"))
		d.room = uuid.New()
		if err := d.host.Open(t.Context(), codingagent.Opening{ID: d.room, Space: d.ID, Vendor: d.vendor, TZ: "Asia/Shanghai", Language: "en", Files: []uuid.UUID{cat.ID, plan.ID}}); err != nil {
			t.Fatal(err)
		}
		coding, _ := d.credential()
		at := func(f events.File) string {
			return fmt.Sprintf("%s/.letterati/files/%s/%s/%s", d.Machine.Home, coding, f.ID.String()[:8], f.Name)
		}
		got := d.hears()
		if !strings.Contains(got, "[file sent with this, on this machine: "+at(cat)+", picture, 60 × 40, ") || !strings.Contains(got, "[file sent with this, on this machine: "+at(plan)+", text/plain, 8 B]") {
			t.Errorf("it says %s", got)
		}
		if sees := fmt.Sprintf("(sees a picture of %d bytes)", len(picture)); strings.Contains(got, sees) != (d.vendor == "codex") {
			t.Errorf("it says %s", got)
		}
		if got := d.Machine.Root(fmt.Sprintf("cat '%s'; stat -c ' %%a %%s' '%s'; stat -c %%a %s/.letterati", at(plan), at(cat), d.Machine.Home)); strings.TrimSpace(got) != fmt.Sprintf("the plan 600 %d\n700", len(picture)) {
			t.Errorf("there is %q", got)
		}

		// One that comes while it works goes into the turn, and words go on without
		// a file that cannot be put there.
		d.shows("sleep 1\nsay Slept.")
		d.works2()
		late := d.keep("late.txt", []byte("late"))
		d.shows("say Got it.", late)
		d.answered("Got it.")
		if got := d.Machine.Root("cat '" + at(late) + "'"); got != "late" {
			t.Errorf("there is %q", got)
		}
		d.Machine.Root("chown root " + d.Machine.Home + "/.letterati/files/" + coding.String() + " && chmod 755 " + d.Machine.Home + "/.letterati/files/" + coding.String())
		d.shows("Look at this.", d.keep("shut.txt", []byte("x")))
		if got := d.hears(); !strings.Contains(got, "heard: Look at this. [file sent with this: shut.txt; it could not be put on this machine (mkdir ") || !strings.Contains(got, "permission denied") {
			t.Errorf("it says %s", got)
		}
	})
}

// A core that stops while a file is on its way goes on with it, and it is told
// once.
func TestACoreStopsWhileAFileIsOnItsWay(t *testing.T) {
	d := withVendors(t, "claude")
	d.open("say Hello.")
	d.answered("Hello.")
	d.rests()
	d.StopCore()
	d.stop()
	d.shows("Look.", d.keep("big.bin", bytes.Repeat([]byte("0123456789abcdef"), 60_000)))
	for range 3 {
		d.Core(0)
		d.run()
		d.Await(space.StateConnected)
		time.Sleep(20 * time.Millisecond)
		d.StopCore()
		d.stop()
	}
	d.Core(0)
	d.run()
	// One that was stopped may have written down that it tells it, and not have come
	// to do so. Nobody can know, so it gets some time to answer before another
	// process is told.
	d.passing(100*time.Millisecond, "what it heard", func() bool { return strings.Contains(d.talk(), "It: heard: ") && d.agent().Turn == nil })
	if n := strings.Count(d.talk(), "It: heard: Look. ["); n != 1 {
		t.Errorf("it was told %d times: %s", n, d.talk())
	}
}

func TestACodingAgentSendsFiles(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		d.Machine.Root("cd " + d.Machine.Home + " && mkdir -p .ssh work && echo secret > .ssh/key && chown -R $(stat -c %u .) .ssh work")
		d.room = uuid.New()
		if err := d.host.Open(t.Context(), codingagent.Opening{ID: d.room, Space: d.ID, Vendor: d.vendor, Directory: d.Machine.Home + "/work", TZ: "Asia/Shanghai", Language: "en",
			Text: "run mkdir -p out; echo one > out/a.txt; echo two > /tmp/b-$$.txt; mv /tmp/b-$$.txt /tmp/" + d.room.String() + "; ln -s ../.ssh/key link\ncall room_say {\"text\":\"Here.\",\"files\":[\"out/a.txt\",\"/tmp/" + d.room.String() + "\"]}\nsleep 600"}); err != nil {
			t.Fatal(err)
		}
		d.until("the files", func() bool { return strings.HasSuffix(d.talk(), "|It: Here.") })
		if got := d.sent(); got != "Here.: a.txt=one,"+d.room.String()+"=two" {
			t.Errorf("it sent %s", got)
		}
		_, credential := d.credential()
		call := func(id string, files ...string) space.Answer {
			t.Helper()
			raw, _ := json.Marshal(map[string]any{"text": "", "files": files})
			a, err := d.host.Call(t.Context(), space.Call{Space: d.ID, Credential: credential, ID: id, Tool: "room_say", Arguments: raw})
			if err != nil {
				t.Fatal(err)
			}
			return a
		}
		before := d.count("SELECT count(*) FROM events")
		for path, why := range map[string]string{
			"link": "outside your project", "../.ssh/key": "outside your project", "~/.ssh/key": "outside your project", "/etc/passwd": "outside your project",
			"none": "There is no such file", "out": "is not a regular file", "": "path is empty",
		} {
			if a := call(uuid.NewString(), "out/a.txt", path); !a.Failed || !strings.HasPrefix(a.Text, "Nothing was said, since a message goes only with all of its files. ") || !strings.Contains(a.Text, why) {
				t.Errorf("%q: %+v", path, a)
			}
		}
		if n := d.count("SELECT count(*) FROM events"); n != before {
			t.Error("something was said")
		}
		// Files are enough, and the same call says them once, though they are gone
		// when it comes again.
		id := uuid.NewString()
		first := call(id, "out/a.txt")
		d.Machine.Root("rm " + d.Machine.Home + "/work/out/a.txt")
		if again := call(id, "out/a.txt"); first.Failed || again.Failed || d.sent() != ": a.txt=one" || d.count("SELECT count(*) FROM events") != before+1 {
			t.Errorf("%+v, then %+v; it sent %s", first, again, d.sent())
		}
		// Whoever has no right to the room gets nothing out of the machine.
		kept := d.count("SELECT count(*) FROM files")
		credential += "x"
		if a := call(uuid.NewString(), "out/a.txt"); !a.Failed || d.count("SELECT count(*) FROM files") != kept {
			t.Errorf("a wrong credential: %+v", a)
		}
	})
}
