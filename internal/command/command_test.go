package command_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/spacetools"
)

// bench is a machine, with agents that may use it and others.
type bench struct {
	*spacetest.Fixture
	t        *testing.T
	agents   *agents.Store
	tools    *spacetools.Tools
	commands *command.Commands
}

func newBench(t *testing.T) *bench {
	t.Helper()
	t.Parallel()
	b := &bench{Fixture: spacetest.New(t), t: t}
	if _, err := dbq.New(b.Pool).EnsureInstallation(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	b.agents = agents.New(b.Pool, clock.Real{}, b.Bell)
	b.agents.Machines = b.Manager
	b.answer()
	return b
}

// answer has the core that runs now answer the command.
func (b *bench) answer() {
	log := slog.New(slog.NewTextHandler(b.Log, nil))
	b.tools = spacetools.New(spacetools.Options{Pool: b.Pool, Clock: clock.Real{}, Log: log, Bell: b.Bell, Spaces: b.Manager})
	b.commands = command.New(command.Options{Pool: b.Pool, Clock: clock.Real{}, Bell: b.Bell, Spaces: b.Manager})
}

// cells is what a command printed, with a bar between two cells of a table.
func cells(printed string) string { return regexp.MustCompile(` {2,}`).ReplaceAllString(printed, "|") }

func (b *bench) exec(query string, args ...any) {
	b.t.Helper()
	if _, err := b.Pool.Exec(b.t.Context(), query, args...); err != nil {
		b.t.Fatal(err)
	}
}

// somebody is an agent that has woken before.
func (b *bench) somebody(name, handle string) agents.Agent {
	b.t.Helper()
	id := uuid.New()
	if err := b.agents.Write(b.t.Context(), agents.First{Agent: id, Letter: events.Letter{To: name, Text: "Hello."}, Language: "en"}); err != nil {
		b.t.Fatal(err)
	}
	b.exec("UPDATE agents SET awake_at = now(), handle = NULLIF($2, '') WHERE person_id = $1", id, handle)
	b.exec("DELETE FROM pending_wakes")
	all, err := b.agents.List(b.t.Context())
	for _, a := range all {
		if a.ID == id {
			return a
		}
	}
	b.t.Fatalf("no %s among %v %v", name, all, err)
	return agents.Agent{}
}

// room is a room where some agents are; it returns them as its members.
func (b *bench) room(archived bool, in ...agents.Agent) (id uuid.UUID, members []uuid.UUID) {
	b.t.Helper()
	id = uuid.New()
	b.exec("INSERT INTO conversations (id, topic, created_at, archived_at) VALUES ($1, 'The harbour', now(), CASE WHEN $2 THEN now() END)", id, archived)
	b.exec("INSERT INTO members (id, conversation_id, person_id, joined_at) SELECT gen_random_uuid(), $1, id, now() FROM persons WHERE kind = 'user'", id)
	for _, a := range in {
		m := uuid.New()
		b.exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now())", m, id, a.ID)
		members = append(members, m)
	}
	return id, members
}

// runs has an agent run a command, as a member of a conversation.
func (b *bench) runs(a agents.Agent, member uuid.UUID, line string) events.Command {
	b.t.Helper()
	raw, _ := json.Marshal(map[string]any{"command": line, "wait_seconds": 60, "space": "Test"})
	res, err := b.tools.Do(b.t.Context(), spacetools.Call{Agent: a.ID, Member: member, ID: uuid.NewString(), Name: spacetools.RunCommand, Args: raw})
	if err != nil {
		b.t.Fatal(err)
	}
	if res.Command.State != string(space.ProcessExited) {
		b.t.Fatalf("%s: %+v", line, res)
	}
	return res.Command
}

// ask is a program on the machine that asks the daemon as `letterati` does, for a
// subcommand that there is none of. It prints the outcome and the text.
func ask(agent, conversation, subcommand string) string {
	body, _ := json.Marshal(map[string]any{"id": uuid.NewString(), "command": subcommand, "agent": agent, "conversation": conversation, "arguments": "WzFd"})
	return fmt.Sprintf(`perl -MIO::Socket::UNIX -e '
my $s = IO::Socket::UNIX->new(Peer => "$ENV{HOME}/.letterati/run/daemon.sock") or die $!;
my $b = q(%s);
print $s "POST /letterati.space.mcp.v1.CallService/Ask HTTP/1.1\r\nHost: space\r\nConnection: close\r\nContent-Type: application/json\r\nContent-Length: " . length($b) . "\r\n\r\n$b";
local $/; my $r = <$s>; $r =~ s/.*?\r\n\r\n//s; print $r'`, body)
}

// answer is the outcome and the text of what ask printed. How protobuf spaces its JSON
// differs from one build to another.
func answer(t *testing.T, printed string) string {
	t.Helper()
	var a struct{ Outcome, Text string }
	if err := json.Unmarshal([]byte(printed), &a); err != nil {
		t.Fatalf("%v: %s", err, printed)
	}
	return a.Outcome + ": " + a.Text
}

