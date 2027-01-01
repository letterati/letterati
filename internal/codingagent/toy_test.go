package codingagent_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

// toy is a coding agent that is a few lines of bash. One line is one thing
// that happened, or one thing it is told, and what it does is written in what
// the user says, one instruction behind each "; ":
//
//	step <text>   a step, done
//	big <n>       a step whose output has n bytes
//	hold          the turn goes on until something else is said
//	ask <text>    a request; the turn goes on after the answer. One that begins
//	              with "often" can be approved for the room, and one with
//	              "long" is very long
//	die           it ends at once
//	deaf          the process that hears this first hears nothing any more
//	stubborn      it does not stop when it is told to
//	later         after the turn it begins another by itself
//	nul           a step with a NUL in it, as a vendor may pass one on
//	edit <path>   a file that it changed, and one it could not with "fails"
//	runs <text>   a command that it ran in its directory
//
// When it is to make its conversation shorter, it does so after the turn: at once, or
// with the file "slow" in the directory below when it is told to stop, or never with
// "dies" there, for it ends then.
//
// The last of what it is told is its answer. In its home directory it keeps
// its sessions, all it has heard, and the answers it got.
type toy struct{}

const program = `
mkdir -p ~/toy; session="$1"; model="$2"; grants="$3"; shift 3
uuid() { cat /proc/sys/kernel/random/uuid; }
if [ -n "$session" ]; then
	[ -e ~/toy/session-$session ] || { echo "lost"; cat >/dev/null; exit 1; }
else
	session=$(uuid); touch ~/toy/session-$session
fi
echo "opened $session"
turn=; asked=; stubborn=; later=; wanted=; slow=; key=0
shorten() {
	wanted=; echo compacting; echo x >>~/toy/compactions
	if [ -e ~/toy/dies ]; then echo "it hurts" >&2; exit 3; fi
	if [ -e ~/toy/slow ]; then slow=1; else echo "compacted done"; fi
}
begin() { turn=$(uuid); echo "began $turn $1"; }
finish() { echo "ended $turn done $1"; turn=; if [ -n "$later" ]; then later=; begin alone; echo "ended $turn done by itself"; turn=; fi; [ -z "$wanted" ] || shorten; }
obey() {
	local rest="$1; " one last= hold=
	while [ -n "$rest" ]; do
		one="${rest%%; *}"; rest="${rest#*; }"; last="$one"; key=$((key + 1))
		case "$one" in
		"step "*) echo "did $turn $$-$key done ${one#step }" ;;
		"big "*) echo "big $turn $$-$key $(head -c ${one#big } /dev/zero | tr '\0' x)" ;;
		"nul") echo "nul $turn $$-$key" ;;
		"edit "*) echo "edited $turn $$-$key done ${one#edit }" ;;
		"fails "*) echo "edited $turn $$-$key failed ${one#fails }" ;;
		"runs "*) echo "ran $turn $$-$key ${one#runs }" ;;
		"hold") hold=1; echo "did $turn $$-$key running holding" ;;
		"ask "*) hold=1; asked=$(uuid); echo "asked $turn $asked ${one#ask }" ;;
		"die") echo "it hurts" >&2; exit 3 ;;
		"stubborn") stubborn=1 ;;
		"later") later=1 ;;
		"settings") last="$model" ;;
		"grants") last="$grants" ;;
		esac
	done
	[ -n "$hold" ] || finish "$last"
}
while read -r what id text; do
	case "$what" in
	say)
		case "$text" in deaf*) if [ ! -e ~/toy/deaf ]; then touch ~/toy/deaf; cat >/dev/null; exit; fi ;; esac
		[ -n "$turn" ] || begin
		echo "taken $id $turn"
		echo "$text" >>~/toy/heard
		obey "$text" ;;
	compact) if [ -n "$turn" ]; then wanted=1; else shorten; fi ;;
	stop) if [ -n "$wanted$slow" ]; then wanted=; slow=; echo "compacted stopped"; fi
		if [ -n "$turn" ] && [ -z "$stubborn" ]; then [ -z "$asked" ] || echo "withdrawn $asked"; asked=; echo "ended $turn stopped "; turn=; fi ;;
	answer) [ "$id" = "$asked" ] || continue; echo "$text" >>~/toy/answers; asked=; case "$text" in approved_room*) echo "granted $text" ;; esac; finish "$text" ;;
	settle) model="$id" ;;
	esac
done
`

type toySession struct {
	Turn string
	// Unread are the inputs there is no sign of yet.
	Unread []string
	// Compacts says that its conversation is to be made shorter, Began that it is.
	Compacts, Began bool
}

func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (toy) Command(o driver.Open, errors string) string {
	grants := make([]string, len(o.Grants))
	for i, g := range o.Grants {
		grants[i] = string(g)
	}
	return "bash -c " + quoted(program) + " toy " + quoted(o.Session) + " " + quoted(o.Model) + " " + quoted(strings.Join(grants, ",")) + " 2>" + errors
}

func (toy) Begin(driver.Open) (driver.Session, driver.Result) { return &toySession{}, driver.Result{} }

func (toy) Load(state json.RawMessage) (driver.Session, error) {
	s := &toySession{}
	return s, json.Unmarshal(state, s)
}

