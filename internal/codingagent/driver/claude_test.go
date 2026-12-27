package driver_test

import (
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

// ready is how a conversation with Claude Code begins, up to the first turn.
func ready(more ...any) told {
	return append(told{
		`{"type":"control_response","response":{"subtype":"success","request_id":"<initialize>","response":{"models":[]}}}`,
		`{"type":"control_response","response":{"subtype":"success","request_id":"<get_settings>","response":{"effective":{"model":"opus","permissions":{"defaultMode":"acceptEdits"}}}}}`,
		say("a", "Do it.", driver.Settings{}),
		`{"type":"system","subtype":"init","session_id":"s1"}`,
		`{"type":"user","uuid":"a","isReplay":true,"session_id":"s1","message":{"role":"user","content":"Do it."}}`,
		"# from here",
	}, more...)
}

// What was sent to it may be read without asking anybody.
func TestClaudeReadsWhatItWasSent(t *testing.T) {
	got := driver.Claude().Command(driver.Open{Directory: "/w", Given: "/home/kim/.letterati/files/a (b)"}, "'/e'")
	if want := `{"permissions":{"allow":["Read(//home/kim/.letterati/files/a \\(b\\)/**)"]}}`; !strings.Contains(got, want) {
		t.Errorf("no %s in %s", want, got)
	}
}

func TestClaudeConnectors(t *testing.T) {
	for c, want := range map[driver.Connectors]string{
		driver.ConnectorsOn:         `--settings '{"env":{"ENABLE_CLAUDEAI_MCP_SERVERS":"true"}}'`,
		driver.ConnectorsOff:        `--settings '{"disableClaudeAiConnectors":true}'`,
		driver.ConnectorsConfigured: "",
	} {
		got := driver.Claude().Command(driver.Open{Directory: "/w", Connectors: c}, "'/e'")
		if !strings.Contains(got, want) || strings.Contains(got, "--settings") != (want != "") {
			t.Errorf("%s: %s", c, got)
		}
	}
}

func TestClaude(t *testing.T) {
	for name, c := range map[string]struct {
		told told
		want string
	}{
		"subagents": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"text","text":"Two things."}]}}`,
			`{"type":"assistant","uuid":"u2","message":{"id":"m1","content":[{"type":"tool_use","id":"A","name":"Agent","input":{"description":"look","prompt":"Look there.","subagent_type":"Explore"}}]}}`,
			`{"type":"system","subtype":"task_started","task_id":"T","tool_use_id":"A"}`,
			`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"T","task_type":"local_agent"}]}`,
			`{"type":"user","uuid":"u3","message":{"content":[{"type":"tool_result","tool_use_id":"A","content":[{"type":"text","text":"Async agent launched"}]}]},"tool_use_result":{"isAsync":true,"agentId":"T"}}`,
			`{"type":"assistant","uuid":"u4","parent_tool_use_id":"A","message":{"id":"m2","content":[{"type":"tool_use","id":"G","name":"Grep","input":{"pattern":"needle","path":"src"}}]}}`,
			`{"type":"assistant","uuid":"u5","message":{"id":"m3","content":[{"type":"text","text":"It is on its way."}]}}`,
			`{"type":"result","subtype":"success","is_error":false,"num_turns":2,"terminal_reason":"completed","user_message_uuids":["a"]}`,
			`{"type":"user","uuid":"u6","parent_tool_use_id":"A","message":{"content":[{"type":"tool_result","tool_use_id":"G","content":"src/a.go"}]}}`,
			`{"type":"assistant","uuid":"u7","parent_tool_use_id":"A","message":{"id":"m4","content":[{"type":"text","text":"It is in a.go."}]}}`,
			`{"type":"system","subtype":"task_notification","task_id":"T","tool_use_id":"A","status":"completed","summary":"It is in a.go."}`,
			`{"type":"system","subtype":"background_tasks_changed","tasks":[]}`,
			`{"type":"system","subtype":"init","session_id":"s1"}`,
			`{"type":"assistant","uuid":"u8","message":{"id":"m5","content":[{"type":"text","text":"Found."}]}}`,
			`{"type":"result","subtype":"success","is_error":false,"num_turns":1,"origin":{"kind":"task-notification"}}`,
		), `
