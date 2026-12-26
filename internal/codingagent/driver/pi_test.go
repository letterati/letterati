package driver_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"

	"testing"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

// piTells is what the extension tells.
func piTells(what string) string {
	return fmt.Sprintf(`{"type":"extension_ui_request","id":"x","method":"setStatus","statusKey":"letterati","statusText":%q}`, what)
}

// piAsks is the extension's question about a tool; own says that it is one of
// Pi's.
func piAsks(id, call, tool string, own bool, input string) string {
	return fmt.Sprintf(`{"type":"extension_ui_request","id":%q,"method":"input","title":"letterati","placeholder":%q}`, id,
		fmt.Sprintf(`{"call":%q,"name":%q,"own":%t,"input":%s}`, call, tool, own, input))
}

func piAnswers(command, data string) string {
	return `{"id":"<` + command + `>","type":"response","command":"","success":true,"data":` + data + `}`
}

func piRefuses(command, why string) string {
	return fmt.Sprintf(`{"id":"<%s>","type":"response","command":"","success":false,"error":%q}`, command, why)
}

func piUses(call, tool, args string) string {
	return fmt.Sprintf(`{"type":"tool_execution_start","toolCallId":%q,"toolName":%q,"args":%s}`, call, tool, args)
}

func piUsed(call, result string, failed bool) string {
	return fmt.Sprintf(`{"type":"tool_execution_end","toolCallId":%q,"toolName":"","result":{%s},"isError":%t}`, call, result, failed)
}

func piSays(content, more string) string {
	return `{"type":"message_end","message":{"role":"assistant","content":[` + content + `],"stopReason":"stop"` + more + `}}`
}

const (
	piState   = `{"model":{"provider":"p","id":"m1"}}`
	piSettled = `{"type":"agent_settled","aborted":false}`
)

func piHello(messages int, now, own string) string {
	return piTells(fmt.Sprintf(`{"hello":{"session":"s1","messages":%d,"now":%s,"own":%s,"efforts":{"p/m2":"max"}}}`, messages, now, own))
}

// piOpen is how a conversation with Pi begins.
func piOpen(more ...any) told {
	m1 := `{"model":"p/m1","effort":"low"}`
	return append(told{piHello(0, m1, m1), piAnswers("get_state", piState)}, more...)
}

// piReady is the same, up to the first turn.
func piReady(more ...any) told {
	return piOpen(append([]any{
		say("a", "Do it.", driver.Settings{}),
		piAnswers("get_state", piState), piAnswers("prompt", `{"disposition":"started"}`),
		`{"type":"agent_start"}`, piTells(`{"took":"a"}`),
		"# from here",
	}, more...)...)
}

