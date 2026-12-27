package driver_test

import (
	"fmt"
	"testing"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

const (
	agySign = `{"jsonrpc":"2.0","error":{"code":-32601,"message":"Method not found"},"id":"<_letterati/sign>"}`
	agyRest = `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"<session/prompt>"}`
	// agyUsage comes with each answer of the model's.
	agyUsage = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"usage_update","used":1,"size":9}}}`
)

// agyDone answers a prompt.
func agyDone(n int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"<session/prompt/%d>"}`, n)
}

func agyOptions(model, effort string) string {
	return `"configOptions":[{"id":"model","category":"model","currentValue":"` + model + `","options":[{"value":"m1"},{"value":"m2"}]},{"id":"thought_level","category":"thought_level","currentValue":"` + effort + `","options":[{"value":"low"},{"value":"high"}]}]`
}

func agySet(model, effort string) string {
	return `{"jsonrpc":"2.0","result":{` + agyOptions(model, effort) + `},"id":"<session/set_config_option>"}`
}

func agyTold(update string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{` + update + `}}}`
}

func agySays(id, text string) string {
	return agyTold(`"sessionUpdate":"agent_message_chunk","messageId":"` + id + `","content":{"type":"text","text":"` + text + `"}`)
}

// agyUses is a tool as it is first told of, agyUsed what comes of it.
func agyUses(call string) string {
	return agyTold(`"sessionUpdate":"tool_call","status":"in_progress",` + call)
}

func agyUsed(status, call, content string) string {
	return agyTold(fmt.Sprintf(`"sessionUpdate":"tool_call_update","status":"%s",%s,"content":[%s]`, status, call, content))
}

func agyAsks(id, call, options string) string {
	return `{"jsonrpc":"2.0","id":"` + id + `","method":"session/request_permission","params":{"sessionId":"s1","toolCall":{` + call + `},"options":[` + options + `]}}`
}

func agyRuns(id, command, more string) string {
	return fmt.Sprintf(`"toolCallId":"%s","name":"run_command","kind":"execute","title":"%s","rawInput":{"CommandLine":"%s","WaitMsBeforeAsync":500,"toolSummary":"Because"%s}`, id, command, command, more)
}

func agyText(text string) string {
	return `{"type":"content","content":{"type":"text","text":"` + text + `"}}`
}

func agyExit(code int, text string) string {
	return fmt.Sprintf(`{"type":"content","content":{"type":"text","text":"%s"}}],"rawOutput":{"exit_code":%d},"locations":[`, text, code)
}

const agyBoth = `{"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"}`

// agyReady is how a conversation with Antigravity begins, up to the first turn.
func agyReady(more ...any) told {
	return append(told{
		`{"command":{"name":"model","data":{"id":"m1-low","effort":"low"}}}`,
		`{"jsonrpc":"2.0","result":{"protocolVersion":1},"id":"<initialize>"}`,
		`{"jsonrpc":"2.0","result":{"sessionId":"s1",` + agyOptions("m1", "low") + `},"id":"<session/new>"}`,
		say("a", "Do it.", driver.Settings{}),
		agySign,
		"# from here",
	}, more...)
}

func TestAntigravity(t *testing.T) {
	edits := `"toolCallId":"C","name":"edit_file","kind":"edit","title":"File a","locations":[{"path":"/w/a"}]`
	edit := `"toolCallId":"E","name":"edit_file","kind":"edit","title":"File a","locations":[{"path":"/w/a"}],"rawInput":{"Path":"/w/a","Target":"b","Replacement":"B"}`
	for name, c := range map[string]struct {
		told told
		want string
	}{
		"steps": {agyReady(
			agySays("step-1", "\\n\\nFirst"), agySays("step-1", " this."), agyUsage,
			agyUses(edit),
			agyUsed("completed", edit, `{"type":"diff","path":"/w/a","oldText":"1\n2\n3\n4\nb\n6\n7\n8\n9\n","newText":"1\n2\n3\n4\nB\n6\n7\n8\n9\n"}`),
			agyUses(agyRuns("A", "make", "")),
			agyUsed("completed", agyRuns("A", "make", ""), agyExit(3, "Command exited with code 3.\\n\\nCommand output:\\nout\\r\\n")),
			agyUses(agyRuns("B", "true", "")),
			agyUsed("completed", agyRuns("B", "true", ""), agyExit(0, "Command exited with code 0.\\n\\nNo output from the command.")),
			agyUses(agyRuns("C", "seq 9", "")),
			agyUsed("completed", agyRuns("C", "seq 9", ""), agyExit(0, "The tool's output was truncated due to being too long. You can find the full output in a file at file:///o%20ut/C.txt.\\n\\nHere is a preview with the middle of the output truncated:\\nCommand exited with code 0.\\n\\nCommand output:\\n1\\n")),
			agySays("step-2", "Done."), agyUsage, agyRest,
		), `
Did {"Turn":"#5","Step":{"key":"#6","kind":"words","state":"done","text":"First this."}}
Did {"Turn":"#5","Step":{"key":"E","kind":"edit","state":"running","files":[{"path":"/w/a","kind":"change","added":0,"removed":0}]}}
Did {"Turn":"#5","Step":{"key":"E","kind":"edit","state":"done","files":[{"path":"/w/a","kind":"change","diff":"@@ -2,7 +2,7 @@\n 2\n 3\n 4\n-b\n+B\n 6\n 7\n 8\n","added":1,"removed":1}]}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"make"}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"failed","command":"make","exit_code":3,"output":"out\n"}}
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"running","command":"true"}}
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"done","command":"true","exit_code":0}}
Did {"Turn":"#5","Step":{"key":"C","kind":"command","state":"running","command":"seq 9"}}
Did {"Turn":"#5","Step":{"key":"C","kind":"command","state":"done","command":"seq 9","exit_code":0,"output":"1\n","cut":true,"more":"/o ut/C.txt"}}
TurnEnded {"Turn":"#5","State":"done","Say":"Done.","Problem":null}
`},
		// All that a yes allows is shown, and only what is shown whole can be
		// allowed for the room.
		"requests": {agyReady(
			agyAsks("1", agyRuns("A", "serve", `,"IsDaemon":true`), agyBoth),
			driver.Decision{How: driver.Approve},
			agySign,
			agyAsks("2", agyRuns("B", "make", `,"Cwd":"/w/sub"`), agyBoth),
			driver.Decision{How: driver.ApproveRoom},
			agySign,
			agyAsks("3", agyRuns("C", "make", `,"Cwd":"/w/sub"`), agyBoth),
			agyAsks("4", agyRuns("D", "make", ""), `{"optionId":"always","kind":"allow_always"},{"optionId":"deny","kind":"reject_once"}`),
			agyAsks("5", edit+`,"content":[{"type":"diff","path":"/w/a","oldText":"b","newText":"B"}]`, agyBoth),
			driver.Decision{How: driver.Approve},
			agyAsks("6", `"toolCallId":"F","name":"mcp_letterati_room_say","kind":"other","title":"Run it","rawInput":{"text":"Hm.","toolSummary":"Because"}`, agyBoth),
			agyAsks("7", `"toolCallId":"G","name":"mcp_mail_send","kind":"other","title":"Run it","rawInput":{"to":"x"}`, agyBoth),
			`{"jsonrpc":"2.0","id":"8","method":"fs/read_text_file","params":{"sessionId":"s1","path":"/w/a"}}`,
		), `
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"serve"}}
Asked {"Turn":"#5","Request":{"id":"#6","step":"A","kind":"command","command":"serve","input":{"IsDaemon":true},"why":"Because"}}
> {"id":"1","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
> {"id":"#7","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"running","command":"make","directory":"/w/sub"}}
Asked {"Turn":"#5","Request":{"id":"#8","step":"B","kind":"command","command":"make","directory":"/w/sub","why":"Because","scope":"make"}}
> {"id":"2","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
> {"id":"#9","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Granted {"Grant":{"command":"make","directory":"/w/sub"}}
> {"id":"3","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
Did {"Turn":"#5","Step":{"key":"C","kind":"command","state":"running","command":"make","directory":"/w/sub"}}
> {"id":"4","jsonrpc":"2.0","result":{"outcome":{"optionId":"deny","outcome":"selected"}}}
Did {"Turn":"#5","Step":{"key":"D","kind":"command","state":"running","command":"make"}}
Did {"Turn":"#5","Step":{"key":"#10","kind":"notice","state":"done","text":"CANNOT ASK Antigravity"}}
Did {"Turn":"#5","Step":{"key":"E","kind":"edit","state":"running","files":[{"path":"/w/a","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n\\ No newline at end of file\n+B\n\\ No newline at end of file\n","added":1,"removed":1}]}}
Asked {"Turn":"#5","Request":{"id":"#11","step":"E","kind":"edit","files":[{"path":"/w/a","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n\\ No newline at end of file\n+B\n\\ No newline at end of file\n","added":1,"removed":1}],"scope":"/w/a"}}
> {"id":"5","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
> {"id":"#12","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
> {"id":"6","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
Did {"Turn":"#5","Step":{"key":"F","kind":"tool","state":"running","name":"room_say","input":{"text":"Hm."}}}
Did {"Turn":"#5","Step":{"key":"G","kind":"tool","state":"running","name":"mcp_mail_send","input":{"to":"x"}}}
Asked {"Turn":"#5","Request":{"id":"#13","step":"G","kind":"tool","name":"mcp_mail_send","input":{"to":"x"},"scope":"mcp_mail_send"}}
> {"error":{"code":-32601,"message":"not supported: fs/read_text_file"},"id":"8","jsonrpc":"2.0"}
Did {"Turn":"#5","Step":{"key":"#14","kind":"notice","state":"done","text":"CANNOT ASK Antigravity"}}
`},
		// It says of the tools of a server that they are commands.
		"tools of servers": {agyReady(
			agyAsks("1", `"toolCallId":"A","name":"call_mcp_tool","kind":"execute","title":"MCP Tool room_say","rawInput":{"Arguments":{"text":"Hm."},"ServerName":"letterati","ToolName":"room_say"}`, agyBoth),
			agyAsks("2", `"toolCallId":"B","name":"call_mcp_tool","kind":"execute","title":"MCP Tool room_say","rawInput":{"Arguments":{"to":"x"},"ServerName":"mail","ToolName":"room_say"}`, agyBoth),
		), `
> {"id":"1","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
Did {"Turn":"#5","Step":{"key":"A","kind":"tool","state":"running","name":"room_say","input":{"text":"Hm."}}}
Did {"Turn":"#5","Step":{"key":"B","kind":"tool","state":"running","name":"mail.room_say","input":{"to":"x"}}}
Asked {"Turn":"#5","Request":{"id":"#6","step":"B","kind":"tool","name":"mail.room_say","input":{"to":"x"},"scope":"mail.room_say"}}
`},
		// Of a file it overwrites it tells only when that is done what was in it.
		"edits": {agyReady(
			agyAsks("3", edits+`,"rawInput":{"Path":"/w/a","Edits":[{"Target":"b","Replacement":"B"},{"Target":"m","Replacement":"M"}]},"content":[{"type":"diff","path":"/w/a","oldText":"b\n","newText":"B\n"},{"type":"diff","path":"/w/a","oldText":"m\n","newText":"M\n"}]`, agyBoth),
			driver.Decision{How: driver.Approve},
			agyUsed("completed", edits, `{"type":"diff","path":"/w/a","oldText":"a\nb\nc\nd\ne\nf\ng\nh\ni\nm\nn\n","newText":"a\nB\nc\nd\ne\nf\ng\nh\ni\nM\nn\n"}`),
			agyAsks("4", `"toolCallId":"D","name":"edit_file","kind":"edit","title":"File a","rawInput":{"Path":"/w/a","Edits":[{"Target":"b","Replacement":"B","AllowMultiple":true}]},"content":[{"type":"diff","path":"/w/a","oldText":"b\n","newText":"B\n"}]`, agyBoth),
			driver.Decision{How: driver.Approve},
			agyAsks("5", `"toolCallId":"E","name":"write_file","kind":"edit","title":"File a","rawInput":{"Path":"/w/a","Content":"x\n","Overwrite":true},"content":[{"type":"diff","path":"/w/a","newText":"x\n"}]`, agyBoth),
			driver.Decision{How: driver.Approve},
			agyAsks("6", agyRuns("F", "make", `,"NotificationTimeoutSeconds":30`), agyBoth),
		), `
Did {"Turn":"#5","Step":{"key":"C","kind":"edit","state":"running","files":[{"path":"/w/a","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n+B\n@@ -1,1 +1,1 @@\n-m\n+M\n","added":2,"removed":2}]}}
Asked {"Turn":"#5","Request":{"id":"#6","step":"C","kind":"edit","files":[{"path":"/w/a","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n+B\n@@ -1,1 +1,1 @@\n-m\n+M\n","added":2,"removed":2}],"scope":"/w/a"}}
> {"id":"3","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
> {"id":"#7","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"C","kind":"edit","state":"done","files":[{"path":"/w/a","kind":"change","diff":"@@ -1,5 +1,5 @@\n a\n-b\n+B\n c\n d\n e\n@@ -7,5 +7,5 @@\n g\n h\n i\n-m\n+M\n n\n","added":2,"removed":2}]}}
Did {"Turn":"#5","Step":{"key":"D","kind":"edit","state":"running","files":[{"path":"/w/a","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n+B\n","added":1,"removed":1}]}}
Asked {"Turn":"#5","Request":{"id":"#8","step":"D","kind":"edit","files":[{"path":"/w/a","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n+B\n","added":1,"removed":1}],"input":{"Edits":[{"Target":"b","Replacement":"B","AllowMultiple":true}]}}}
> {"id":"4","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
> {"id":"#9","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"E","kind":"edit","state":"running","files":[{"path":"/w/a","kind":"change","diff":"@@ -0,0 +1,1 @@\n+x\n","added":1,"removed":0}]}}
Asked {"Turn":"#5","Request":{"id":"#10","step":"E","kind":"edit","files":[{"path":"/w/a","kind":"change","diff":"@@ -0,0 +1,1 @@\n+x\n","added":1,"removed":0}],"input":{"Overwrite":true}}}
> {"id":"5","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
> {"id":"#11","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"F","kind":"command","state":"running","command":"make"}}
Asked {"Turn":"#5","Request":{"id":"#12","step":"F","kind":"command","command":"make","why":"Because","scope":"make"}}
`},
		// The reason comes when the program has stopped for the refusal, and it
		// goes on in the same turn.
		"refusals": {agyReady(
			agyAsks("1", agyRuns("A", "make", ""), agyBoth),
			driver.Decision{How: driver.Deny, Reason: "Not now."},
			agySign,
			agyUsed("failed", agyRuns("A", "make", ""), agyText("denied")),
			agyRest,
			agySign,
			agySign,
			agySays("step-1", "So not."),
			agyUsage,
			agyRest,
		), `
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"make"}}
Asked {"Turn":"#5","Request":{"id":"#6","step":"A","kind":"command","command":"make","why":"Because","scope":"make"}}
> {"id":"1","jsonrpc":"2.0","result":{"outcome":{"optionId":"deny","outcome":"selected"}}}
> {"id":"#7","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"stopped","command":"make","output":"denied"}}
> {"id":"#8","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"DENIED BECAUSE Not now.","type":"text"}],"sessionId":"s1"}}
> {"id":"#9","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
TurnEnded {"Turn":"#5","State":"done","Say":"So not.","Problem":null}
`},
		// What is said while the user is asked waits for the answer, and what
		// comes too late for a turn begins the next.
		"said meanwhile": {agyReady(
			agyAsks("1", agyRuns("A", "make", ""), agyBoth),
			say("b", "And that.", driver.Settings{}),
			driver.Decision{How: driver.Approve},
			agySign,
			agyDone(1),
			agySign,
			agySays("step-1", "Both."),
			say("c", "This too.", driver.Settings{}),
			`{"jsonrpc":"2.0","error":{"code":-32603,"message":"Can't add this prompt to session s1"},"id":"<session/prompt/3>"}`,
			agySign,
			"# and then",
			agyDone(2),
			agySign, agyDone(4),
		), `
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"make"}}
Asked {"Turn":"#5","Request":{"id":"#6","step":"A","kind":"command","command":"make","why":"Because","scope":"make"}}
> {"id":"1","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
> {"id":"#7","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
> {"id":"#8","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"And that.","type":"text"}],"sessionId":"s1"}}
> {"id":"#9","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Taken {"Input":"b","Turn":"#5"}
> {"id":"#10","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"This too.","type":"text"}],"sessionId":"s1"}}
> {"id":"#11","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
# and then
> {"id":"#12","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"This too.","type":"text"}],"sessionId":"s1"}}
> {"id":"#13","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"done","command":"make"}}
TurnEnded {"Turn":"#5","State":"done","Say":"Both.","Problem":null}
TurnBegan {"Turn":"#14","Alone":false}
Taken {"Input":"c","Turn":"#14"}
TurnEnded {"Turn":"#14","State":"done","Say":"","Problem":null}
`},
		// Of a subagent nothing is told but what it asks for.
		"subagents": {agyReady(
			agyUses(`"toolCallId":"S","name":"invoke_subagent","kind":"other","title":"Run it","rawInput":{"Role":"Looker","TypeName":"self","Prompt":"Look."}`),
			agyUsed("completed", `"toolCallId":"S","name":"invoke_subagent","kind":"other","title":"Run it","rawInput":{"Role":"Looker","TypeName":"self","Prompt":"Look."}`, ""),
			agyAsks("1", agyRuns("s2:A", "make", ""), agyBoth),
			driver.Decision{How: driver.Deny},
			agySign,
			agyDone(1), agyDone(2),
		), `
Did {"Turn":"#5","Step":{"key":"S","kind":"agent","state":"running","name":"Looker","text":"Look."}}
Did {"Turn":"#5","Step":{"key":"s2:A","parent":"S","kind":"command","state":"running","command":"make"}}
Asked {"Turn":"#5","Request":{"id":"#6","step":"s2:A","kind":"command","command":"make","why":"Because","scope":"make"}}
> {"id":"1","jsonrpc":"2.0","result":{"outcome":{"optionId":"deny","outcome":"selected"}}}
> {"id":"#7","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
> {"id":"#8","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"DENIED","type":"text"}],"sessionId":"s1"}}
> {"id":"#9","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"s2:A","parent":"S","kind":"command","state":"stopped","command":"make"}}
Did {"Turn":"#5","Step":{"key":"S","kind":"agent","state":"unanswered","name":"Looker","text":"Look."}}
TurnEnded {"Turn":"#5","State":"done","Say":"","Problem":null}
`},
		"one of several is ended": {agyReady(
			agyUses(agyRuns("call_a", "serve", `,"IsDaemon":true`)), agyUsage,
			agyUses(`"toolCallId":"S","name":"invoke_subagent","kind":"other","title":"Run it","rawInput":{"Role":"Looker","TypeName":"self","Prompt":"Look."}`),
			agyAsks("1", agyRuns("s2:call_b", "make", ""), agyBoth),
			"# from here",
			endOne("call_a"),
			agyUsed("failed", agyRuns("call_a", "serve", `,"IsDaemon":true`), agyExit(-1, "Command was terminated by signal or canceled.")),
			endOne("S"),
			`{"jsonrpc":"2.0","error":{"code":-32601,"message":"Method not found"},"id":"<_letterati/sign>"}`,
		), `
$ a command
Did {"Turn":"#5","Step":{"key":"call_a","kind":"command","state":"stopped","command":"serve"}}
> {"id":"1","jsonrpc":"2.0","result":{"outcome":{"outcome":"cancelled"}}}
> {"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s2"}}
> {"id":"#7","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Withdrawn {"Request":"#6"}
> {"id":"#8","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"STOPPED 'serve', Looker","type":"text"}],"sessionId":"s1"}}
> {"id":"#9","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"s2:call_b","parent":"S","kind":"command","state":"stopped","command":"make"}}
Did {"Turn":"#5","Step":{"key":"S","kind":"agent","state":"stopped","name":"Looker","text":"Look."}}
`},
		// The turn stays open for a command that the model does not wait for.
		"one that the turn waits for is ended": {agyReady(
			agyUses(agyRuns("call_a", "make", `,"IsDaemon":false`)),
			agySays("step-1", "It runs."), agyUsage,
			func(s driver.Session) driver.Result {
				if all := s.Tasks(); len(all) == 1 {
					return s.End(all[0].Key)
				}
				return driver.Result{}
			},
			agyUsed("failed", agyRuns("call_a", "make", `,"IsDaemon":false`), agyExit(-1, "Command was terminated by signal or canceled.")),
		), `
Did {"Turn":"#5","Step":{"key":"call_a","kind":"command","state":"running","command":"make"}}
$ a command
> {"id":"#6","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"STOPPED 'make'","type":"text"}],"sessionId":"s1"}}
> {"id":"#7","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"call_a","kind":"command","state":"stopped","command":"make"}}
`},
		// An answer that is quicker than the sign is no less of an answer.
		"quick": {agyReady(
			agySays("step-1", "Done."), agyUsage, agyRest,
			"# the next",
			say("b", "More.", driver.Settings{}),
			agySays("step-2", "Here"), agySign, agySays("step-2", " it is."), agyUsage, agyRest,
		), `
TurnEnded {"Turn":"#5","State":"done","Say":"Done.","Problem":null}
# the next
> {"id":"#6","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"More.","type":"text"}],"sessionId":"s1"}}
> {"id":"#7","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
TurnBegan {"Turn":"#8","Alone":false}
Taken {"Input":"b","Turn":"#8"}
TurnEnded {"Turn":"#8","State":"done","Say":"Here it is.","Problem":null}
`},
		"by itself": {agyReady(
			agyUses(agyRuns("A", "serve", `,"IsDaemon":true`)),
			agySays("step-1", "It runs."), agyUsage, agyRest,
			agyUsed("completed", agyRuns("A", "serve", `,"IsDaemon":true`), agyExit(0, "Duration: 8s\\nCommand exited with code 0.\\n\\nCommand output:\\nbye\\r\\n")),
			"# its own turn",
			agySays("step-2", "It ended."), agyUsage,
			agyUses(agyRuns("B", "make", "")),
			agyTold(`"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"### Session"}`), agyRest,
			"# not over yet",
			agyUsed("completed", agyRuns("B", "make", ""), agyExit(0, "Command exited with code 0.")),
			agySays("step-3", "All done."), agyUsage,
			agyTold(`"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"### Session"}`), agyRest,
		), `
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"serve"}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"done","command":"serve"}}
TurnEnded {"Turn":"#5","State":"done","Say":"It runs.","Problem":null}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"done","command":"serve","exit_code":0,"output":"bye\n"}}
# its own turn
TurnBegan {"Turn":"#6","Alone":true}
> {"id":"#7","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"/usage","type":"text"}],"sessionId":"s1"}}
Did {"Turn":"#6","Step":{"key":"#8","kind":"words","state":"done","text":"It ended."}}
Did {"Turn":"#6","Step":{"key":"B","kind":"command","state":"running","command":"make"}}
# not over yet
Did {"Turn":"#6","Step":{"key":"B","kind":"command","state":"done","command":"make","exit_code":0}}
> {"id":"#9","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"/usage","type":"text"}],"sessionId":"s1"}}
TurnEnded {"Turn":"#6","State":"done","Say":"All done.","Problem":null}
`},
		"failures": {agyReady(
			agySays("step-1", "\\n⚠ Individual quota reached.\\n"), agyRest,
			agySays("step-2", "It ended."), agySays("step-3", "\\n⚠ There was a network issue connecting to the server.\\n"), agyRest,
			say("b", "Again.", driver.Settings{}), agySign,
			`{"jsonrpc":"2.0","result":{"stopReason":"refusal"},"id":"<session/prompt>"}`,
		), `
TurnEnded {"Turn":"#5","State":"failed","Say":"","Problem":{"kind":"limit","detail":"Individual quota reached."}}
TurnBegan {"Turn":"#6","Alone":true}
> {"id":"#7","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"/usage","type":"text"}],"sessionId":"s1"}}
Did {"Turn":"#6","Step":{"key":"#8","kind":"words","state":"done","text":"It ended."}}
TurnEnded {"Turn":"#6","State":"failed","Say":"","Problem":{"kind":"busy","detail":"There was a network issue connecting to the server."}}
> {"id":"#9","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"Again.","type":"text"}],"sessionId":"s1"}}
> {"id":"#10","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
TurnBegan {"Turn":"#11","Alone":false}
Taken {"Input":"b","Turn":"#11"}
TurnEnded {"Turn":"#11","State":"failed","Say":"","Problem":{"kind":"other","detail":"refusal"}}
`},
		"stops": {agyReady(
			agyUses(agyRuns("A", "make", "")),
			stop,
			agyUsed("failed", agyRuns("A", "make", ""), agyExit(-1, "Command was terminated by signal or canceled.\\n\\nNo output from the command.")),
			`{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"<session/prompt>"}`,
			agySign,
			"# one right behind its prompt",
			say("b", "Again.", driver.Settings{}), agySign,
			stop,
			agySays("step-1", "I beg"),
			`{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"<session/prompt>"}`,
		), `
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"make"}}
> {"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}
> {"id":"#6","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"stopped","command":"make"}}
TurnEnded {"Turn":"#5","State":"stopped","Say":"","Problem":null}
# one right behind its prompt
> {"id":"#7","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"Again.","type":"text"}],"sessionId":"s1"}}
> {"id":"#8","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
TurnBegan {"Turn":"#9","Alone":false}
Taken {"Input":"b","Turn":"#9"}
> {"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}
> {"id":"#10","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
> {"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}
> {"id":"#11","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
Did {"Turn":"#9","Step":{"key":"#12","kind":"words","state":"done","text":"I beg"}}
TurnEnded {"Turn":"#9","State":"stopped","Say":"","Problem":null}
`},
		"settings": {agyReady(
			agyRest,
			say("b", "/compact", driver.Settings{Model: "m2", Effort: "high", Free: true}),
			agySet("m2", "low"), agySet("m2", "high"), agySign,
			agyAsks("1", agyRuns("A", "make", ""), agyBoth),
			agyRest,
			"# its own again",
			say("c", "Go.", driver.Settings{}),
			agySet("m1", "high"), agySet("m1", "low"), agySign, agyRest,
			say("d", "Go.", driver.Settings{Model: "m9"}),
			`{"jsonrpc":"2.0","error":{"code":-32602,"message":"Unknown model ID: m9"},"id":"<session/set_config_option>"}`,
		), `
TurnEnded {"Turn":"#5","State":"done","Say":"","Problem":null}
> {"id":"#6","jsonrpc":"2.0","method":"session/set_config_option","params":{"configId":"model","sessionId":"s1","value":"m2"}}
> {"id":"#7","jsonrpc":"2.0","method":"session/set_config_option","params":{"configId":"thought_level","sessionId":"s1","value":"high"}}
> {"id":"#8","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":" /compact","type":"text"}],"sessionId":"s1"}}
> {"id":"#9","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
TurnBegan {"Turn":"#10","Alone":false}
Taken {"Input":"b","Turn":"#10"}
> {"id":"1","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}
Did {"Turn":"#10","Step":{"key":"A","kind":"command","state":"running","command":"make"}}
Did {"Turn":"#10","Step":{"key":"A","kind":"command","state":"done","command":"make"}}
TurnEnded {"Turn":"#10","State":"done","Say":"","Problem":null}
# its own again
> {"id":"#11","jsonrpc":"2.0","method":"session/set_config_option","params":{"configId":"model","sessionId":"s1","value":"m1"}}
> {"id":"#12","jsonrpc":"2.0","method":"session/set_config_option","params":{"configId":"thought_level","sessionId":"s1","value":"low"}}
> {"id":"#13","jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"Go.","type":"text"}],"sessionId":"s1"}}
> {"id":"#14","jsonrpc":"2.0","method":"_letterati/sign","params":{}}
TurnBegan {"Turn":"#15","Alone":false}
Taken {"Input":"c","Turn":"#15"}
TurnEnded {"Turn":"#15","State":"done","Say":"","Problem":null}
> {"id":"#16","jsonrpc":"2.0","method":"session/set_config_option","params":{"configId":"model","sessionId":"s1","value":"m9"}}
TurnBegan {"Turn":"#17","Alone":false}
Taken {"Input":"d","Turn":"#17"}
TurnEnded {"Turn":"#17","State":"failed","Say":"","Problem":{"kind":"model","detail":"Unknown model ID: m9"}}
`},
	} {
		t.Run(name, func(t *testing.T) {
			c.told.check(t, driver.Antigravity(), driver.Open{Directory: "/w", Tools: &driver.Tools{Name: "letterati", Command: []string{"/bin/tools"}, Has: []string{"room_say"}}}, c.want)
		})
	}
}

// A conversation that is not there any more is lost; one that cannot be opened
// for another reason is not.
func TestAntigravityGoesOn(t *testing.T) {
	const resumed = `"error":{"code":%d,"message":"%s"},"id":"<session/resume>"}`
	told{
		`{"command":{"name":"model","data":{"id":"m1-low","effort":"low"}}}`,
		`{"jsonrpc":"2.0","result":{"protocolVersion":1},"id":"<initialize>"}`,
		say("a", "Do it.", driver.Settings{}),
		fmt.Sprintf(`{"jsonrpc":"2.0",`+resumed, -32000, "Authentication required"),
		say("b", "Do it now.", driver.Settings{}),
		fmt.Sprintf(`{"jsonrpc":"2.0",`+resumed, -32603, "Failed to read session s1; retry"),
	}.check(t, driver.Antigravity(), driver.Open{Directory: "/w", Session: "s1", Instructions: "Be kind.", Tools: &driver.Tools{Name: "letterati", Command: []string{"/bin/tools"}}}, `
> {"id":"#1","jsonrpc":"2.0","method":"initialize","params":{"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false},"clientInfo":{"name":"letterati","title":"Letterati","version":"1"},"protocolVersion":1}}
> {"id":"#2","jsonrpc":"2.0","method":"session/resume","params":{"_meta":{"antigravity":{"eagerMcpServers":["letterati"],"systemPrompt":{"append":"Be kind."}}},"cwd":"/w","mcpServers":[{"args":[],"command":"/bin/tools","env":[],"name":"letterati"}],"sessionId":"s1"}}
TurnBegan {"Turn":"#3","Alone":false}
Taken {"Input":"a","Turn":"#3"}
TurnEnded {"Turn":"#3","State":"failed","Say":"","Problem":{"kind":"signed_out","detail":"Authentication required"}}
> {"id":"#4","jsonrpc":"2.0","method":"session/resume","params":{"_meta":{"antigravity":{"eagerMcpServers":["letterati"],"systemPrompt":{"append":"Be kind."}}},"cwd":"/w","mcpServers":[{"args":[],"command":"/bin/tools","env":[],"name":"letterati"}],"sessionId":"s1"}}
Lost {}
`)
}
