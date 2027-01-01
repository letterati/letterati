package driver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Antigravity is Google's, as `agy acp`.
//
// Its subagents tell nothing of what they do unless they ask for approval, and
// nothing of their end but that the turn ends after them. It has a tool to set
// itself a timer, which nothing but a hook in a directory of its own could turn
// off; a timer is gone when the process ends.
//
// When it makes a conversation shorter by itself it does not say so, and nowhere
// tells at what length it will: the length only is less the next time. When it does so
// because the user wants it, nothing says that it worked but that it is done and had no
// word to say; how long the conversation is then shows with the next call to the model.
func Antigravity() Driver {
	return acp{acpVendor{
		Name: "Antigravity",
		Start: func(errors string) string {
			return "exec 2>" + errors + "\n" + agySignedIn + "\n" + agyConfigured + "\nexec agy acp"
		},
		Meta: func(instructions, room string) map[string]any {
			own := map[string]any{}
			if instructions != "" {
				// Subagents do not have the tools of the room then. The other way
				// would be a file in another directory that it works in too.
				own["systemPrompt"] = map[string]any{"append": instructions}
			}
			if room != "" {
				// Else it is told their names only, and reads what each is for
				// out of files of its own before it uses one.
				own["eagerMcpServers"] = []string{room}
			}
			return map[string]any{"antigravity": own}
		},
		Configured: agySettings,
		Lost: func(_ int, message string) bool {
			return strings.HasPrefix(message, "Failed to read session") || strings.HasPrefix(message, "Session not found")
		},
		Failed: func(said string) (string, bool) { return strings.CutPrefix(strings.TrimSpace(said), "⚠ ") },
		Problem: func(why string) string {
			for _, k := range agyProblems {
				if k.words.MatchString(why) {
					return k.kind
				}
			}
			return ProblemOther
		},
		Refine: agyRefine,
		Shown:  agyShown,
		Why:    "toolSummary",
		Parent: func(call string) string {
			conversation, _, below := strings.Cut(call, ":")
			if !below {
				return ""
			}
			return conversation
		},
		Idle:    "/usage",
		Compact: "/compact",
		End:     agyEnd,
		Stands:  agyStands,
		Counts:  agyCounts,
	}}
}

// agyShown leaves out several edits of one file only when a request shows all of
// each: one may say that it is for every place where its text is found.
func agyShown(input json.RawMessage) []string {
	shown := []string{"CommandLine", "Cwd", "WaitMsBeforeAsync", "NotificationTimeoutSeconds", "Path", "Target", "Replacement", "Content"}
	var in struct {
		Edits []json.RawMessage `json:"Edits"`
	}
	if understood(input, &in) && !slices.ContainsFunc(in.Edits, func(one json.RawMessage) bool { return len(beyond(one, "Target", "Replacement")) > 0 }) {
		shown = append(shown, "Edits")
	}
	return shown
}

// agyEnd ends the processes of a command. Antigravity itself has a way to do that for
// its model only; but it runs each command with a variable that names the tool call,
// and what the command starts belongs to it even if it has cleaned its environment.
// All of them are asked at once, for a shell goes on with what follows what has ended.
// What does not end when asked to is killed.
func agyEnd(call string) string {
	if conversation, own, below := strings.Cut(call, ":"); below && conversation != "" {
		call = own
	}
	if !agyCall.MatchString(call) {
		return ""
	}
	return strings.Replace(agyKill, "CALL", call, 1)
}

var agyCall = regexp.MustCompile(`^[\w.-]{4,200}$`)

const agyKill = `all() {
	found=
	for p in /proc/[0-9]*; do
		{ tr '\0' '\n' <"$p/environ" | grep '^ANTIGRAVITY_SOURCE_METADATA=' | grep -qF '"CALL"'; } 2>/dev/null && found="$found ${p#/proc/}"
	done
	more=$found
	while [ -n "$more" ]; do
		more=
		for p in /proc/[0-9]*; do
			id=${p#/proc/} by=$(sed 's/^.*) . //; s/ .*//' "$p/stat" 2>/dev/null)
			case " $found " in *" $id "*) continue ;; esac
			case " $found " in *" ${by:-none} "*) more=1 found="$found $id" ;; esac
		done
	done
}
all
[ -z "$found" ] || kill $found
for i in 1 2 3 4 5; do
	sleep 1
	all
	[ -n "$found" ] || exit 0
done
kill -9 $found`