Did {"Turn":"#3","Step":{"key":"u1:0","kind":"words","state":"done","text":"Two things."}}
Did {"Turn":"#3","Step":{"key":"A","kind":"agent","state":"running","name":"look","text":"Look there."}}
Did {"Turn":"#3","Step":{"key":"G","parent":"A","kind":"look","state":"running","name":"Grep","detail":"needle  src"}}
TurnEnded {"Turn":"#3","State":"done","Say":"It is on its way.","Problem":null}
Did {"Turn":"#3","Step":{"key":"G","parent":"A","kind":"look","state":"done","name":"Grep","detail":"needle  src"}}
Did {"Turn":"#3","Step":{"key":"A","kind":"agent","state":"done","name":"look","text":"Look there.","output":"It is in a.go."}}
TurnBegan {"Turn":"#4","Alone":true}
TurnEnded {"Turn":"#4","State":"done","Say":"Found.","Problem":null}
`},
		"lists": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"tool_use","id":"A","name":"TaskCreate","input":{"subject":"First","description":"d"}},{"type":"tool_use","id":"B","name":"TaskCreate","input":{"subject":"Second"}}]}}`,
			`{"type":"user","uuid":"u2","message":{"content":[{"type":"tool_result","tool_use_id":"A","content":"ok"}]},"tool_use_result":{"task":{"id":"1","subject":"First"}}}`,
			`{"type":"user","uuid":"u3","message":{"content":[{"type":"tool_result","tool_use_id":"B","content":"ok"}]},"tool_use_result":{"task":{"id":"2","subject":"Second"}}}`,
			`{"type":"assistant","uuid":"u4","message":{"id":"m2","content":[{"type":"tool_use","id":"C","name":"TaskUpdate","input":{"taskId":"1","status":"in_progress"}},{"type":"tool_use","id":"D","name":"TaskUpdate","input":{"taskId":"2","status":"deleted"}},{"type":"tool_use","id":"E","name":"TaskUpdate","input":{"taskId":"9","status":"completed"}}]}}`,
			`{"type":"user","uuid":"u5","message":{"content":[{"type":"tool_result","tool_use_id":"C","content":"ok"},{"type":"tool_result","tool_use_id":"D","content":"ok"},{"type":"tool_result","tool_use_id":"E","content":"ok"}]}}`,
		), `
Did {"Turn":"#3","Step":{"key":"plan:","kind":"plan","state":"done","items":[{"text":"First","state":"open"}]}}
Did {"Turn":"#3","Step":{"key":"plan:","kind":"plan","state":"done","items":[{"text":"First","state":"open"},{"text":"Second","state":"open"}]}}
Did {"Turn":"#3","Step":{"key":"plan:","kind":"plan","state":"done","items":[{"text":"First","state":"doing"},{"text":"Second","state":"open"}]}}
Did {"Turn":"#3","Step":{"key":"plan:","kind":"plan","state":"done","items":[{"text":"First","state":"doing"}]}}
`},
		"commands": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"tool_use","id":"A","name":"Bash","input":{"command":"make"}},{"type":"tool_use","id":"B","name":"Bash","input":{"command":"grep x"}},{"type":"tool_use","id":"C","name":"Bash","input":{"command":"serve"}},{"type":"tool_use","id":"D","name":"Bash","input":{"command":"never"}}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"A","content":"<persisted-output>"}]},"tool_use_result":{"stdout":"a lot","stderr":"","persistedOutputPath":"/tmp/all"}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"B","content":"(no output)"}]},"tool_use_result":{"stdout":"","stderr":"","returnCodeInterpretation":"No matches found"}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"C","content":"in the background"}]},"tool_use_result":{"stdout":"","stderr":"","backgroundTaskId":"T"}}`,
			`{"type":"result","subtype":"success","is_error":false,"num_turns":1}`,
			`{"type":"system","subtype":"task_notification","task_id":"T","tool_use_id":"C","status":"failed","summary":"\"serve\" failed with exit code 7","output_file":"/tmp/serve"}`,
		), `
