package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/letterati/letterati/internal/prompt/help"
	mcpv1 "github.com/letterati/letterati/rpc/letterati/space/mcp/v1"
	"github.com/letterati/letterati/rpc/letterati/space/mcp/v1/mcpv1connect"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// Command is what agents and their programs call in a Space, to have the core do
// what it alone can. It is this very binary under another name, in the directory of
// ours. The commands an agent runs find it before any other program that is called
// so on that machine, such as the core's own; nobody else's PATH is touched.
const Command = "letterati"

// How the command ends, for programs to go by.
const (
	exitDone    = 0
	exitNotDone = 1
	// exitUnknown means that nobody can say whether it was done.
	exitUnknown = 2
)

// The variables that tell a command of an agent's, and whatever that starts, for
// whom it runs. They tell the agents on one machine apart, and do not shut them off
// from each other: all of them are the same user there, and any can say that it is
// another. The core sees to it that nobody is spoken for who may not use the Space.
const (
	callerVariables      = "LETTERATI_"
	agentVariable        = callerVariables + "AGENT"
	conversationVariable = callerVariables + "CONVERSATION"
)

// caller is for whom a command runs: spacev1.Caller, as it is kept in the files.
type caller struct {
	Agent        string `json:"agent"`
	Conversation string `json:"conversation"`
}

func callerOf(c *spacev1.Caller) *caller {
	if c == nil {
		return nil
	}
	return &caller{Agent: c.GetAgent(), Conversation: c.GetConversation()}
}

// apply returns what a shell is given to run a command for the caller, which may be
// nil, and what is added to its environment. dir is where the command is kept.
func (c *caller) apply(dir processDir, command string) (script string, env []string) {
	if c == nil {
		return command, nil
	}
	// A login shell sets PATH anew, so it is put right only after that.
	bin := layout{root: filepath.Dir(filepath.Dir(string(dir)))}.bin()
	return "export PATH=" + quote(bin) + `:"$PATH"; ` + command,
		[]string{agentVariable + "=" + c.Agent, conversationVariable + "=" + c.Conversation}
}

// quote makes one word of a text for a shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// subcommands are what the command can do, by name, in the order the help has them.
// Each has a line there and a text of its own, help_<name>, in internal/prompt/help.
// One that asks the core (cli.ask) has somebody there who answers to the same name
// (internal/command).
var subcommands = []subcommand{
	{"coding-agent", (*cli).codingAgent},
	{"draw", (*cli).draw},
	{"event", (*cli).event},
	{"forward", (*cli).forward},
	{"process", (*cli).process},
	{"room", (*cli).room},
	{"self", (*cli).self},
	{"skill", (*cli).skill},
	{"sticker", (*cli).sticker},
}

type subcommand struct {
	name string
	// run does it and returns how the command ends.
	run func(c *cli, args []string) int
}

// cli is one run of the command.
type cli struct {
	in       io.Reader
	out, err io.Writer
	l        layout
	// caller is who the command is called for, as far as it knows.
	caller
	// started are the agent and the conversation that the environment names.
	started caller
	// name is the subcommand's.
	name string
}

func command(args []string, in io.Reader, out, errs io.Writer) int {
	c := &cli{in: in, out: out, err: errs, l: ownLayout()}
	c.started = caller{Agent: os.Getenv(agentVariable), Conversation: os.Getenv(conversationVariable)}
	c.caller = c.started
	args, ok := c.flags(c.set(), args)
	if !ok {
		return exitNotDone
	}
	if len(args) == 0 || isHelp(args[:1]) {
		c.print(c.out, c.say("help"))
		if len(args) == 0 {
			return exitNotDone
		}
		return exitDone
	}
	for _, s := range subcommands {
		if s.name != args[0] {
			continue
		}
		c.name = s.name
		if isHelp(args[1:]) {
			c.print(c.out, c.say("help_"+s.name))
			return exitDone
		}
		return s.run(c, args[1:])
	}
	return c.refuse("no_command", args[0])
}

// isHelp says that somebody wants to read how it is used, and nothing else. The flag may
// come after other words, as in `letterati room place --help`, which must do nothing.
func isHelp(args []string) bool {
	if len(args) == 0 || slices.Contains(args, "--") {
		return false
	}
	switch args[len(args)-1] {
	case "-h", "-help", "--help":
		return true
	case "help":
		return len(args) == 1
	}
	return false
}

// ownLayout is where this binary is installed: a program such as cron may run it
// without a home directory, or as another user.
func ownLayout() layout {
	if me, err := os.Executable(); err == nil && filepath.Base(filepath.Dir(me)) == "bin" {
		root := filepath.Dir(filepath.Dir(me))
		return layout{home: filepath.Dir(root), root: root}
	}
	l, _ := newLayout()
	return l
}

// set begins the flags of a subcommand, with the one that all of them have.
func (c *cli) set() *flag.FlagSet {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Func("agent", "", func(who string) error {
		c.caller = caller{Agent: strings.TrimSpace(who)}
		// The conversation is that of the one that started this, and nobody else's.
		if strings.EqualFold(bare(c.Agent), bare(c.started.Agent)) {
			c.Conversation = c.started.Conversation
		}
		return nil
	})
	return fs
}

// bare is a handle or a name without the @ that may stand in front of either.
func bare(agent string) string { return strings.TrimPrefix(strings.TrimSpace(agent), "@") }

// flags reads the flags in front of anything else and returns the rest. When it
// cannot, it has said why.
func (c *cli) flags(fs *flag.FlagSet, args []string) ([]string, bool) {
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return []string{"help"}, true
	}
	if err != nil {
		c.refuse("bad_flags", err.Error())
		return nil, false
	}
	return fs.Args(), true
}

