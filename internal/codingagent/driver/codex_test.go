package driver_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

const (
	hello  = `{"id":"hello","result":{}}`
	config = `{"id":"<config/read>","result":{"config":{"model":null,"model_reasoning_effort":"high"}}}`
	models = `{"id":"<model/list>","result":{"data":[
		{"model":"large","isDefault":true,"defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"high"}]},
		{"model":"small","defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low"}]}]}}`
	asks = `"approvalPolicy":"on-request","sandbox":{"type":"readOnly"}`
	wide = `"approvalPolicy":"never","sandbox":{"type":"dangerFullAccess"}`
)

// runs is how a conversation with Codex begins, up to the first turn.
func runs(more ...any) told {
	return append(told{
		hello, config, models,
		`{"id":"<thread/start>","result":{"thread":{"id":"T"},` + asks + `}}`,
		say("a", "Do it.", driver.Settings{}),
		`{"id":"<turn/start>","result":{"turn":{"id":"V"}}}`,
		`{"method":"turn/started","params":{"threadId":"T","turn":{"id":"V"}}}`,
		heard("V", "a"),
		"# from here",
	}, more...)
}

func heard(turn, id string) string {
	return began("T", turn, `"type":"userMessage","id":"i`+id+`","clientId":"`+id+`"`)
}

func began(thread, turn, item string) string { return step("item/started", thread, turn, item) }

func over(thread, turn, item string) string { return step("item/completed", thread, turn, item) }

func step(method, thread, turn, item string) string {
	return `{"method":"` + method + `","params":{"threadId":"` + thread + `","turnId":"` + turn + `","item":{` + item + `}}}`
}

func used(thread string) string {
	return `{"method":"thread/tokenUsage/updated","params":{"threadId":"` + thread + `"}}`
}

func turnOver(thread, turn, more string) string {
	return `{"method":"turn/completed","params":{"threadId":"` + thread + `","turn":{"id":"` + turn + `",` + more + `}}}`
}

func command(id, process, line string) string {
	return `"type":"commandExecution","id":"` + id + `","command":"/bin/bash -lc '` + line + `'","cwd":"/w","processId":"` + process + `","status":"inProgress"`
}

func raw(item string) string { return step("rawResponseItem/completed", "T", "V", item) }

const listed = `{"id":"<thread/backgroundTerminals/list>","result":{"data":[{"itemId":"A","processId":"1"},{"itemId":"B","processId":"2"}]}}`