Did {"Turn":"#3","Step":{"key":"A","kind":"command","state":"running","command":"make"}}
Did {"Turn":"#3","Step":{"key":"B","kind":"command","state":"running","command":"grep x"}}
Did {"Turn":"#3","Step":{"key":"C","kind":"command","state":"running","command":"serve"}}
Did {"Turn":"#3","Step":{"key":"D","kind":"command","state":"running","command":"never"}}
Did {"Turn":"#3","Step":{"key":"A","kind":"command","state":"done","command":"make","exit_code":0,"output":"a lot","cut":true,"more":"/tmp/all"}}
Did {"Turn":"#3","Step":{"key":"B","kind":"command","state":"done","command":"grep x"}}
Did {"Turn":"#3","Step":{"key":"C","kind":"command","state":"done","command":"serve"}}
Did {"Turn":"#3","Step":{"key":"D","kind":"command","state":"unanswered","command":"never"}}
TurnEnded {"Turn":"#3","State":"done","Say":"","Problem":null}
Did {"Turn":"#3","Step":{"key":"C","kind":"command","state":"failed","command":"serve","exit_code":7,"cut":true,"more":"/tmp/serve"}}
`},
		"a subagent goes on after its command": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"tool_use","id":"A","name":"Agent","input":{"description":"look","prompt":"Look."}}]}}`,
			`{"type":"system","subtype":"task_started","task_id":"S","tool_use_id":"A","is_backgrounded":true,"task_type":"local_agent"}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"A","content":"x"}]},"tool_use_result":{"isAsync":true,"agentId":"S"}}`,
			`{"type":"result","subtype":"success","is_error":false,"num_turns":1}`,
			"# from here",
			`{"type":"assistant","uuid":"u2","parent_tool_use_id":"A","message":{"id":"m2","content":[{"type":"tool_use","id":"B","name":"Bash","input":{"command":"make","run_in_background":true}}]}}`,
			`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"S"},{"task_id":"T"}]}`,
			`{"type":"system","subtype":"task_started","task_id":"T","tool_use_id":"B","is_backgrounded":true,"owned_by_subagent":true,"parent_task_id":"S","task_type":"local_bash"}`,
			`{"type":"user","parent_tool_use_id":"A","message":{"content":[{"type":"tool_result","tool_use_id":"B","content":"Command running in background with ID: T."}]}}`,
			`{"type":"system","subtype":"task_notification","task_id":"S","tool_use_id":"A","status":"completed","summary":"It is being made."}`,
			endOne("B"), // which goes on without it
			`{"type":"control_response","response":{"subtype":"error","request_id":"<stop_task>","error":"busy"}}`,
			`{"type":"system","subtype":"task_notification","task_id":"T","tool_use_id":"B","status":"completed","summary":"\"make\" completed (exit code 0)"}`,
			"# told what came of it",
			`{"type":"system","subtype":"task_started","task_id":"S","tool_use_id":"A","is_backgrounded":true,"task_type":"local_agent"}`,
			`{"type":"assistant","uuid":"u3","parent_tool_use_id":"A","message":{"id":"m3","content":[{"type":"tool_use","id":"C","name":"Read","input":{"file_path":"/out"}}]}}`,
			`{"type":"user","parent_tool_use_id":"A","message":{"content":[{"type":"tool_result","tool_use_id":"C","content":"x"}]}}`,
			`{"type":"system","subtype":"task_notification","task_id":"S","tool_use_id":"A","status":"completed","summary":"It is made."}`,
			"# spoken to with another tool",
			`{"type":"system","subtype":"task_started","task_id":"S","tool_use_id":"D","is_backgrounded":true,"task_type":"local_agent"}`,
		), `
Did {"Turn":"#3","Step":{"key":"B","parent":"A","kind":"command","state":"running","command":"make"}}
Did {"Turn":"#3","Step":{"key":"B","parent":"A","kind":"command","state":"done","command":"make"}}
Did {"Turn":"#3","Step":{"key":"A","kind":"agent","state":"done","name":"look","text":"Look.","output":"It is being made."}}
> {"request":{"subtype":"stop_task","task_id":"T"},"request_id":"#4","type":"control_request"}
Resisted {"Turn":"#3","Key":"B"}
Did {"Turn":"#3","Step":{"key":"B","parent":"A","kind":"command","state":"done","command":"make","exit_code":0}}
# told what came of it
Did {"Turn":"#3","Step":{"key":"#5","parent":"A","kind":"words","state":"done","text":"It is being made."}}
Did {"Turn":"#3","Step":{"key":"A","kind":"agent","state":"running","name":"look","text":"Look."}}
Did {"Turn":"#3","Step":{"key":"C","parent":"A","kind":"look","state":"running","name":"Read","detail":"/out"}}
Did {"Turn":"#3","Step":{"key":"C","parent":"A","kind":"look","state":"done","name":"Read","detail":"/out"}}
Did {"Turn":"#3","Step":{"key":"A","kind":"agent","state":"done","name":"look","text":"Look.","output":"It is made."}}
# spoken to with another tool
Did {"Turn":"#3","Step":{"key":"#6","parent":"A","kind":"words","state":"done","text":"It is made."}}
Did {"Turn":"#3","Step":{"key":"A","kind":"agent","state":"running","name":"look","text":"Look."}}
`},
		"one of several is ended": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"tool_use","id":"A","name":"Bash","input":{"command":"serve"}},{"type":"tool_use","id":"B","name":"Agent","input":{"description":"look","prompt":"Look."}},{"type":"tool_use","id":"C","name":"Bash","input":{"command":"watch"}}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"A","content":"x"}]},"tool_use_result":{"stdout":"","stderr":"","backgroundTaskId":"T"}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"C","content":"x"}]},"tool_use_result":{"stdout":"","stderr":"","backgroundTaskId":"W"}}`,
			endOne("B"), // nobody knows yet what it is called
			`{"type":"system","subtype":"task_started","task_id":"S","tool_use_id":"B"}`,
			"# from here",
			endOne("A"), endOne("B"),
			`{"type":"system","subtype":"task_notification","task_id":"T","tool_use_id":"A","status":"stopped","summary":"serve","output_file":"/tmp/serve"}`,
			`{"type":"control_response","response":{"subtype":"success","request_id":"<stop_task/1>"}}`,
			`{"type":"control_response","response":{"subtype":"error","request_id":"<stop_task/2>","error":"No task found with ID: S"}}`,
			"# told nothing but that it was done",
			endOne("C"),
			`{"type":"control_response","response":{"subtype":"success","request_id":"<stop_task>"}}`,
		), `
