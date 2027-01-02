package daemon_test

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

var ada = &spacev1.Caller{Agent: "Ada O'Neill", Conversation: "7d1c"}

// TestTheCommandOnThePath: a command of an agent's finds `letterati`, and before
// another program of that name; it knows for whom it runs, and so does what it
// starts. Nobody else's command has any of that.
func TestTheCommandOnThePath(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	// As on a machine where the core runs as well.
	profile := "mkdir -p ~/other && printf '#!/bin/sh\necho another\n' > ~/other/letterati && chmod +x ~/other/letterati && export PATH=~/other:$PATH\n"
	put(t, s.home+"/.bash_profile", profile)
	c, _ := s.start(0)
	const look = `letterati help | head -1; sh -c 'echo "$LETTERATI_AGENT|$LETTERATI_CONVERSATION"'`

	startProcess(t, c, &spacev1.StartProcessRequest{Id: "hers", Command: look, Caller: ada})
	if out, p := follow(t, c, "hers", 0); !strings.HasPrefix(out, "Usage: letterati ") || !strings.HasSuffix(out, "\nAda O'Neill|7d1c\n") || p.GetCommand() != look {
		t.Errorf("an agent's command, kept as %q, says %q", p.GetCommand(), out)
	}
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "nobodys", Command: look})
	if out, _ := follow(t, c, "nobodys", 0); out != "another\n|\n" {
		t.Errorf("another command says %q", out)
	}
	if _, err := c.StartProcess(t.Context(), connect.NewRequest(&spacev1.StartProcessRequest{Id: "nul", Command: "true", Caller: &spacev1.Caller{Agent: "a\x00b"}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a name with a NUL: %v", err)
	}
}

// TestAScriptForAnotherProgram: the first line says what runs it, with the input,
// the PATH and the exit status of any other command.
func TestAScriptForAnotherProgram(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	put(t, s.home+"/.bash_profile", "mkdir -p ~/tools && ln -sf \"$(command -v perl)\" ~/tools/mine && export PATH=~/tools:$PATH\n")
	c, _ := s.start(0)
	const script = `
my $it = <STDIN>;
my ($help) = qx(letterati help);
print "$it$ENV{LETTERATI_AGENT}\n", $help =~ /^Usage: letterati / ? "found\n" : "not found\n", $^W, "\n";
exit 3;`
	for id, first := range map[string]string{"short": "#!mine -w", "long": "#!/usr/bin/env -S mine -w"} {
		startProcess(t, c, &spacev1.StartProcessRequest{Id: id, Command: first + script, InitialInput: []byte("it's in\n"), Caller: ada})
		out, p := follow(t, c, id, 0)
		if out != "it's in\nAda O'Neill\nfound\n1\n" || p.GetExitCode() != 3 || p.GetCommand() != first+script {
			t.Errorf("%s: ended with %d and says %q", first, p.GetExitCode(), out)
		}
	}
}

// ran is how a command ended.
type ran struct {
	code     int
	out, err string
}

// letterati is a run of the command in the background, within the test. The environment is the
// test's.
func letterati(args ...string) <-chan ran {
	done := make(chan ran, 1)
	go func() {
		var out, errs bytes.Buffer
		code := daemon.Run(args, strings.NewReader(""), &out, &errs)
		done <- ran{code, out.String(), errs.String()}
	}()
	return done
}

func ended(t *testing.T, c <-chan ran) ran {
	t.Helper()
	select {
	case r := <-c:
		return r
	case <-time.After(20 * time.Second):
		t.Fatal("the command does not end")
		return ran{}
	}
}

func answered(t *testing.T, c spacev1connect.DaemonServiceClient, a *spacev1.AnswerCallRequest) {
	t.Helper()
	if _, err := c.AnswerCall(t.Context(), connect.NewRequest(a)); err != nil {
		t.Fatal(err)
	}
}

func next(t *testing.T, calls <-chan *spacev1.TakeCallsResponse) *spacev1.TakeCallsResponse {
	t.Helper()
	select {
	case one := <-calls:
		return one
	case <-time.After(20 * time.Second):
		t.Fatal("nothing was asked")
		return nil
	}
}

func TestAsking(t *testing.T) {
	s := newSpace(t)
	c, _ := s.start(0)
	t.Setenv("HOME", s.home)
	t.Setenv("LETTERATI_AGENT", "Ada")
	t.Setenv("LETTERATI_CONVERSATION", "7d1c")

	// Nobody listens: it fails soon, and nothing is kept.
	began := time.Now()
	if r := ended(t, letterati(daemon.Try, "early")); r.code != 1 || r.out != "" || !strings.Contains(r.err, "cannot be reached") || time.Since(began) > 10*time.Second {
		t.Errorf("without a core: %+v after %v", r, time.Since(began))
	}
	calls, stop := core(t, c)
	defer func() { stop() }()

	for name, a := range map[string]struct {
		answer *spacev1.AnswerCallRequest
		want   ran
	}{
		"done":     {&spacev1.AnswerCallRequest{Text: "Here."}, ran{0, "Here.\n", ""}},
		"silent":   {&spacev1.AnswerCallRequest{}, ran{0, "", ""}},
		"not done": {&spacev1.AnswerCallRequest{Text: "No.", Failed: true}, ran{1, "", "letterati: No.\n"}},
		"unknown":  {&spacev1.AnswerCallRequest{Unknown: true}, ran{2, "", "letterati: Letterati did not answer. Nobody knows whether it was done; look before you try again.\n"}},
	} {
		r := letterati(daemon.Try, name)
		one := next(t, calls)
		if one.GetCommand() != daemon.Try || string(one.GetArguments()) != `["`+name+`"]` || one.GetAgent() != "Ada" || one.GetConversation() != "7d1c" || one.GetId() == "" || one.GetTool() != "" {
			t.Errorf("%s: asked %+v", name, one)
		}
		a.answer.Ref = one.GetRef()
		answered(t, c, a.answer)
		if got := ended(t, r); got != a.want {
			t.Errorf("%s: ended as %+v, want %+v", name, got, a.want)
		}
	}

	// Who calls. The conversation is only that of whoever started the program.
	for _, w := range []struct {
		args                []string
		agent, conversation string
	}{
		{[]string{"--agent", "kim", daemon.Try}, "kim", ""},
		{[]string{daemon.Try, "--agent=kim"}, "kim", ""},
		{[]string{"--agent", " @ada ", daemon.Try}, "@ada", "7d1c"},
		{[]string{"--agent", "kim", daemon.Try, "--agent", "Ada"}, "Ada", "7d1c"},
	} {
		r := letterati(w.args...)
		one := next(t, calls)
		if one.GetAgent() != w.agent || one.GetConversation() != w.conversation {
			t.Errorf("%q: asked as %q in %q", w.args, one.GetAgent(), one.GetConversation())
		}
		answered(t, c, &spacev1.AnswerCallRequest{Ref: one.GetRef()})
		ended(t, r)
	}

	// Cut off before the answer: nobody knows, and the core that comes next is not
	// asked again.
	r := letterati(daemon.Try, "cut")
	next(t, calls)
	stop()
	if got := ended(t, r); got.code != 2 || !strings.Contains(got.err, "Nobody knows") {
		t.Errorf("cut off: %+v", got)
	}
	calls, stop = core(t, c)
	r = letterati(daemon.Try, "after")
	if one := next(t, calls); string(one.GetArguments()) != `["after"]` {
		t.Errorf("the next core is asked %s", one.GetArguments())
	} else {
		answered(t, c, &spacev1.AnswerCallRequest{Ref: one.GetRef()})
	}
	ended(t, r)

	// What it says without the core.
	for _, w := range []struct {
		args []string
		code int
		says string
	}{
		{nil, 1, "Usage: letterati"},
		{[]string{"help"}, 0, "/.letterati/bin/letterati --agent \"Ada\" <subcommand>"},
		{[]string{"--help"}, 0, "Usage: letterati"},
		{[]string{"forward", "close", "p3000", "--help"}, 0, "Usage: letterati forward open"},
		{[]string{"serve"}, 1, "There is no subcommand \"serve\""},
		{[]string{"--quietly", "event"}, 1, "-quietly"},
		{[]string{daemon.Try, strings.Repeat("a", daemon.MaxArguments)}, 1, "too long"},
	} {
		if got := ended(t, letterati(w.args...)); got.code != w.code || !strings.Contains(got.out+got.err, w.says) {
			t.Errorf("%.40q: %+v", w.args, got)
		}
	}
}

// TestAskingWhileTheDaemonIsReplaced: what is asked just then reaches the new one.
func TestAskingWhileTheDaemonIsReplaced(t *testing.T) {
	s := newSpace(t)
	s.start(0)
	t.Setenv("HOME", s.home)
	s.kill()
	r := letterati(daemon.Try, "meanwhile")
	c, _ := s.start(1)
	calls, stop := core(t, c)
	defer stop()
	select {
	case one := <-calls:
		answered(t, c, &spacev1.AnswerCallRequest{Ref: one.GetRef(), Text: "Here."})
		if got := ended(t, r); got.code != 0 {
			t.Errorf("ended as %+v", got)
		}
	case got := <-r:
		// On a machine so busy that no daemon was there in time.
		if got.code != 1 || !strings.Contains(got.err, "cannot be reached") {
			t.Errorf("ended as %+v", got)
		}
	}
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