func TestCodex(t *testing.T) {
	for name, c := range map[string]struct {
		open driver.Open
		told told
		want string
	}{
		"steps": {told: runs(
			over("T", "V", `"type":"reasoning","id":"r1","summary":["One.","Two."]`),
			over("T", "V", `"type":"reasoning","id":"r2","summary":[],"content":[]`),
			over("T", "V", `"type":"agentMessage","id":"m1","text":"On it.","phase":"commentary"`),
			began("T", "V", `"type":"commandExecution","id":"c1","command":"/bin/zsh -lc \"sed -n '1,2p' a.go\"","cwd":"/w","status":"inProgress","commandActions":[{"type":"read","path":"a.go"}]`),
			over("T", "V", `"type":"commandExecution","id":"c1","command":"/bin/zsh -lc \"sed -n '1,2p' a.go\"","cwd":"/w","status":"completed","exitCode":0,"aggregatedOutput":"text","commandActions":[{"type":"read","path":"a.go"}]`),
			over("T", "V", `"type":"commandExecution","id":"c2","command":"rg x | tee y","cwd":"/w","status":"completed","exitCode":0,"aggregatedOutput":"x","commandActions":[{"type":"search","query":"x"},{"type":"unknown"}]`),
			over("T", "V", `"type":"commandExecution","id":"c3","command":"/bin/bash -lc 'echo '\\''a'\\''' more","cwd":"/w","status":"failed","exitCode":2`),
			over("T", "V", `"type":"fileChange","id":"f1","status":"completed","changes":[{"path":"/w/a","kind":{"type":"update","move_path":"/w/b"},"diff":"@@ -1 +1 @@\n-a\n+b\n\n\nMoved to: /w/b"},{"path":"/w/c","kind":{"type":"delete"},"diff":"c"}]`),
			over("T", "V", `"type":"mcpToolCall","id":"t1","server":"mail","tool":"send","status":"failed","arguments":{"to":"x"},"result":null,"error":{"message":"no such address"}`),
			over("T", "V", `"type":"dynamicToolCall","id":"t2","tool":"own","status":"completed","arguments":{},"contentItems":[{"type":"inputText","text":"yes"}]`),
			over("T", "V", `"type":"webSearch","id":"w1","query":"q","action":{"type":"search","query":"q"}`),
			over("T", "V", `"type":"imageView","id":"v1","path":"/w/a.png"`),
			`{"method":"turn/plan/updated","params":{"threadId":"T","turnId":"V","plan":[{"step":"a","status":"completed"},{"step":"b","status":"inProgress"},{"step":"c","status":"pending"}]}}`,
			`{"method":"warning","params":{"threadId":"T","message":"Mind that."}}`,
			`{"method":"model/rerouted","params":{"threadId":"T","turnId":"V","fromModel":"large","toModel":"small"}}`,
			over("T", "V", `"type":"contextCompaction","id":"k1"`),
			over("T", "V", `"type":"somethingNew","id":"n1"`),
			over("T", "V", `"type":"agentMessage","id":"m2","text":"Done?","phase":"final_answer"`),
			over("T", "V", `"type":"agentMessage","id":"m3","text":"Done.","phase":"final_answer"`),
			`{"method":"turn/com`,
			turnOver("T", "other", `"status":"completed"`),
			turnOver("T", "V", `"status":"completed"`),
		), want: `
Did {"Turn":"#5","Step":{"key":"r1","kind":"thought","state":"done","text":"One.\n\nTwo."}}
Did {"Turn":"#5","Step":{"key":"m1","kind":"words","state":"done","text":"On it."}}
Did {"Turn":"#5","Step":{"key":"c1","kind":"look","state":"running","name":"read","detail":"a.go","command":"sed -n '1,2p' a.go","directory":"/w"}}
Did {"Turn":"#5","Step":{"key":"c1","kind":"look","state":"done","name":"read","detail":"a.go","command":"sed -n '1,2p' a.go","directory":"/w","exit_code":0}}
Did {"Turn":"#5","Step":{"key":"c2","kind":"command","state":"done","command":"rg x | tee y","directory":"/w","exit_code":0,"output":"x"}}
Did {"Turn":"#5","Step":{"key":"c3","kind":"command","state":"failed","command":"/bin/bash -lc 'echo '\\''a'\\''' more","directory":"/w","exit_code":2}}
Did {"Turn":"#5","Step":{"key":"f1","kind":"edit","state":"done","files":[{"path":"/w/b","from":"/w/a","kind":"change","diff":"@@ -1 +1 @@\n-a\n+b\n","added":1,"removed":1},{"path":"/w/c","kind":"delete","diff":"@@ -1,1 +0,0 @@\n-c\n\\ No newline at end of file\n","added":0,"removed":1}]}}
Did {"Turn":"#5","Step":{"key":"t1","kind":"tool","state":"failed","name":"mail.send","input":{"to":"x"},"output":"no such address"}}
Did {"Turn":"#5","Step":{"key":"t2","kind":"tool","state":"done","name":"own","input":{},"output":"yes"}}
Did {"Turn":"#5","Step":{"key":"w1","kind":"web","state":"done","name":"search","detail":"q"}}
Did {"Turn":"#5","Step":{"key":"v1","kind":"look","state":"done","name":"view","detail":"/w/a.png"}}
Did {"Turn":"#5","Step":{"key":"plan:","kind":"plan","state":"done","items":[{"text":"a","state":"done"},{"text":"b","state":"doing"},{"text":"c","state":"open"}]}}
Did {"Turn":"#5","Step":{"key":"#6","kind":"notice","state":"done","text":"Mind that."}}
Did {"Turn":"#5","Step":{"key":"#7","kind":"notice","state":"done","text":"large → small"}}
Did {"Turn":"#5","Step":{"key":"k1","kind":"compact","state":"done"}}
Did {"Turn":"#5","Step":{"key":"m2","kind":"words","state":"done","text":"Done?"}}
TurnEnded {"Turn":"#5","State":"done","Say":"Done.","Problem":null}
`},
		"stopped while it asks for more output": {told: runs(
			raw(`"type":"function_call","name":"exec_command","call_id":"1","arguments":"{\"cmd\":\"serve\"}"`),
			began("T", "V", command("A", "1", "serve")),
			raw(`"type":"function_call_output","call_id":"1","output":"Process running with session ID 1"`), used("T"),
			raw(`"type":"function_call","name":"exec_command","call_id":"2","arguments":"{\"cmd\":\"test\"}"`),
			began("T", "V", command("B", "2", "test")),
			raw(`"type":"function_call_output","call_id":"2","output":"Process running with session ID 2"`), used("T"),
			raw(`"type":"function_call","name":"write_stdin","call_id":"3","arguments":"{\"session_id\":2,\"chars\":\"\"}"`),
			say("b", "Too late.", driver.Settings{}),
			stop, stop,
			`{"id":"<turn/steer>","result":{"turnId":"V"}}`,
			`{"id":"<turn/interrupt>","result":{}}`,
			turnOver("T", "V", `"status":"interrupted"`),
			listed,
			over("T", "V", command("B", "2", "test")+`,"status":"failed","exitCode":-1`),
			`{"id":"<thread/backgroundTerminals/terminate>","result":{"terminated":true}}`,
			`{"id":"<turn/start>","result":{"turn":{"id":"X"}}}`,
			over("T", "V", command("A", "1", "serve")+`,"status":"completed","exitCode":0`),
		), want: `
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"serve","directory":"/w"}}
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"running","command":"test","directory":"/w"}}
> {"id":"#6","method":"turn/steer","params":{"clientUserMessageId":"b","expectedTurnId":"V","input":[{"text":"Too late.","text_elements":[],"type":"text"}],"threadId":"T"}}
> {"id":"#7","method":"turn/interrupt","params":{"threadId":"T","turnId":"V"}}
> {"id":"#8","method":"thread/backgroundTerminals/list","params":{"threadId":"T"}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"done","command":"serve","directory":"/w"}}
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"stopped","command":"test","directory":"/w"}}
TurnEnded {"Turn":"#5","State":"stopped","Say":"","Problem":null}
> {"id":"#9","method":"thread/backgroundTerminals/terminate","params":{"processId":"2","threadId":"T"}}
> {"id":"#10","method":"turn/start","params":{"clientUserMessageId":"b","effort":"high","input":[{"text":"STOPPED 'test'\n\nToo late.","text_elements":[],"type":"text"}],"model":"large","threadId":"T"}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"done","command":"serve","directory":"/w","exit_code":0}}
`},
		"stopped while a script runs": {told: runs(
			raw(`"type":"custom_tool_call","name":"exec","call_id":"1","input":"await tools.exec_command({cmd:\"test\"})"`),
			began("T", "V", command("A", "1", "test")),
			raw(`"type":"custom_tool_call_output","call_id":"1","output":[{"type":"input_text","text":"Script running with cell ID 4\nWall time 1.0 seconds"}]`), used("T"),
			raw(`"type":"function_call","name":"wait","call_id":"2","arguments":"{\"cell_id\":\"4\"}"`),
			stop,
		), want: `
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"test","directory":"/w"}}
> {"id":"#6","method":"turn/interrupt","params":{"threadId":"T","turnId":"V"}}
> {"id":"#7","method":"thread/backgroundTerminals/list","params":{"threadId":"T"}}
`},
		"stopped with nothing to tell which it waits for": {told: runs(
			began("T", "V", command("A", "1", "one")), began("T", "V", command("B", "2", "two")),
			stop,
			turnOver("T", "V", `"status":"interrupted"`),
		), want: `
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"running","command":"one","directory":"/w"}}
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"running","command":"two","directory":"/w"}}
> {"id":"#6","method":"turn/interrupt","params":{"threadId":"T","turnId":"V"}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"done","command":"one","directory":"/w"}}
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"done","command":"two","directory":"/w"}}
TurnEnded {"Turn":"#5","State":"stopped","Say":"","Problem":null}
`},
		"subagents": {told: runs(
			began("T", "V", `"type":"subAgentActivity","id":"s1","kind":"started","agentThreadId":"S","agentPath":"/root/look"`),
			`{"method":"turn/started","params":{"threadId":"S","turn":{"id":"SV"}}}`,
			began("S", "SV", command("A", "1", "serve")), used("S"),
			over("S", "SV", `"type":"agentMessage","id":"m1","text":"On it.","phase":"final_answer"`),
			`{"method":"turn/started","params":{"threadId":"N","turn":{"id":"NV"}}}`,
			began("S", "SV", `"type":"subAgentActivity","id":"s2","kind":"started","agentThreadId":"N","agentPath":"/root/look/deeper"`),
			over("T", "V", `"type":"agentMessage","id":"m2","text":"Asked.","phase":"final_answer"`),
			turnOver("T", "V", `"status":"completed"`),
			over("S", "SV", `"type":"agentMessage","id":"m3","text":"Report.","phase":"final_answer"`),
			turnOver("S", "SV", `"status":"completed"`),
			stop,
			turnOver("N", "NV", `"status":"interrupted"`),
			over("S", "SV", command("A", "1", "serve")+`,"status":"completed","exitCode":0`),
		), want: `
Did {"Turn":"#5","Step":{"key":"S","kind":"agent","state":"running","name":"look"}}
Did {"Turn":"#5","Step":{"key":"A","parent":"S","kind":"command","state":"running","command":"serve","directory":"/w"}}
Did {"Turn":"#5","Step":{"key":"N","kind":"agent","state":"running"}}
Did {"Turn":"#5","Step":{"key":"N","parent":"S","kind":"agent","state":"running","name":"deeper"}}
TurnEnded {"Turn":"#5","State":"done","Say":"Asked.","Problem":null}
Did {"Turn":"#5","Step":{"key":"m1","parent":"S","kind":"words","state":"done","text":"On it."}}
Did {"Turn":"#5","Step":{"key":"A","parent":"S","kind":"command","state":"done","command":"serve","directory":"/w"}}
Did {"Turn":"#5","Step":{"key":"S","kind":"agent","state":"done","name":"look","output":"Report."}}
> {"id":"#6","method":"turn/interrupt","params":{"threadId":"N","turnId":"NV"}}
> {"id":"#7","method":"thread/backgroundTerminals/list","params":{"threadId":"N"}}
Did {"Turn":"#5","Step":{"key":"N","parent":"S","kind":"agent","state":"stopped","name":"deeper"}}
Did {"Turn":"#5","Step":{"key":"A","parent":"S","kind":"command","state":"done","command":"serve","directory":"/w","exit_code":0}}
`},
		"one of several is ended": {
			told: runs(
				began("T", "V", command("A", "1", "serve")), began("T", "V", command("B", "2", "watch")), used("T"),
				began("T", "V", `"type":"subAgentActivity","id":"s1","kind":"started","agentThreadId":"S","agentPath":"/root/look"`),
				`{"method":"turn/started","params":{"threadId":"S","turn":{"id":"SV"}}}`,
				"# from here",
				endOne("A"),
				listed,
				over("T", "V", command("A", "1", "serve")+`,"status":"failed","exitCode":-1`),
				"# with the turn over",
				turnOver("T", "V", `"status":"completed"`),
				endOne("S"),
				`{"id":"<turn/interrupt>","result":{}}`,
				turnOver("S", "SV", `"status":"interrupted"`),
				endOne("B"),
				`{"id":"<thread/backgroundTerminals/list>","result":{"data":[]}}`,
			), want: `
> {"id":"#6","method":"thread/backgroundTerminals/list","params":{"threadId":"T"}}
> {"id":"#7","method":"thread/backgroundTerminals/terminate","params":{"processId":"1","threadId":"T"}}
> {"id":"#8","method":"turn/steer","params":{"clientUserMessageId":"#9","expectedTurnId":"V","input":[{"text":"STOPPED 'serve'","text_elements":[],"type":"text"}],"threadId":"T"}}
Did {"Turn":"#5","Step":{"key":"A","kind":"command","state":"stopped","command":"serve","directory":"/w"}}
# with the turn over
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"done","command":"watch","directory":"/w"}}
TurnEnded {"Turn":"#5","State":"done","Say":"","Problem":null}
> {"id":"#10","method":"turn/interrupt","params":{"threadId":"S","turnId":"SV"}}
> {"id":"#11","method":"thread/backgroundTerminals/list","params":{"threadId":"S"}}
Did {"Turn":"#5","Step":{"key":"S","kind":"agent","state":"stopped","name":"look"}}
> {"id":"#12","method":"thread/backgroundTerminals/list","params":{"threadId":"T"}}
Did {"Turn":"#5","Step":{"key":"B","kind":"command","state":"stopped","command":"watch","directory":"/w"}}
`},
		"requests": {
			open: driver.Open{Grants: []json.RawMessage{json.RawMessage(`{"server":"mail","tool":"send"}`), json.RawMessage(`7`)}},
			told: runs(
				`{"id":0,"method":"mcpServer/elicitation/request","params":{"threadId":"T","turnId":"V","serverName":"mail","_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"send"}}}`,
				`{"id":1,"method":"mcpServer/elicitation/request","params":{"threadId":"T","turnId":"V","serverName":"mail","_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"drop","tool_params":{"id":1}}}}`,
				driver.Decision{How: driver.Deny},
				`{"id":2,"method":"item/commandExecution/requestApproval","params":{"kind":"command","threadId":"T","turnId":"V","itemId":"A","command":"/bin/bash -lc 'curl x'","cwd":"/w","networkApprovalContext":{"host":"x","protocol":"https"}}}`,
				driver.Decision{How: driver.ApproveRoom},
				`{"id":3,"method":"item/permissions/requestApproval","params":{"threadId":"T","turnId":"V","itemId":"P","reason":"To build.","permissions":{"network":{"enabled":true}}}}`,
				driver.Decision{How: driver.Approve},
				`{"id":4,"method":"item/tool/requestUserInput","params":{"threadId":"T","turnId":"V","questions":[]}}`,
				`{"id":5,"method":"mcpServer/elicitation/request","params":{"threadId":"T","turnId":"V","serverName":"mail","mode":"form","_meta":null}}`,
				`{"id":6,"method":"attestation/generate","params":{}}`,
				began("T", "V", `"type":"fileChange","id":"F","status":"inProgress","changes":[{"path":"/w/a","kind":{"type":"add"},"diff":"a\n"}]`),
				`{"id":7,"method":"item/fileChange/requestApproval","params":{"threadId":"T","turnId":"V","itemId":"F"}}`,
				`{"method":"serverRequest/resolved","params":{"threadId":"T","requestId":7}}`,
				`{"id":8,"method":"item/fileChange/requestApproval","params":{"threadId":"T","turnId":"V","itemId":"F"}}`,
				driver.Decision{How: driver.Deny, Reason: "Not there."},
				`{"id":"<turn/steer>","result":{"turnId":"V"}}`,
			),
			want: `
> {"id":0,"result":{"action":"accept","content":{}}}
Asked {"Turn":"#5","Request":{"id":"#6","kind":"tool","name":"mail.drop","input":{"id":1},"scope":"mail.drop"}}
> {"id":1,"result":{"action":"decline"}}
Asked {"Turn":"#5","Request":{"id":"#7","step":"A","kind":"command","command":"curl x","directory":"/w","input":{"networkApprovalContext":{"host":"x","protocol":"https"}}}}
> {"id":2,"result":{"decision":"accept"}}
Asked {"Turn":"#5","Request":{"id":"#8","step":"P","kind":"tool","name":"request_permissions","input":{"permissions":{"network":{"enabled":true}}},"why":"To build."}}
> {"id":3,"result":{"permissions":{"network":{"enabled":true}},"scope":"turn"}}
> {"id":4,"result":{"answers":{}}}
Did {"Turn":"#5","Step":{"key":"#9","kind":"notice","state":"done","text":"CANNOT ASK Codex"}}
> {"id":5,"result":{"action":"decline","content":null}}
Did {"Turn":"#5","Step":{"key":"#10","kind":"notice","state":"done","text":"CANNOT ASK mail"}}
> {"error":{"code":-32601,"message":"not supported: attestation/generate"},"id":6}
Did {"Turn":"#5","Step":{"key":"F","kind":"edit","state":"running","files":[{"path":"/w/a","kind":"create","diff":"@@ -0,0 +1,1 @@\n+a\n","added":1,"removed":0}]}}
Asked {"Turn":"#5","Request":{"id":"#11","step":"F","kind":"edit","files":[{"path":"/w/a","kind":"create","diff":"@@ -0,0 +1,1 @@\n+a\n","added":1,"removed":0}],"scope":"/w/a"}}
Withdrawn {"Request":"#11"}
Asked {"Turn":"#5","Request":{"id":"#12","step":"F","kind":"edit","files":[{"path":"/w/a","kind":"create","diff":"@@ -0,0 +1,1 @@\n+a\n","added":1,"removed":0}],"scope":"/w/a"}}
> {"id":"#13","method":"turn/steer","params":{"clientUserMessageId":"#14","expectedTurnId":"V","input":[{"text":"DENIED BECAUSE Not there.","text_elements":[],"type":"text"}],"threadId":"T"}}
> {"id":8,"result":{"decision":"decline"}}
`,
		},
		// Whatever a yes allows is shown, and what was approved for the room is
		// asked again when there is more to it.
		"requests for more": {
			open: driver.Open{Grants: []json.RawMessage{json.RawMessage(`{"command":"make","directory":"/w"}`), json.RawMessage(`{"file":"/w/a"}`)}},
			told: runs(
				`{"id":0,"method":"item/commandExecution/requestApproval","params":{"kind":"command","threadId":"T","turnId":"V","itemId":"A","environmentId":"local","command":"make","cwd":"/w","additionalPermissions":null,"proposedExecpolicyAmendment":["make"],"availableDecisions":["accept"]}}`,
				`{"id":1,"method":"item/commandExecution/requestApproval","params":{"kind":"command","threadId":"T","turnId":"V","itemId":"A","startedAtMs":1,"environmentId":"far","command":"make","cwd":"/w","additionalPermissions":{"network":null,"fileSystem":{"write":["/"]}}}}`,
				driver.Decision{How: driver.ApproveRoom},
				`{"id":2,"method":"item/commandExecution/requestApproval","params":{"kind":"writeStdin","threadId":"T","turnId":"V","itemId":"A","approvalId":"P","environmentId":"local","reason":"To answer.","command":"write_stdin --session-id 1 'yes\n'","cwd":"/w"}}`,
				driver.Decision{How: driver.Approve},
				`{"id":3,"method":"item/commandExecution/requestApproval","params":{"kind":"command","threadId":"T","turnId":"V","itemId":"B","reason":"Trust me."}}`,
				`{"id":4,"method":"item/fileChange/requestApproval","params":{"threadId":"T","turnId":"V","itemId":"F","reason":"Trust me.","grantRoot":"/"}}`,
				`{"id":5,"method":"item/permissions/requestApproval","params":{"threadId":"T","turnId":"V","itemId":"P","cwd":"/w","permissions":null}}`,
				began("T", "V", `"type":"fileChange","id":"F","status":"inProgress","changes":[{"path":"/w/a","kind":{"type":"add"},"diff":"a\n"}]`),
				`{"id":6,"method":"item/fileChange/requestApproval","params":{"threadId":"T","turnId":"V","itemId":"F","reason":null,"grantRoot":"/srv"}}`,
				driver.Decision{How: driver.ApproveRoom},
				`{"id":7,"method":"mcpServer/elicitation/request","params":{"threadId":"T","turnId":"V","serverName":"mail","message":"May it be sent?","_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"send"}}}`,
			),
			want: `
> {"id":0,"result":{"decision":"accept"}}
Asked {"Turn":"#5","Request":{"id":"#6","step":"A","kind":"command","command":"make","directory":"/w","input":{"additionalPermissions":{"network":null,"fileSystem":{"write":["/"]}},"environmentId":"far"}}}
> {"id":1,"result":{"decision":"accept"}}
Asked {"Turn":"#5","Request":{"id":"#7","step":"A","kind":"command","command":"write_stdin --session-id 1 'yes\n'","directory":"/w","input":{"kind":"writeStdin"},"why":"To answer."}}
> {"id":2,"result":{"decision":"accept"}}
> {"id":3,"result":{"decision":"decline"}}
Did {"Turn":"#5","Step":{"key":"#8","kind":"notice","state":"done","text":"CANNOT ASK Codex"}}
> {"id":4,"result":{"decision":"decline"}}
Did {"Turn":"#5","Step":{"key":"#9","kind":"notice","state":"done","text":"CANNOT ASK Codex"}}
> {"id":5,"result":{"permissions":{},"scope":"turn"}}
Did {"Turn":"#5","Step":{"key":"#10","kind":"notice","state":"done","text":"CANNOT ASK Codex"}}
Did {"Turn":"#5","Step":{"key":"F","kind":"edit","state":"running","files":[{"path":"/w/a","kind":"create","diff":"@@ -0,0 +1,1 @@\n+a\n","added":1,"removed":0}]}}
Asked {"Turn":"#5","Request":{"id":"#11","step":"F","kind":"edit","files":[{"path":"/w/a","kind":"create","diff":"@@ -0,0 +1,1 @@\n+a\n","added":1,"removed":0}],"input":{"grantRoot":"/srv"}}}
> {"id":6,"result":{"decision":"accept"}}
Asked {"Turn":"#5","Request":{"id":"#12","kind":"tool","name":"mail.send","why":"May it be sent?","scope":"mail.send"}}
`,
		},
		"too late for the turn": {told: runs(
			say("b", "And this.", driver.Settings{Model: "small", Free: true}),
			`{"id":"<turn/steer>","error":{"code":-32600,"message":"no active turn to steer"}}`,
			say("c", "This too.", driver.Settings{Model: "small", Free: true}),
			turnOver("T", "V", `"status":"completed"`),
			`{"id":"<turn/start>","result":{"turn":{"id":"X"}}}`,
			`{"method":"turn/started","params":{"threadId":"T","turn":{"id":"X"}}}`,
			`{"id":"<turn/steer>","result":{"turnId":"X"}}`,
			heard("X", "b"), heard("X", "c"),
			turnOver("T", "X", `"status":"failed","error":{"message":"No.","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":401}}}`),
			say("d", "Again.", driver.Settings{}),
			`{"id":"<turn/start>","error":{"code":-32600,"message":"not now"}}`,
			say("e", "Once more.", driver.Settings{}),
			`{"id":"<turn/start>","result":{"turn":{"id":"Y"}}}`,
			`{"method":"turn/started","params":{"threadId":"T","turn":{"id":"Y"}}}`,
			turnOver("T", "Y", `"status":"failed","error":{"message":"Later.","codexErrorInfo":"usageLimitExceeded"}`),
		), want: `
> {"id":"#6","method":"turn/steer","params":{"clientUserMessageId":"b","expectedTurnId":"V","input":[{"text":"And this.","text_elements":[],"type":"text"}],"threadId":"T"}}
> {"id":"#7","method":"turn/start","params":{"approvalPolicy":"never","clientUserMessageId":"b","effort":"low","input":[{"text":"And this.","text_elements":[],"type":"text"}],"model":"small","sandboxPolicy":{"type":"dangerFullAccess"},"threadId":"T"}}
TurnEnded {"Turn":"#5","State":"done","Say":"","Problem":null}
> {"id":"#8","method":"turn/steer","params":{"clientUserMessageId":"c","expectedTurnId":"X","input":[{"text":"This too.","text_elements":[],"type":"text"}],"threadId":"T"}}
TurnBegan {"Turn":"#9","Alone":false}
Taken {"Input":"b","Turn":"#9"}
Taken {"Input":"c","Turn":"#9"}
TurnEnded {"Turn":"#9","State":"failed","Say":"","Problem":{"kind":"signed_out","detail":"No."}}
> {"id":"#10","method":"turn/start","params":{"approvalPolicy":"on-request","clientUserMessageId":"d","effort":"high","input":[{"text":"Again.","text_elements":[],"type":"text"}],"model":"large","sandboxPolicy":{"type":"readOnly"},"threadId":"T"}}
TurnBegan {"Turn":"#11","Alone":false}
Taken {"Input":"d","Turn":"#11"}
TurnEnded {"Turn":"#11","State":"failed","Say":"","Problem":{"kind":"other","detail":"not now"}}
> {"id":"#12","method":"turn/start","params":{"clientUserMessageId":"e","effort":"high","input":[{"text":"Once more.","text_elements":[],"type":"text"}],"model":"large","threadId":"T"}}
TurnBegan {"Turn":"#13","Alone":false}
Taken {"Input":"e","Turn":"#13"}
TurnEnded {"Turn":"#13","State":"failed","Say":"","Problem":{"kind":"limit","detail":"Later."}}
`},
		"gone on with": {
			open: driver.Open{Session: "T", Instructions: "Be kind."},
			told: told{
				hello, config, models,
				"# from here",
				say("b", "Had.", driver.Settings{}), say("c", "New.", driver.Settings{}),
				`{"id":"<thread/resume>","error":{"code":-32600,"message":"session T is archived"}}`,
				`{"id":"<thread/unarchive>","result":{}}`,
				`{"id":"<thread/resume>","result":{"thread":{"id":"T"},` + wide + `,"initialTurnsPage":{"data":[{"id":"U","status":"interrupted","items":[{"type":"userMessage","clientId":"a"},{"type":"userMessage","clientId":"b"}]}]}}}`,
				`{"id":"<thread/start>","result":{"thread":{"id":"E"},` + asks + `}}`,
			},
			want: `
> {"id":"#4","method":"thread/unarchive","params":{"threadId":"T"}}
> {"id":"#5","method":"thread/resume","params":{"cwd":"/w","developerInstructions":"Be kind.","excludeTurns":true,"initialTurnsPage":{"itemsView":"full","limit":5},"threadId":"T"}}
> {"id":"#6","method":"thread/start","params":{"ephemeral":true}}
TurnBegan {"Turn":"#7","Alone":false}
Taken {"Input":"b","Turn":"#7"}
Did {"Turn":"#7","Step":{"key":"#8","kind":"notice","state":"done","text":"HEARD BEFORE"}}
TurnEnded {"Turn":"#7","State":"done","Say":"","Problem":null}
> {"id":"#9","method":"turn/start","params":{"approvalPolicy":"on-request","clientUserMessageId":"c","effort":"high","input":[{"text":"New.","text_elements":[],"type":"text"}],"model":"large","sandboxPolicy":{"type":"readOnly"},"threadId":"T"}}
`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c.open.Directory = "/w"
			c.told.check(t, driver.Codex(), c.open, c.want)
		})
	}
}