// agySignedIn exits with 0 when it is signed in, and leaves the environment in
// which it is. In what it takes for a session over SSH it looks for that in a
// file only, and elsewhere in the system's keyring only. The user signs in over
// SSH as a rule, and the daemon's environment says nothing of that, so that is
// looked at first. With an API key it is not signed in, and works. What it
// prints names the account, and goes nowhere but into the variable how.
const agySignedIn = `agy_in() { how=$(agy login --status </dev/null 2>/dev/null); }
agy_key() { [ -n "$GEMINI_API_KEY" ] && grep -qE '"modelProvider": *"gemini"' "$HOME/.gemini/antigravity-cli/settings.json" 2>/dev/null; }
export SSH_CONNECTION="${SSH_CONNECTION:-127.0.0.1 0 127.0.0.1 22}"
agy_in || { unset SSH_CONNECTION SSH_CLIENT SSH_TTY; agy_in; } || agy_key`

// agyConfigured prints the model of its configuration, without asking one. In a
// conversation over the protocol it would begin with another.
const agyConfigured = `agy -p /model --output-format json --print-timeout 20s </dev/null 2>/dev/null`

func agySettings(line []byte) (Settings, bool) {
	var l struct {
		Command struct {
			Name string `json:"name"`
			Data struct {
				ID     string `json:"id"`
				Effort string `json:"effort"`
			} `json:"data"`
		} `json:"command"`
	}
	if !understood(line, &l) || l.Command.Name != "model" || l.Command.Data.ID == "" {
		return Settings{}, false
	}
	m := l.Command.Data
	return Settings{Model: strings.TrimSuffix(m.ID, "-"+m.Effort), Effort: m.Effort}, true
}

var agyProblems = []struct {
	words *regexp.Regexp
	kind  string
}{
	{regexp.MustCompile(`(?i)\bquota\b|insufficient credits`), ProblemLimit},
	{regexp.MustCompile(`(?i)sign in|not logged in|authentication`), ProblemSignedOut},
	{regexp.MustCompile(`(?i)network issue|capacity|high demand|overloaded|temporarily`), ProblemBusy},
	{regexp.MustCompile(`(?i)unknown model|model .*not (available|found|supported)`), ProblemModel},
}

var (
	// agyHead stands before what a command printed.
	agyHead = regexp.MustCompile(`^(?:Duration: [^\n]*\n)?Command (?:exited with code -?\d+\.|was terminated[^\n]*)(?:\n+(?:Command output:\n|No output from the command\.\n?)|\n*$)`)
	// agyPicture is all it says of a picture that it read. The picture itself is for its
	// model alone.
	agyPicture = regexp.MustCompile(`^Showing binary file of type image/`)
	// agyCut stands before that when it is long. The middle is left out then.
	agyCut = regexp.MustCompile(`^The tool's output was truncated[^\n]*? in a file at (\S+?)\.?\n+(?:Here is a preview[^\n]*\n+)?`)
)

func agyRefine(t *acpTool, room string, step *Step) {
	var in struct {
		Command   string `json:"CommandLine"`
		Directory string `json:"Cwd"`

		Role   string `json:"Role"`
		Type   string `json:"TypeName"`
		Prompt string `json:"Prompt"`

		Server    string          `json:"ServerName"`
		Tool      string          `json:"ToolName"`
		Arguments json.RawMessage `json:"Arguments"`

		Overwrite bool `json:"Overwrite"`
	}
	_ = understood(t.Input, &in)
	if m := agyCut.FindStringSubmatch(step.Output); m != nil {
		step.Cut, step.More, step.Output = true, m[1], step.Output[len(m[0]):]
		if at, err := url.Parse(m[1]); err == nil && at.Scheme == "file" {
			step.More = at.Path
		}
	}
	if strings.HasPrefix(t.Name, "mcp_") || t.Name == "call_mcp_tool" {
		// It says of some that they are commands.
		step.Kind, step.Name, step.Input = Tool, t.Name, object(beyond(t.Input, "toolSummary"))
		step.Command = ""
	}
	if name, ok := strings.CutPrefix(t.Name, "mcp_"+room+"_"); ok && room != "" {
		step.Name = name
		return
	}
	if step.Kind == Look && step.State == Done && len(step.Pictures) == 0 && agyPicture.MatchString(step.Output) {
		step.Pictures = []Picture{{Path: step.Detail}}
	}
	switch t.Name {
	case "run_command":
		step.Command, step.Directory = in.Command, in.Directory
		step.Output = strings.ReplaceAll(step.Output, "\r\n", "\n")
		step.Output = step.Output[len(agyHead.FindString(step.Output)):]
		var out struct {
			Code *int `json:"exit_code"`
		}
		_ = understood(t.Output, &out)
		switch {
		case step.State == Running || out.Code == nil:
		case *out.Code < 0:
			step.State = Stopped // it was ended
		default:
			// For itself, one that failed is completed too.
			if step.ExitCode = out.Code; *out.Code != 0 {
				step.State = Failed
			}
		}
	case "invoke_subagent":
		*step = Step{Key: step.Key, Kind: Agent, State: step.State, Name: cmp.Or(in.Role, in.Type), Text: in.Prompt, Output: step.Output}
	case "write_file":
		// Before it is done, it does not tell of what is there already.
		if in.Overwrite && step.State == Running && len(step.Files) == 1 {
			step.Files[0].Kind = "change"
		}
	case "call_mcp_tool":
		// The way to the tools it was not shown at first.
		if in.Server != "" && in.Tool != "" {
			step.Name, step.Input = in.Server+"."+in.Tool, in.Arguments
			if in.Server == room {
				step.Name = in.Tool
			}
		}
	}
}