func TestWhoAsks(t *testing.T) {
	b := newBench(t)
	ada, kim, eve := b.somebody("Ada", "ada-1"), b.somebody("Kim", ""), b.somebody("Eve", "")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	var got command.Caller
	b.commands.Handle("look", func(_ context.Context, by command.Caller, args json.RawMessage) (space.Answer, error) {
		if string(args) != "[1]" {
			t.Errorf("the arguments are %s", args)
		}
		got = by
		return space.Answer{Text: "Seen."}, nil
	})
	b.commands.Handle("fail", func(context.Context, command.Caller, json.RawMessage) (space.Answer, error) {
		return space.Answer{Text: "not to be told"}, errors.New("broken")
	})
	b.commands.Handle("panic", func(context.Context, command.Caller, json.RawMessage) (space.Answer, error) { panic("a quiet word") })
	harbour, there := b.room(false, ada)
	old, _ := b.room(true, ada)
	others, _ := b.room(false, kim)

	type row struct {
		agent, conversation, subcommand string
		says                            string
		who, member                     uuid.UUID
	}
	check := func(rows ...row) {
		t.Helper()
		for _, r := range rows {
			got = command.Caller{}
			out := answer(t, b.Machine.Root("export HOME=~"+b.Machine.User+"\n"+ask(r.agent, r.conversation, r.subcommand)))
			if !strings.Contains(out, r.says) || got.Agent != r.who || got.Member != r.member || r.who != uuid.Nil && got.Space != b.ID {
				t.Errorf("%q in %q for %s: %s, by %+v", r.agent, r.conversation, r.subcommand, out, got)
			}
			for _, name := range []string{"Kim", "Eve"} {
				if strings.Contains(out, name) && r.agent != name {
					t.Errorf("%q is told of %s: %s", r.agent, name, out)
				}
			}
		}
	}
	const done, unknown = "OUTCOME_DONE: Seen.", ": " // what is unspecified is left out
	check(
		row{"", "", "look", done, ada.ID, ada.Member},
		row{"ada-1", "", "look", done, ada.ID, ada.Member},
		row{"ADA", "", "look", done, ada.ID, ada.Member},
		row{"@ada-1", "", "look", done, ada.ID, ada.Member},
		row{"ada-1", harbour.String(), "look", done, ada.ID, there[0]},
		row{"ada-1", old.String(), "look", done, ada.ID, ada.Member},
		row{"ada-1", others.String(), "look", "not in the conversation", uuid.Nil, uuid.Nil},
		row{"ada-1", "nowhere", "look", "not in the conversation", uuid.Nil, uuid.Nil},
		row{"Kim", "", "look", "is no agent that may use this Space", uuid.Nil, uuid.Nil},
		row{"Nobody", "", "look", "is no agent that may use this Space", uuid.Nil, uuid.Nil},
		row{ada.ID.String(), "", "look", "is no agent that may use this Space", uuid.Nil, uuid.Nil},
		row{"", "", "dance", "does not know the subcommand", uuid.Nil, uuid.Nil},
		row{"", "", "fail", unknown, uuid.Nil, uuid.Nil},
		row{"", "", "panic", unknown, uuid.Nil, uuid.Nil},
	)
	b.Give(b.ID, kim.ID, space.Authorized)
	check(
		row{"", "", "look", "more than one agent", uuid.Nil, uuid.Nil},
		row{"kim", "", "look", done, kim.ID, kim.Member},
		row{"@", "", "look", "is no agent that may use this Space", uuid.Nil, uuid.Nil},
		row{"Eve", "", "look", "is no agent that may use this Space", uuid.Nil, uuid.Nil},
	)
	// From before names had to be unique.
	b.exec("UPDATE persons SET name = 'Kim' WHERE id = $1", ada.ID)
	check(
		row{"Kim", "", "look", "more than one agent here is called", uuid.Nil, uuid.Nil},
		row{"ada-1", "", "look", done, ada.ID, ada.Member},
	)
	for _, a := range []uuid.UUID{ada.ID, kim.ID} {
		if err := b.Revoke(t.Context(), b.ID, a); err != nil {
			t.Fatal(err)
		}
	}
	check(row{"ada-1", "", "look", "has not been given to any agent", uuid.Nil, uuid.Nil})
	_ = eve
}

// TestTheEnvironmentOfACommand: what an agent runs says for whom, and where.
func TestTheEnvironmentOfACommand(t *testing.T) {
	b := newBench(t)
	ada, kim := b.somebody("Ada", "ada-1"), b.somebody("Kim van der Berg", "")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	b.Give(b.ID, kim.ID, space.Authorized)
	harbour, there := b.room(false, ada)
	const say = `sh -c 'echo "$LETTERATI_AGENT|$LETTERATI_CONVERSATION"'; command -v letterati`
	for _, r := range []struct {
		who    agents.Agent
		member uuid.UUID
		want   string
	}{
		{ada, ada.Member, "ada-1|" + ada.Conversation.String()},
		{ada, there[0], "ada-1|" + harbour.String()},
		{kim, kim.Member, "Kim van der Berg|" + kim.Conversation.String()},
	} {
		if c := b.runs(r.who, r.member, say); !strings.HasPrefix(c.Output, r.want+"\n") || !strings.HasSuffix(c.Output, "/.letterati/bin/letterati") {
			t.Errorf("the environment is %q, want %q", c.Output, r.want)
		}
	}
	p, err := b.ForUser().Start(t.Context(), b.ID, space.Command{Command: say})
	if err != nil {
		t.Fatal(err)
	}
	if p, err = b.ForUser().Wait(t.Context(), b.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if out, err := b.ForUser().Output(t.Context(), b.ID, p.ID, 0, 1000); err != nil || string(out) != "|\n" {
		t.Errorf("a coding agent's command has %q (%v)", out, err)
	}
}