func TestPi(t *testing.T) {
	st := driver.Settings{}
	for name, c := range map[string]struct {
		told told
		want string
	}{
		"steps": {piReady(
			piSays(`{"type":"thinking","thinking":"Hm."},{"type":"text","text":"First this."},{"type":"toolCall","id":"A"}`, ""),
			piUses("A", "bash", `{"command":"make"}`),
			piUsed("A", `"content":[{"type":"text","text":"cut"}],"details":{"fullOutputPath":"/tmp/all"},"structuredContent":{"output":"out\n","truncated":true,"exit_code":3}`, true),
			piUses("B", "write", `{"path":"b","content":"1\n2\n"}`),
			piTells(`{"call":"B","text":"1\n2\n","old":"1\n"}`),
			piUsed("B", `"content":[{"type":"text","text":"Written."}]`, false),
			piUses("C", "write", `{"path":"/c","content":"1\n"}`),
			piTells(`{"call":"C","text":"1\n","old":null}`),
			piUsed("C", `"content":[{"type":"text","text":"No."}]`, true),
			piUses("D", "edit", `{"path":"~/d","edits":[{"oldText":"b","newText":"B"}]}`),
			piUsed("D", `"content":[],"details":{"patch":"--- ~/d\n+++ ~/d\n@@ -1,2 +1,2 @@\n a\n-b\n+B\n"}`, false),
			piUses("E", "grep", `{"pattern":"x","path":"src"}`),
			piUsed("E", `"content":[{"type":"text","text":"much"}]`, false),
			piUses("F", "mcp__mail__send", `{"to":"x"}`),
			piUsed("F", `"content":[{"type":"text","text":"Sent."}]`, false),
			piSays(`{"type":"text","text":"Done."}`, ""),
			`{"type":"compaction_start","reason":"threshold"}`, `{"type":"compaction_end","aborted":false,"result":{}}`,
			piSettled,
		), `
Did {"Turn":"#4","Step":{"key":"#5","kind":"thought","state":"done","text":"Hm."}}
Did {"Turn":"#4","Step":{"key":"#6","kind":"words","state":"done","text":"First this."}}
Did {"Turn":"#4","Step":{"key":"A","kind":"command","state":"running","command":"make","directory":"/w"}}
Did {"Turn":"#4","Step":{"key":"A","kind":"command","state":"failed","command":"make","directory":"/w","exit_code":3,"output":"out\n","cut":true,"more":"/tmp/all"}}
Did {"Turn":"#4","Step":{"key":"B","kind":"edit","state":"running","files":[{"path":"/w/b","kind":"change","diff":"@@ -0,0 +1,2 @@\n+1\n+2\n","added":2,"removed":0}]}}
Did {"Turn":"#4","Step":{"key":"B","kind":"edit","state":"running","files":[{"path":"/w/b","kind":"change","diff":"@@ -1,1 +1,2 @@\n 1\n+2\n","added":1,"removed":0}]}}
Did {"Turn":"#4","Step":{"key":"B","kind":"edit","state":"done","files":[{"path":"/w/b","kind":"change","diff":"@@ -1,1 +1,2 @@\n 1\n+2\n","added":1,"removed":0}]}}
Did {"Turn":"#4","Step":{"key":"C","kind":"edit","state":"running","files":[{"path":"/c","kind":"change","diff":"@@ -0,0 +1,1 @@\n+1\n","added":1,"removed":0}]}}
Did {"Turn":"#4","Step":{"key":"C","kind":"edit","state":"running","files":[{"path":"/c","kind":"create","diff":"@@ -0,0 +1,1 @@\n+1\n","added":1,"removed":0}]}}
Did {"Turn":"#4","Step":{"key":"C","kind":"edit","state":"failed","output":"No.","files":[{"path":"/c","kind":"create","diff":"@@ -0,0 +1,1 @@\n+1\n","added":1,"removed":0}]}}
Did {"Turn":"#4","Step":{"key":"D","kind":"edit","state":"running","files":[{"path":"~/d","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n+B\n","added":1,"removed":1}]}}
Did {"Turn":"#4","Step":{"key":"D","kind":"edit","state":"done","files":[{"path":"~/d","kind":"change","diff":"@@ -1,2 +1,2 @@\n a\n-b\n+B\n","added":1,"removed":1}]}}
Did {"Turn":"#4","Step":{"key":"E","kind":"look","state":"running","name":"grep","detail":"x  src"}}
Did {"Turn":"#4","Step":{"key":"E","kind":"look","state":"done","name":"grep","detail":"x  src"}}
Did {"Turn":"#4","Step":{"key":"F","kind":"tool","state":"running","name":"mail.send","input":{"to":"x"}}}
Did {"Turn":"#4","Step":{"key":"F","kind":"tool","state":"done","name":"mail.send","input":{"to":"x"},"output":"Sent."}}
Did {"Turn":"#4","Step":{"key":"#7","kind":"compact","state":"running"}}
Did {"Turn":"#4","Step":{"key":"#7","kind":"compact","state":"done"}}
TurnEnded {"Turn":"#4","State":"done","Say":"Done.","Problem":null}
`},
		// All that a yes allows is shown. A tool that has the name of one of Pi's
		// is shown as what it is, and an approval for that one is none for it.
		"requests": {piReady(
			piUses("A", "bash", `{"command":"make"}`), piAsks("1", "A", "bash", true, `{"command":"make","timeout":5}`),
			driver.Decision{How: driver.ApproveRoom},
			piAsks("2", "B", "bash", true, `{"command":"make"}`),
			piAsks("3", "C", "bash", false, `{"command":"make"}`),
			driver.Decision{How: driver.Approve},
			piAsks("4", "D", "bash", true, `{"command":"make","as":"root"}`),
			driver.Decision{How: driver.Approve},
			piUses("E", "write", `{"path":"e","content":"new\n"}`), piTells(`{"call":"E","text":"new\n","old":"old\n"}`),
			piAsks("5", "E", "write", true, `{"path":"e","content":"new\n"}`),
			driver.Decision{How: driver.Deny, Reason: "Not that."},
			piUsed("E", `"content":[{"type":"text","text":"Not that."}]`, true),
			piAsks("6", "F", "read", false, `{"path":"x"}`),
			`{"type":"extension_ui_request","id":"7","method":"input","title":"letterati","placeholder":"What?"}`,
		), `
Did {"Turn":"#4","Step":{"key":"A","kind":"command","state":"running","command":"make","directory":"/w"}}
Asked {"Turn":"#4","Request":{"id":"#5","step":"A","kind":"command","command":"make","directory":"/w","scope":"make"}}
> {"id":"1","type":"extension_ui_response","value":"{\"ok\":true}"}
> {"id":"#6","type":"get_state"}
Granted {"Grant":{"command":"make"}}
> {"id":"2","type":"extension_ui_response","value":"{\"ok\":true}"}
Asked {"Turn":"#4","Request":{"id":"#7","step":"C","kind":"tool","name":"bash","input":{"command":"make"},"scope":"bash"}}
> {"id":"3","type":"extension_ui_response","value":"{\"ok\":true}"}
> {"id":"#8","type":"get_state"}
Asked {"Turn":"#4","Request":{"id":"#9","step":"D","kind":"command","command":"make","directory":"/w","input":{"as":"root"}}}
> {"id":"4","type":"extension_ui_response","value":"{\"ok\":true}"}
> {"id":"#10","type":"get_state"}
Did {"Turn":"#4","Step":{"key":"E","kind":"edit","state":"running","files":[{"path":"/w/e","kind":"change","diff":"@@ -0,0 +1,1 @@\n+new\n","added":1,"removed":0}]}}
Did {"Turn":"#4","Step":{"key":"E","kind":"edit","state":"running","files":[{"path":"/w/e","kind":"change","diff":"@@ -1,1 +1,1 @@\n-old\n+new\n","added":1,"removed":1}]}}
Asked {"Turn":"#4","Request":{"id":"#11","step":"E","kind":"edit","files":[{"path":"/w/e","kind":"change","diff":"@@ -1,1 +1,1 @@\n-old\n+new\n","added":1,"removed":1}],"scope":"/w/e"}}
> {"id":"5","type":"extension_ui_response","value":"{\"why\":\"DENIED BECAUSE Not that.\"}"}
> {"id":"#12","type":"get_state"}
Did {"Turn":"#4","Step":{"key":"E","kind":"edit","state":"stopped","files":[{"path":"/w/e","kind":"change","diff":"@@ -1,1 +1,1 @@\n-old\n+new\n","added":1,"removed":1}]}}
Asked {"Turn":"#4","Request":{"id":"#13","step":"F","kind":"tool","name":"read","input":{"path":"x"},"scope":"read"}}
> {"id":"7","type":"extension_ui_response","value":"{}"}
`},
		// Of another extension's question the user is told, and it goes on.
		"others": {piReady(
			`{"type":"extension_ui_request","id":"1","method":"select","title":"Which?","options":["a"]}`,
			`{"type":"extension_ui_request","id":"2","method":"input","title":"Name?","placeholder":"{}"}`,
			`{"type":"extension_ui_request","id":"3","method":"notify","message":"Hello."}`,
			`{"type":"extension_error","extensionPath":"/x/mine.ts","event":"input","error":"oh no"}`,
			piSettled,
			`{"type":"extension_error","extensionPath":"/x/mine.ts","event":"input","error":"at rest"}`,
			`{"type":"agent_start"}`, piSays(`{"type":"text","text":"By itself."}`, ""), piSettled,
		), `
> {"cancelled":true,"id":"1","type":"extension_ui_response"}
Did {"Turn":"#4","Step":{"key":"#5","kind":"notice","state":"done","text":"CANNOT ASK Which?"}}
> {"cancelled":true,"id":"2","type":"extension_ui_response"}
Did {"Turn":"#4","Step":{"key":"#6","kind":"notice","state":"done","text":"CANNOT ASK Name?"}}
Did {"Turn":"#4","Step":{"key":"#7","kind":"notice","state":"done","text":"mine.ts: oh no"}}
TurnEnded {"Turn":"#4","State":"done","Say":"","Problem":null}
TurnBegan {"Turn":"#8","Alone":true}
TurnEnded {"Turn":"#8","State":"done","Say":"By itself.","Problem":null}
`},
		"stopped": {piReady(
			piUses("A", "bash", `{"command":"make"}`), piAsks("1", "A", "bash", true, `{"command":"make"}`),
			say("b", "/more", st),
			stop, stop,
			// What came behind it would go on.
			piAnswers("clear_queue", "{}"), piAnswers("prompt/2", `{"disposition":"queued"}`),
			piUsed("A", `"content":[{"type":"text","text":"Operation aborted"}]`, true),
			piTells(`{"took":"b"}`),
			`{"type":"agent_settled","aborted":true}`, piAnswers("abort", "null"),
		), `
Did {"Turn":"#4","Step":{"key":"A","kind":"command","state":"running","command":"make","directory":"/w"}}
Asked {"Turn":"#4","Request":{"id":"#5","step":"A","kind":"command","command":"make","directory":"/w","scope":"make"}}
> {"id":"#6","message":"letterati:{\"input\":\"b\"}\n /more","streamingBehavior":"steer","type":"prompt"}
> {"id":"#7","type":"get_state"}
> {"id":"1","type":"extension_ui_response","value":"{}"}
> {"id":"#8","type":"clear_queue"}
> {"id":"#9","type":"abort"}
Did {"Turn":"#4","Step":{"key":"A","kind":"command","state":"stopped","command":"make","directory":"/w","output":"Operation aborted"}}
> {"id":"#10","type":"clear_queue"}
> {"id":"#11","type":"abort"}
Taken {"Input":"b","Turn":"#4"}
Withdrawn {"Request":"#5"}
TurnEnded {"Turn":"#4","State":"stopped","Say":"","Problem":null}
`},
		"left in the queue": {piReady(
			say("b", "More.", st), piAnswers("get_state/3", piState), piAnswers("prompt/2", `{"disposition":"queued"}`), piSettled, piAnswers("clear_queue", "{}"),
		), `
> {"id":"#5","message":"letterati:{\"input\":\"b\"}\nMore.","streamingBehavior":"steer","type":"prompt"}
> {"id":"#6","type":"get_state"}
> {"id":"#7","type":"clear_queue"}
TurnEnded {"Turn":"#4","State":"done","Say":"","Problem":null}
> {"id":"#8","message":"letterati:{\"input\":\"b\"}\nMore.","streamingBehavior":"steer","type":"prompt"}
> {"id":"#9","type":"get_state"}
`},
		// Nothing is given while it makes its context shorter, which it may do
		// before it begins with what it was given.
		"compacts first": {piOpen(
			say("a", "Do it.", st), piAnswers("get_state", piState),
			`{"type":"compaction_start","reason":"threshold"}`, say("b", "More.", st),
			`{"type":"compaction_end","aborted":false,"errorMessage":"too short"}`,
			piAnswers("prompt", `{"disposition":"started"}`), `{"type":"agent_start"}`, piTells(`{"took":"a"}`), piSettled,
		), `
> {"id":"#1","type":"get_state"}
> {"id":"#2","message":"letterati:{\"input\":\"a\"}\nDo it.","streamingBehavior":"steer","type":"prompt"}
> {"id":"#3","type":"get_state"}
TurnBegan {"Turn":"#4","Alone":false}
Did {"Turn":"#4","Step":{"key":"#5","kind":"compact","state":"running"}}
Did {"Turn":"#4","Step":{"key":"#5","kind":"compact","state":"failed"}}
Did {"Turn":"#4","Step":{"key":"#6","kind":"notice","state":"done","text":"too short"}}
> {"id":"#7","message":"letterati:{\"input\":\"b\"}\nMore.","streamingBehavior":"steer","type":"prompt"}
> {"id":"#8","type":"get_state"}
Opened {"Session":"s1"}
Taken {"Input":"a","Turn":"#4"}
TurnEnded {"Turn":"#4","State":"done","Say":"","Problem":null}
`},
		"settings": {piOpen(
			say("a", "Do it.", driver.Settings{Model: "p/x/m2", Effort: "high", Free: true}),
			piAnswers("prompt", `{"disposition":"handled"}`), piAnswers("set_model", "{}"), piAnswers("set_thinking_level", "null"),
			piAnswers("get_state", piState), piAnswers("prompt", `{"disposition":"started"}`), `{"type":"agent_start"}`, piTells(`{"took":"a"}`),
			piAsks("1", "A", "bash", true, `{"command":"make"}`), piSettled,
			"# back",
			say("b", "Again.", driver.Settings{Model: "p/m2"}), piAnswers("prompt", `{"disposition":"handled"}`),
			piAnswers("set_model", "{}"), piRefuses("set_thinking_level", "no such level"),
		), `
> {"id":"#1","type":"get_state"}
> {"id":"#2","message":"letterati:{\"free\":true}\n","streamingBehavior":"steer","type":"prompt"}
> {"id":"#3","modelId":"x/m2","provider":"p","type":"set_model"}
> {"id":"#4","level":"high","type":"set_thinking_level"}
> {"id":"#5","message":"letterati:{\"input\":\"a\"}\nDo it.","streamingBehavior":"steer","type":"prompt"}
> {"id":"#6","type":"get_state"}
TurnBegan {"Turn":"#7","Alone":false}
Opened {"Session":"s1"}
Taken {"Input":"a","Turn":"#7"}
> {"id":"1","type":"extension_ui_response","value":"{\"ok\":true}"}
TurnEnded {"Turn":"#7","State":"done","Say":"","Problem":null}
# back
> {"id":"#8","message":"letterati:{\"free\":false}\n","streamingBehavior":"steer","type":"prompt"}
> {"id":"#9","modelId":"m2","provider":"p","type":"set_model"}
> {"id":"#10","level":"max","type":"set_thinking_level"}
> {"id":"#11","message":"letterati:{\"input\":\"b\"}\nAgain.","streamingBehavior":"steer","type":"prompt"}
> {"id":"#12","type":"get_state"}
`},
		// Without the extension nothing would be asked, so nothing is said.
		"no extension": {told{
			say("a", "Do it.", st), piAnswers("get_state", piState), say("b", "Do it.", st), piAnswers("get_state", piState),
		}, `
> {"id":"#1","type":"get_state"}
TurnBegan {"Turn":"#2","Alone":false}
Taken {"Input":"a","Turn":"#2"}
TurnEnded {"Turn":"#2","State":"failed","Say":"","Problem":{"kind":"other","detail":"Pi did not load Letterati's extension."}}
> {"id":"#3","type":"get_state"}
TurnBegan {"Turn":"#4","Alone":false}
Taken {"Input":"b","Turn":"#4"}
TurnEnded {"Turn":"#4","State":"failed","Say":"","Problem":{"kind":"other","detail":"Pi did not load Letterati's extension."}}
`},
		"free is not heard": {piOpen(
			say("a", "Do it.", driver.Settings{Free: true}), piAnswers("prompt", `{"disposition":"started"}`), piAnswers("get_state", piState),
		), `
> {"id":"#1","type":"get_state"}
> {"id":"#2","message":"letterati:{\"free\":true}\n","streamingBehavior":"steer","type":"prompt"}
> {"id":"#3","type":"get_state"}
TurnBegan {"Turn":"#4","Alone":false}
Taken {"Input":"a","Turn":"#4"}
TurnEnded {"Turn":"#4","State":"failed","Say":"","Problem":{"kind":"other","detail":"Pi did not load Letterati's extension."}}
`},
		"signed out": {piOpen(
			say("a", "Do it.", st), piAnswers("get_state", piState), piRefuses("prompt", "No API key found for the selected model."),
		), `
> {"id":"#1","type":"get_state"}
> {"id":"#2","message":"letterati:{\"input\":\"a\"}\nDo it.","streamingBehavior":"steer","type":"prompt"}
> {"id":"#3","type":"get_state"}
> {"id":"#4","message":"letterati:{\"leave\":true}\n","streamingBehavior":"steer","type":"prompt"}
TurnBegan {"Turn":"#5","Alone":false}
Taken {"Input":"a","Turn":"#5"}
TurnEnded {"Turn":"#5","State":"failed","Say":"","Problem":{"kind":"signed_out","detail":"No API key found for the selected model."}}
`},
		"fails": {piReady(
			`{"type":"auto_retry_start","errorMessage":"503 overloaded"}`,
			piSays(``, `,"stopReason":"error","errorMessage":"429 You exceeded your current quota"`), piSettled,
		), `
Did {"Turn":"#4","Step":{"key":"#5","kind":"notice","state":"done","text":"503 overloaded"}}
TurnEnded {"Turn":"#4","State":"failed","Say":"","Problem":{"kind":"limit","detail":"429 You exceeded your current quota"}}
`},
	} {
		t.Run(name, func(t *testing.T) {
			c.told.check(t, driver.Pi(), driver.Open{Directory: "/w"}, c.want)
		})
	}
}