// agyLook tells first whether it is signed in, and then of the models and the
// one of its configuration, whichever comes first.
const agyLook = `command -v agy >/dev/null || exit 127
agy --version </dev/null 2>/dev/null | tail -n 1
` + agySignedIn + ` || exit 0
echo signed in
agy models </dev/null 2>/dev/null &
` + agyConfigured + `
wait`

// agyLevels are the efforts, weakest first.
var agyLevels = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

func agyStands(run Run) (Standing, error) {
	out, code, err := run(agyLook, "")
	if err != nil {
		return Standing{}, fmt.Errorf("ask Antigravity how it stands: %w", err)
	}
	if code == 127 {
		return Standing{}, nil
	}
	first, _, _ := strings.Cut(out, "\n")
	st := Standing{Installed: true, Version: versionIn(first)}
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if line == "signed in" {
			st.SignedIn = true
			continue
		}
		if own, ok := agySettings([]byte(line)); ok {
			st.Model, st.Effort = own.Model, own.Effort
			continue
		}
		// A model is listed once with each effort, as in
		// "some-model-high	Some Model (High)".
		id, name, ok := strings.Cut(line, "\t")
		if !ok || strings.Contains(id, " ") {
			continue
		}
		level := id[strings.LastIndex(id, "-")+1:]
		if slices.Contains(agyLevels, level) && strings.HasSuffix(name, ")") {
			id, name = strings.TrimSuffix(id, "-"+level), strings.TrimSpace(name[:strings.LastIndex(name, "(")])
		} else {
			level = ""
		}
		i := slices.IndexFunc(st.Models, func(m Model) bool { return m.ID == id })
		if i < 0 {
			i, st.Models = len(st.Models), append(st.Models, Model{ID: id, Name: name})
		}
		if m := &st.Models[i]; level != "" {
			m.Efforts = append(m.Efforts, level)
			slices.SortFunc(m.Efforts, func(a, b string) int { return slices.Index(agyLevels, a) - slices.Index(agyLevels, b) })
		}
	}
	return st, nil
}

// agyQuota tells how it is signed in, in words of its own, and then what is used. The
// key of its settings is used in spite of a login. Antigravity says how it is signed in
// behind the name of the account.
const agyQuota = `command -v agy >/dev/null || exit 127
` + agySignedIn + ` || exit 0
if agy_key; then how="API key"; fi
case $how in
*[Aa][Pp][Ii]\ [Kk][Ee][Yy]*) echo by use; exit;;
*"(Google OAuth)"*) echo by subscription;;
*) echo signed in;;
esac
agy usage --json </dev/null 2>&1`

func agyCounts(run Run) Account {
	out, code, err := run(agyQuota, "")
	if err != nil {
		return Account{Failure: reasonIn(err.Error())}
	}
	if code == 127 {
		return Account{}
	}
	a := Account{Installed: true}
	for line := range strings.Lines(out) {
		switch strings.TrimSpace(line) {
		case "signed in":
			a.SignedIn = true
		case "by subscription":
			a.SignedIn, a.Paid = true, BySubscription
		case "by use":
			a.SignedIn, a.Paid = true, ByUse
		}
	}
	if !a.SignedIn || a.Paid == ByUse {
		return a
	}
	var usage struct {
		Command struct {
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						Window string   `json:"window"`
						Left   *float64 `json:"remaining_fraction"`
						Resets string   `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if code != 0 || !jsonIn(out, &usage) {
		return a.counted(reasonIn(out))
	}
	for _, g := range usage.Command.Data.Groups {
		// It lists the longer one first.
		for _, w := range []struct {
			name    string
			minutes int
		}{{"5h", 5 * 60}, {"weekly", 7 * 24 * 60}} {
			for _, b := range g.Buckets {
				if b.Window == w.name && b.Left != nil {
					used := (1 - *b.Left) * 100
					a.count(g.Name, w.minutes, &used, moment(b.Resets))
				}
			}
		}
	}
	return a.counted("")
}