// What it is asked for at first.
func TestCodexConnectors(t *testing.T) {
	for _, session := range []string{"", "s1"} {
		for c, want := range map[driver.Connectors]string{driver.ConnectorsOn: `"features.apps":true`, driver.ConnectorsOff: `"features.apps":false`, driver.ConnectorsConfigured: ""} {
			_, r := driver.Codex().Begin(driver.Open{Session: session, Directory: "/w", Connectors: c})
			if got := string(r.Write); !strings.Contains(got, want) || strings.Contains(got, "features.apps") != (want != "") {
				t.Errorf("%s in session %q: %s", c, session, got)
			}
		}
	}
}

func TestCodexBegins(t *testing.T) {
	_, r := driver.Codex().Begin(driver.Open{Directory: "/w", Instructions: "Be kind.", Settings: driver.Settings{Free: true}})
	got := string(r.Write)
	for _, want := range []string{`"experimentalRawEvents":true`, `"developerInstructions":"Be kind."`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing in %s", want, got)
		}
	}
	// It would write the directory into the user's configuration as trusted.
	for line := range strings.Lines(got) {
		if strings.Contains(line, "thread/start") && (strings.Contains(line, "cwd") || strings.Contains(line, "sandbox") || strings.Contains(line, "approval")) {
			t.Errorf("it names the directory, or opens the sandbox at once: %s", line)
		}
	}
}