func (toy) Look(run driver.Run) (driver.Standing, error) {
	out, code, err := run("cat; exit 7", "toy 1")
	if err != nil || code != 7 || out != "toy 1" {
		return driver.Standing{}, errors.Join(err, errors.New("it said "+out+strconv.Itoa(code)))
	}
	return driver.Standing{Installed: true, Version: out}, nil
}

func (toy) Quota(driver.Run) driver.Account { return driver.Account{} }

func (s *toySession) MarshalJSON() ([]byte, error) {
	type plain toySession
	return json.Marshal((*plain)(s))
}

func (s *toySession) Line(line []byte) driver.Result {
	what, rest, _ := strings.Cut(string(line), " ")
	id, rest, _ := strings.Cut(rest, " ")
	var h driver.Happening
	switch what {
	case "opened":
		h = driver.Opened{Session: id}
	case "lost":
		h = driver.Lost{}
	case "began":
		s.Turn = id
		h = driver.TurnBegan{Turn: id, Alone: rest == "alone"}
	case "taken":
		s.Unread = slices.DeleteFunc(s.Unread, func(i string) bool { return i == id })
		h = driver.Taken{Input: id, Turn: rest}
	case "did", "big", "nul", "edited", "ran":
		key, text, _ := strings.Cut(rest, " ")
		step := driver.Step{Key: key, Kind: driver.Command, State: driver.Done, Command: "cat", Output: text}
		switch what {
		case "did":
			state, words, _ := strings.Cut(text, " ")
			step = driver.Step{Key: key, Kind: driver.Words, State: driver.State(state), Text: words}
		case "edited":
			state, file, _ := strings.Cut(text, " ")
			step = driver.Step{Key: key, Kind: driver.Edit, State: driver.State(state), Files: []driver.File{{Path: file, Kind: "change", Diff: "@@ -1 +1,2 @@\n-a\n+b\n+c\n", Added: 2, Removed: 1}}}
		case "ran":
			step.Command = text
		case "nul":
			step.Output, step.Input = "a\x00\x1b[1mb", json.RawMessage(`{"a":"\u0000"}`)
		}
		h = driver.Did{Turn: id, Step: step}
	case "asked":
		request, text, _ := strings.Cut(rest, " ")
		if strings.HasPrefix(text, "long") {
			text += strings.Repeat(" and on", 20_000) + " to the end"
		}
		h = driver.Asked{Turn: id, Request: driver.Request{ID: request, Kind: driver.Command, Command: text, Scope: map[bool]string{true: "all"}[strings.HasPrefix(text, "often")]}}
	case "withdrawn":
		h = driver.Withdrawn{Request: id}
	case "compacting":
		s.Began = true
		h = driver.Compacting{Tokens: 1000}
	case "compacted":
		s.Compacts, s.Began = false, false
		h = driver.Compacted{State: driver.State(id)}
	case "granted":
		h = driver.Granted{Grant: json.RawMessage(`{"a":1}`)}
	case "ended":
		state, say, _ := strings.Cut(rest, " ")
		s.Turn = ""
		h = driver.TurnEnded{Turn: id, State: driver.State(state), Say: say}
	default:
		return driver.Result{}
	}
	return driver.Result{What: []driver.Happening{h}}
}

func (s *toySession) Say(in driver.Input, _ driver.Settings) driver.Result {
	s.Unread = append(s.Unread, in.ID)
	return driver.Result{Write: []byte("say " + in.ID + " " + strings.ReplaceAll(in.Text, "\n", " ") + "\n")}
}

func (s *toySession) Compact() driver.Result {
	s.Compacts = true
	return driver.Result{Write: []byte("compact\n")}
}

func (s *toySession) Stop() driver.Result {
	if s.Turn == "" && !s.Compacts {
		return driver.Result{}
	}
	return driver.Result{Write: []byte("stop\n")}
}

func (s *toySession) Answer(request string, d driver.Decision) driver.Result {
	return driver.Result{Write: []byte("answer " + request + " " + string(d.How) + " " + d.Reason + "\n")}
}

func (s *toySession) Settle(o driver.Settings) driver.Result {
	return driver.Result{Write: []byte("settle " + o.Model + "\n")}
}

func (s *toySession) Ended(said string) driver.Result {
	if s.Began {
		return driver.Result{What: []driver.Happening{driver.Compacted{State: driver.Failed, Problem: &driver.Problem{Kind: driver.ProblemEnded, Detail: said}}}}
	}
	if s.Turn == "" {
		return driver.Result{}
	}
	h := driver.TurnEnded{Turn: s.Turn, State: driver.Failed, Problem: &driver.Problem{Kind: driver.ProblemEnded, Detail: said}}
	s.Turn = ""
	return driver.Result{What: []driver.Happening{h}}
}

func (*toySession) Tasks() []driver.Task { return nil }

func (*toySession) Printing() []driver.Printing { return nil }

func (*toySession) End(string) driver.Result { return driver.Result{} }

func (*toySession) Untold() []string { return nil }

func (*toySession) Context() *driver.Context { return nil }

func (s *toySession) Busy() bool       { return s.Turn != "" || s.Compacts }
func (s *toySession) Unanswered() bool { return len(s.Unread) > 0 }