// piRun runs what a session is started with, on a machine whose Pi is
// testdata/pi.mjs.
func piRun(t *testing.T, o driver.Open, more string) (output, errors string, code int) {
	t.Helper()
	dir, bin := t.TempDir(), t.TempDir()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	stub, err := filepath.Abs("testdata/pi.mjs")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		filepath.Join(bin, "pi"):    "#!/bin/sh\nexec '" + node + "' '" + stub + "' \"$@\" " + more + "\n",
		filepath.Join(dir, "there"): "old",
	} {
		if err := os.WriteFile(name, []byte(text), 0o700); err != nil { //nolint:gosec // one of them is a program
			t.Fatal(err)
		}
	}
	said := filepath.Join(bin, "err ors")
	cmd := exec.CommandContext(t.Context(), "sh", "-c", driver.Pi().Command(o, "'"+said+"'")) //nolint:gosec // that is what is tested
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, _ := cmd.Output()
	b, _ := os.ReadFile(said) //nolint:gosec // our own
	return string(out), string(b), cmd.ProcessState.ExitCode()
}

// Whatever the extension does not know for harmless it asks about, and without
// a clear yes nothing is done.
func TestPiExtension(t *testing.T) {
	out, said, code := piRun(t, driver.Open{
		Session: "s1", Instructions: "It's \"quoted\"\nand has $lines and `ticks`.",
		Tools: &driver.Tools{Name: "room", Command: []string{"/bin/it's", "a b"}, Has: []string{"room_say"}},
	}, "")
	if code != 0 || said != "" {
		t.Fatalf("it ended with %d: %s", code, said)
	}
	if want := strings.TrimSpace(`
server room {"command":"/bin/it's","args":["a b"],"exposure":"direct","description":"letterati"}
new: {"hello":{"session":"s1","messages":0,"now":{"model":"p/last","effort":"high"},"own":{"model":"p/last","effort":"high"},"efforts":{}}}
gone on with: {"hello":{"session":"s1","messages":1,"now":{"model":"p/last","effort":"high"},"own":{"model":"p/first","effort":"low"},"efforts":{}}}
how long: {"context":{"tokens":5000,"window":200000,"limit":183616}} {"context":{"tokens":5000,"window":200000,"limit":150000}} {"context":{"tokens":0,"window":200000,"limit":0}}
instructions: {"letterati":"It's \"quoted\"\nand has $lines and ` + "`ticks`" + `."}
a command: asks, goes on
letterati {"call":"c","name":"bash","own":true,"input":{"command":"make"}}
and stays what it was: make
refused: asks, blocked (Not that.)
without an answer: asks, blocked (undefined)
not quite a yes: asks, blocked (undefined)
not understood: asks, blocked with an error
an error: asks, blocked with an error
read: goes on
grep: goes on
find: goes on
ls: goes on
read of another: asks, blocked (undefined)
read of another package: asks, blocked (undefined)
a room tool: goes on
a room tool of another server: asks, blocked (undefined)
a room tool of an extension: asks, blocked (undefined)
another tool of the server: asks, blocked (undefined)
an unknown tool: asks, blocked (undefined)
a new file: asks, blocked (undefined) {"call":"c","text":"x","old":null}
a file: asks, blocked (undefined) {"call":"c","text":"x","old":"old"}
a directory: asks, blocked (undefined) {"call":"c","text":"x"}
{"action":"transform","text":"Hello.\nYou."}
{"action":"transform","text":"More."}
begins with {"took":"1"} |  | {"took":"2"}
again: {"action":"handled"} {"had":"1"}
{"action":"handled"}
free: goes on
{"action":"handled"}
not free: asks, blocked (undefined)
shutdown
{"action":"handled"}
`); strings.TrimSpace(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	if _, said, code := piRun(t, driver.Open{}, "--old"); code != 127 || !strings.Contains(said, "too old") {
		t.Errorf("an old one ends with %d: %s", code, said)
	}
}

func TestPiLook(t *testing.T) {
	look := func(out string, code int) (driver.Standing, error) {
		return driver.Pi().Look(func(string, string) (string, int, error) { return out, code, nil })
	}
	st, err := look(`1.11.0
{"type":"extension_ui_request","method":"notify","message":"Hello."}
{"type":"response","command":"get_state","success":true,"data":{"model":{"provider":"p","id":"x/b"},"thinkingLevel":"high"}}
{"type":"response","command":"get_available_models","success":true,"data":{"models":[
`+"", 0)
	if err == nil {
		t.Errorf("half an answer is %+v", st)
	}
	st, err = look(`1.11.0
{"type":"response","command":"get_state","success":true,"data":{"model":{"provider":"p","id":"x/b"},"thinkingLevel":"high"}}
{"type":"response","command":"get_available_models","success":true,"data":{"models":[{"provider":"q","id":"a"},{"provider":"p","id":"x/b","name":"B","reasoning":true,"thinkingLevelMap":{"off":null,"max":"most"}}]}}
`, 0)
	want := driver.Standing{Installed: true, Version: "1.11.0", SignedIn: true, Model: "p/x/b", Effort: "high", Models: []driver.Model{
		{ID: "q/a", Name: "a", Provider: "q"},
		{ID: "p/x/b", Name: "B", Provider: "p", Efforts: []string{"minimal", "low", "medium", "high", "max"}, Default: true},
	}}
	if err != nil || !reflect.DeepEqual(st, want) {
		t.Errorf("it stands %+v %v", st, err)
	}
	// Without a key it has a name for no model.
	if st, err = look(`1.11.0
{"type":"response","command":"get_state","success":true,"data":{"model":{"provider":"unknown","id":"unknown"},"thinkingLevel":"off"}}
{"type":"response","command":"get_available_models","success":true,"data":{"models":[]}}
`, 0); err != nil || !reflect.DeepEqual(st, driver.Standing{Installed: true, Version: "1.11.0"}) {
		t.Errorf("signed out it stands %+v %v", st, err)
	}
	if st, err = look("0.87.1\nError: Unknown option: --no-mcp\n", 1); err != nil || st.Installed {
		t.Errorf("an old one stands %+v %v", st, err)
	}
	if st, err = look("1.11.0\nError: it broke\n", 1); err == nil {
		t.Errorf("a broken one stands %+v", st)
	}
}