// words reads flags that may stand anywhere and returns what is between them: whoever
// has a path at hand adds a flag after it. After -- there are only words. When it
// cannot, it has said why.
func (c *cli) words(fs *flag.FlagSet, args []string) (words []string, ok bool) {
	for len(args) > 0 {
		all := args
		if args, ok = c.flags(fs, all); !ok {
			return nil, false
		}
		if read := len(all) - len(args); read > 0 && all[read-1] == "--" {
			return append(words, args...), true
		}
		if len(args) > 0 {
			words, args = append(words, args[0]), args[1:]
		}
	}
	return words, true
}

// about is what a text may speak of.
type about struct {
	// Path is the whole path of the command.
	Path string
	// Agent is what the caller goes by; empty when nobody said.
	Agent string
	// Name is the subcommand, or what stands in place of one, and Detail what
	// somebody else said about it.
	Name, Detail string
	// MaxEvent is how much text an event has at most, in KiB, and MaxWaiting how many
	// may wait.
	MaxEvent, MaxWaiting int
	// MaxDrawPrompt is how long the description of a picture may be, in KiB, and
	// MaxReferences how many pictures may go with it.
	MaxDrawPrompt, MaxReferences int
	// MaxSkillName and the others are the limits of a Skill, its size in MB.
	MaxSkillName, MaxSkillDescription, MaxSkillMB, MaxSkillEntries int
	// File is one that `letterati sticker` made, or could not make something of.
	File help.File
}

func (c *cli) say(name string) string { return c.sayOf(name, "") }

func (c *cli) sayOf(name, detail string) string { return c.sayOfFile(name, detail, help.File{}) }

func (c *cli) sayOfFile(name, detail string, f help.File) string {
	return help.Say(name, about{
		Path: c.l.command(), Agent: c.Agent, Name: c.name, Detail: detail, MaxEvent: MaxEvent >> 10, MaxWaiting: MaxWaiting, File: f,
		MaxDrawPrompt: MaxDrawPrompt >> 10, MaxReferences: MaxReferences,
		MaxSkillName: MaxSkillName, MaxSkillDescription: MaxSkillDescription, MaxSkillMB: MaxSkillBytes >> 20, MaxSkillEntries: MaxSkillEntries,
	})
}

func (c *cli) print(to io.Writer, text string) { fmt.Fprintln(to, strings.TrimRight(text, "\n")) }

// refuse says why nothing was done, with one of the texts.
func (c *cli) refuse(name, detail string) int {
	c.print(c.err, Command+": "+c.sayOf(name, detail))
	return exitNotDone
}

// AskWait is how long the core has to answer a subcommand, all in all. For a sheet of
// stickers it may have to bring a whole library over, on whatever line there is. A picture
// may take a model three minutes, with files to be brought over before and after it.
func AskWait(subcommand string) time.Duration {
	if subcommand == "sticker" || subcommand == "draw" {
		return 5 * time.Minute
	}
	return 30 * time.Second
}

// ask has the core do what this subcommand is for, as arguments say, which become
// JSON. It prints what the core answers and returns how the command ends. Nothing is
// kept for a core that is away, and nothing is done twice.
func (c *cli) ask(arguments any) int {
	_, code := c.askFor(arguments)
	return code
}

// askFor does the same, and returns the files that the core wrote, if it is done.
func (c *cli) askFor(arguments any) (paths []string, code int) {
	raw, err := json.Marshal(arguments)
	if err != nil {
		return nil, c.refuse("not_asked", err.Error())
	}
	if len(raw) > MaxArguments {
		return nil, c.refuse("too_much", "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), AskWait(c.name))
	defer cancel()
	client := callService(c.l.socket())
	unheard := time.Now().Add(askUnheard)
	for {
		until, _ := ctx.Deadline()
		res, err := client.Ask(ctx, connect.NewRequest(&mcpv1.AskRequest{
			Id: uuid.NewString(), Command: c.name, Arguments: raw, Agent: c.Agent, Conversation: c.Conversation,
			Wait: durationpb.New(max(time.Until(until)-spare, time.Millisecond)),
		}))
		if err == nil {
			switch text := res.Msg.GetText(); res.Msg.GetOutcome() {
			case mcpv1.AskResponse_OUTCOME_DONE:
				if text != "" {
					c.print(c.out, text)
				}
				return res.Msg.GetPaths(), exitDone
			case mcpv1.AskResponse_OUTCOME_NOT_DONE:
				c.print(c.err, Command+": "+text)
				return nil, exitNotDone
			}
			c.refuse("unknown", "")
			return nil, exitUnknown
		}
		if errors.Is(err, errAway) {
			// The daemon is being replaced, or the core starts it again.
			if time.Now().Before(unheard) {
				time.Sleep(tryAgain)
				continue
			}
			return nil, c.refuse("away", "")
		}
		if connect.IsWireError(err) {
			switch connect.CodeOf(err) {
			case connect.CodeUnavailable:
				return nil, c.refuse("away", "")
			case connect.CodeResourceExhausted, connect.CodeInvalidArgument, connect.CodeUnimplemented:
				return nil, c.refuse("not_asked", err.Error())
			}
		}
		c.refuse("unknown", "")
		return nil, exitUnknown
	}
}

// callService speaks to the daemon for a program that a command started.
func callService(socket string) mcpv1connect.CallServiceClient {
	return mcpv1connect.NewCallServiceClient(&http.Client{Transport: &http.Transport{
		// A connection for each call: one from before may lead to a daemon that
		// is gone, and then nobody knows whether it had the call.
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", errAway, err)
			}
			return c, nil
		},
	}}, "http://space")
}