> {"request":{"subtype":"stop_task","task_id":"T"},"request_id":"#4","type":"control_request"}
> {"request":{"subtype":"stop_task","task_id":"S"},"request_id":"#5","type":"control_request"}
Did {"Turn":"#3","Step":{"key":"A","kind":"command","state":"stopped","command":"serve","cut":true,"more":"/tmp/serve"}}
Resisted {"Turn":"#3","Key":"B"}
# told nothing but that it was done
> {"request":{"subtype":"stop_task","task_id":"W"},"request_id":"#6","type":"control_request"}
Did {"Turn":"#3","Step":{"key":"C","kind":"command","state":"stopped","command":"watch"}}
`},
		"tools of the vendor's": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"server_tool_use","id":"A","name":"web_search","input":{"query":"q"}}]}}`,
			`{"type":"assistant","uuid":"u2","message":{"id":"m1","content":[{"type":"web_search_tool_result","tool_use_id":"A","content":{"type":"web_search_tool_result_error","error_code":"max_uses_exceeded"}}]}}`,
			`{"type":"assistant","uuid":"u3","message":{"id":"m1","content":[{"type":"server_tool_use","id":"B","name":"web_fetch","input":{"url":"https://example.com"}}]}}`,
			`{"type":"assistant","uuid":"u4","message":{"id":"m2","content":[{"type":"text","text":"One."}]}}`,
			`{"type":"assistant","uuid":"u5","message":{"id":"m2","content":[{"type":"text","text":"Two."}]}}`,
			`{"type":"system","subtype":"compact_boundary","uuid":"u6","compact_metadata":{"trigger":"auto"}}`,
			`{"type":"result","subtype":"error_max_turns","is_error":true,"num_turns":9,"errors":["Reached the limit"]}`,
		), `
Did {"Turn":"#3","Step":{"key":"A","kind":"web","state":"running","name":"web_search","detail":"q"}}
Did {"Turn":"#3","Step":{"key":"A","kind":"web","state":"failed","name":"web_search","detail":"q","output":"max_uses_exceeded"}}
Did {"Turn":"#3","Step":{"key":"B","kind":"web","state":"running","name":"web_fetch","detail":"https://example.com"}}
Did {"Turn":"#3","Step":{"key":"B","kind":"web","state":"unanswered","name":"web_fetch","detail":"https://example.com"}}
> {"request":{"subtype":"get_context_usage"},"request_id":"#4","type":"control_request"}
Did {"Turn":"#3","Step":{"key":"u4:0","kind":"words","state":"done","text":"One.\n\nTwo."}}
Did {"Turn":"#3","Step":{"key":"u6","kind":"compact","state":"done"}}
> {"request":{"subtype":"get_context_usage"},"request_id":"#5","type":"control_request"}
TurnEnded {"Turn":"#3","State":"failed","Say":"","Problem":{"kind":"other","detail":"Reached the limit"}}
`},
		"requests": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"tool_use","id":"A","name":"mcp__mail__send","input":{"to":"x"}}]}}`,
			`{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool","tool_name":"mcp__mail__send","input":{"to":"x"},"tool_use_id":"A","decision_reason":"It leaves the machine.","permission_suggestions":[{"type":"setMode","mode":"acceptEdits"},{"type":"addRules","behavior":"allow","destination":"localSettings","rules":[{"toolName":"mcp__mail__send"},{"toolName":"Bash","ruleContent":"a (b)"}]}]}}`,
			driver.Decision{How: driver.ApproveRoom},
			`{"type":"control_request","request_id":"q2","request":{"subtype":"can_use_tool","tool_name":"WebFetch","input":{"url":"https://example.com"},"tool_use_id":"B","permission_suggestions":[{"type":"setMode","mode":"acceptEdits"}]}}`,
			`{"type":"control_cancel_request","request_id":"q2"}`,
			driver.Decision{How: driver.Approve},
			`{"type":"control_request","request_id":"q3","request":{"subtype":"elicitation","mcp_server_name":"mail"}}`,
			`{"type":"control_request","request_id":"q4","request":{"subtype":"hook_callback"}}`,
			`{"type":"control_request","request_id":"q5","request":{"subtype":"can_use_tool","tool_name":"Edit","input":{"file_path":"/a","old_string":"b","new_string":"c\n"},"tool_use_id":"C"}}`,
			ended,
		), `
Did {"Turn":"#3","Step":{"key":"A","kind":"tool","state":"running","name":"mail.send","input":{"to":"x"}}}
Asked {"Turn":"#3","Request":{"id":"#4","step":"A","kind":"tool","name":"mail.send","input":{"to":"x"},"why":"It leaves the machine.","scope":"mcp__mail__send\nBash(a \\(b\\))"}}
> {"response":{"request_id":"q1","response":{"behavior":"allow","updatedInput":{"to":"x"},"updatedPermissions":[{"behavior":"allow","destination":"session","rules":[{"toolName":"mcp__mail__send"},{"toolName":"Bash","ruleContent":"a (b)"}],"type":"addRules"}]},"subtype":"success"},"type":"control_response"}
Granted {"Grant":"mcp__mail__send"}
Granted {"Grant":"Bash(a \\(b\\))"}
Asked {"Turn":"#3","Request":{"id":"#5","step":"B","kind":"tool","name":"WebFetch","input":{"url":"https://example.com"}}}
Withdrawn {"Request":"#5"}
> {"response":{"request_id":"q3","response":{"action":"decline"},"subtype":"success"},"type":"control_response"}
Did {"Turn":"#3","Step":{"key":"#6","kind":"notice","state":"done","text":"CANNOT ASK mail"}}
> {"response":{"error":"not supported: hook_callback","request_id":"q4","subtype":"error"},"type":"control_response"}
Asked {"Turn":"#3","Request":{"id":"#7","step":"C","kind":"edit","files":[{"path":"/a","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n+c\n","added":1,"removed":1}]}}
Did {"Turn":"#3","Step":{"key":"A","kind":"tool","state":"unanswered","name":"mail.send","input":{"to":"x"}}}
Withdrawn {"Request":"#7"}
TurnEnded {"Turn":"#3","State":"failed","Say":"","Problem":{"kind":"ended","detail":"cut off"}}
`},
		// Whatever a yes allows is shown, besides the command or the change too.
		// Rules are all of what it suggests that is ever agreed to.
		"requests for more": {ready(
			`{"type":"control_request","request_id":"a","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make","description":"Build","run_in_background":false,"dangerouslyDisableSandbox":true},"tool_use_id":"A","description":"Build","blocked_path":"/srv/out"}}`,
			`{"type":"control_request","request_id":"b","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"rm /srv/out","timeout":null},"tool_use_id":"B","blocked_path":"/srv/out","permission_suggestions":[{"type":"addDirectories","directories":["/srv"]},{"type":"addRules","behavior":"deny","rules":[{"toolName":"Read"}]}]}}`,
			driver.Decision{How: driver.ApproveRoom},
			`{"type":"control_request","request_id":"c","request":{"subtype":"can_use_tool","tool_name":"Edit","input":{"file_path":"/w/a","old_string":"b","new_string":"c","replace_all":true},"tool_use_id":"C"}}`,
			`{"type":"control_request","request_id":"d","request":{"subtype":"can_use_tool","tool_name":"NotebookEdit","input":{"notebook_path":"/w/n","new_source":"","edit_mode":"delete","cell_id":"x"},"tool_use_id":"D"}}`,
			`{"type":"control_request","request_id":"e","request":{"subtype":"can_use_tool","tool_name":"Read","input":{"file_path":"/w/link"},"tool_use_id":"E","blocked_path":"/etc/shadow"}}`,
			`{"type":"control_request","request_id":"f","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"script":"make"},"tool_use_id":"F"}}`,
			`{"type":"control_request","request_id":"g","request":{"subtype":"can_use_tool","tool_name":"Write","input":{"path":"/w/a","content":"b"},"tool_use_id":"G"}}`,
		), `
Asked {"Turn":"#3","Request":{"id":"#4","step":"A","kind":"command","command":"make","input":{"blocked_path":"/srv/out","dangerouslyDisableSandbox":true},"why":"Build"}}
Asked {"Turn":"#3","Request":{"id":"#5","step":"B","kind":"command","command":"rm /srv/out"}}
> {"response":{"request_id":"b","response":{"behavior":"allow","updatedInput":{"command":"rm /srv/out","timeout":null}},"subtype":"success"},"type":"control_response"}
Asked {"Turn":"#3","Request":{"id":"#6","step":"C","kind":"edit","files":[{"path":"/w/a","kind":"change","diff":"@@ -1,1 +1,1 @@\n-b\n+c\n","added":1,"removed":1}],"input":{"replace_all":true}}}
Asked {"Turn":"#3","Request":{"id":"#7","step":"D","kind":"edit","files":[{"path":"/w/n","kind":"change","added":0,"removed":0}],"input":{"cell_id":"x","edit_mode":"delete"}}}
Asked {"Turn":"#3","Request":{"id":"#8","step":"E","kind":"tool","name":"Read","input":{"blocked_path":"/etc/shadow","file_path":"/w/link"}}}
Asked {"Turn":"#3","Request":{"id":"#9","step":"F","kind":"tool","name":"Bash","input":{"script":"make"}}}
Asked {"Turn":"#3","Request":{"id":"#10","step":"G","kind":"tool","name":"Write","input":{"path":"/w/a","content":"b"}}}
`},
		"stopped, and what was said late": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"tool_use","id":"A","name":"Bash","input":{"command":"make"}}]}}`,
			say("b", "Also this.", driver.Settings{}),
			`{"type":"command_lifecycle","command_uuid":"b","state":"queued"}`,
			stop, stop,
			say("c", "And this.", driver.Settings{Model: "haiku"}),
			`{"type":"control_response","response":{"subtype":"success","request_id":"<interrupt>","response":{"still_queued":["b"]}}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"A","is_error":true,"content":"STOP what you are doing"}]},"tool_result_meta":[{"id":"A","non_execution_kind":"user-rejected"}]}`,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","num_turns":2}`,
			`{"type":"system","subtype":"init","session_id":"s1"}`,
			`{"type":"user","uuid":"b","isReplay":true,"message":{"content":"Also this."}}`,
			`{"type":"result","subtype":"success","is_error":false,"num_turns":1}`,
			`{"type":"control_response","response":{"subtype":"success","request_id":"<set_model>","response":{}}}`,
			`{"type":"system","subtype":"init","session_id":"s1"}`,
			`{"type":"user","uuid":"c","isReplay":true,"message":{"content":"And this."}}`,
			`{"type":"result","subtype":"success","is_error":false,"num_turns":1}`,
			say("d", "Back.", driver.Settings{}),
			`{"type":"control_response","response":{"subtype":"error","request_id":"<set_model>","error":"It could not be asked for","error_code":"check_failed"}}`,
		), `
Did {"Turn":"#3","Step":{"key":"A","kind":"command","state":"running","command":"make"}}
> {"message":{"content":"Also this.","role":"user"},"parent_tool_use_id":null,"type":"user","uuid":"b"}
> {"request":{"subtype":"interrupt"},"request_id":"#4","type":"control_request"}
Did {"Turn":"#3","Step":{"key":"A","kind":"command","state":"stopped","command":"make"}}
TurnEnded {"Turn":"#3","State":"stopped","Say":"","Problem":null}
> {"message":{"content":"And this.","role":"user"},"parent_tool_use_id":null,"type":"user","uuid":"c"}
TurnBegan {"Turn":"#5","Alone":false}
Taken {"Input":"b","Turn":"#5"}
TurnEnded {"Turn":"#5","State":"done","Say":"","Problem":null}
TurnBegan {"Turn":"#6","Alone":false}
Taken {"Input":"c","Turn":"#6"}
> {"request":{"model":"haiku","subtype":"set_model"},"request_id":"#7","type":"control_request"}
TurnEnded {"Turn":"#6","State":"done","Say":"","Problem":null}
TurnBegan {"Turn":"#8","Alone":false}
Taken {"Input":"d","Turn":"#8"}
TurnEnded {"Turn":"#8","State":"failed","Say":"","Problem":{"kind":"busy","detail":"It could not be asked for"}}
`},
		"not understood": {ready(
			`{"type":"assistant","uuid":"u1","message":{"id":7,"content":[{"type":"text","text":"Still."},{"type":"new","text":{"a":1}}]},"error":{"a":1}}`,
			`{"type":"assistant","uuid":"u`, `null`, `[]`, `7`, `{"type":"else"}`, `{"type":"user","message":{"content":7}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"nobody's","content":"x"}]}}`,
			`{"type":"control_response","response":{"request_id":"nobody's"}}`,
			`{"type":"result","subtype":"success","is_error":false,"num_turns":1}`,
		), `
TurnEnded {"Turn":"#3","State":"done","Say":"Still.","Problem":null}
`},
		"what a process before left": {told{
			`{"type":"control_response","response":{"subtype":"success","request_id":"<initialize>","response":{}}}`,
			`{"type":"control_response","response":{"subtype":"error","request_id":"<get_settings>","error":"unknown"}}`,
			say("a", "/clear", driver.Settings{}), say("a", "/clear", driver.Settings{}),
			`{"type":"system","subtype":"task_notification","task_id":"T","status":"stopped","summary":"x"}`,
			`{"type":"system","subtype":"init","session_id":"s1"}`,
			`{"type":"result","subtype":"success","is_error":false,"num_turns":0,"origin":{"kind":"task-notification"}}`,
			`{"type":"user","uuid":"a","isReplay":true,"message":{"content":" /clear"}}`,
			`{"type":"command_lifecycle","command_uuid":"a","state":"completed"}`,
		}, `
> {"request":{"subtype":"initialize"},"request_id":"#1","type":"control_request"}
> {"request":{"subtype":"get_settings"},"request_id":"#2","type":"control_request"}
> {"message":{"content":" /clear","role":"user"},"parent_tool_use_id":null,"type":"user","uuid":"a"}
TurnBegan {"Turn":"#3","Alone":false}
Opened {"Session":"s1"}
Taken {"Input":"a","Turn":"#3"}
Did {"Turn":"#3","Step":{"key":"#4","kind":"notice","state":"done","text":"HEARD BEFORE"}}
TurnEnded {"Turn":"#3","State":"done","Say":"","Problem":null}
`},
	} {
		t.Run(name, func(t *testing.T) { c.told.check(t, driver.Claude(), driver.Open{Directory: "/w"}, c.want) })
	}
}
