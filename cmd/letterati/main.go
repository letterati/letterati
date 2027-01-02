// Command letterati is the Letterati core.
//
//	letterati serve        run the core and its Web UI
//	letterati keeper       make containers for the core, on this machine's Docker
//	letterati login-code   print a one-time code for the Web UI
//	letterati version      print the version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // the image has no zone data of its own

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/calls"
	"github.com/letterati/letterati/internal/catalog"
	"github.com/letterati/letterati/internal/chatgpt"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/config"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/forward"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark"
	"github.com/letterati/letterati/internal/im/telegram"
	"github.com/letterati/letterati/internal/jobs"
	"github.com/letterati/letterati/internal/keeper"
	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/push"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/server"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemonbin"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/speech"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/titles"
	"github.com/letterati/letterati/internal/vault"
	"github.com/letterati/letterati/internal/voices"
	"github.com/letterati/letterati/internal/wake"
	"github.com/letterati/letterati/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: letterati <command> [flags]

commands:
  serve        run the core and its Web UI
  keeper       make containers for the core, on this machine's Docker
  login-code   print a one-time code for the Web UI
  version      print the version

Run "letterati serve -h" for the flags; the others take the same.
`

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve", "keeper", "login-code":
		var err error
		switch args[0] {
		case "serve":
			err = serve(ctx, args[1:], stderr)
		case "keeper":
			err = keep(ctx, args[1:], stderr)
		default:
			err = loginCode(ctx, args[1:], stdout, stderr)
		}
		if err == nil || errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "letterati: %v\n", err)
		return 1
	case "version":
		fmt.Fprintln(stdout, version)
		return 0
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "letterati: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

// load reads the configuration a command was given.
func load(command string, args []string, stderr io.Writer) (config.Config, error) {
	f, err := flags(command, args, stderr)
	if err != nil {
		return config.Config{}, err
	}
	return f.Load()
}

func flags(command string, args []string, stderr io.Writer) (*config.Flags, error) {
	fs := flag.NewFlagSet("letterati "+command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	f := config.Bind(fs)
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return f, nil
}

// keep runs the one process that has Docker. The core asks it for containers,
// and never gets to Docker itself.
func keep(ctx context.Context, args []string, stderr io.Writer) error {
	f, err := flags("keeper", args, stderr)
	if err != nil {
		return err
	}
	cfg, err := f.LoadMachines()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Info("starting the keeper", "version", version, "name", cfg.Name, "image", cfg.Image)
	return keeper.New(keeper.Options{Docker: cfg.Docker, Name: cfg.Name, Image: cfg.Image, Memory: cfg.MemoryGB << 30, Log: log}).Serve(ctx, cfg.Keeper)
}

func serve(ctx context.Context, args []string, stderr io.Writer) error {
	cfg, err := load("serve", args, stderr)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	clk := clock.Real{}
	started := clk.Now()
	log.Info("starting letterati", "version", version)
	pool, err := db.Open(ctx, cfg.Database.URL)
	if err != nil {
		return err
	}
	defer pool.Close()
	migration, err := db.Migrate(ctx, pool, log)
	if err != nil {
		return err
	}
	inst, err := dbq.New(pool).EnsureInstallation(ctx, started)
	if err != nil {
		return fmt.Errorf("read the installation: %w", err)
	}
	if err := calls.Interrupt(ctx, pool); err != nil {
		return err
	}
	secrets, err := vault.Open(cfg.Secrets.KeyFile, log)
	if err != nil {
		return err
	}
	owner := auth.New(pool, clk, log)
	if inst.ClaimedAt == nil {
		code, err := owner.IssueCode(ctx, 0)
		if err != nil {
			return err
		}
		if code != "" {
			log.Info("nobody has logged in yet: enter this code in the Web UI; it works once", "login_code", code)
		}
	}
	if !web.Built() {
		log.Warn("this binary has no Web UI; build it with `mise run build`, or use the container image")
	}
	if !daemonbin.Built() {
		log.Warn("this binary carries no Space daemon, so no Space connects; build it with `mise run build`, or use the container image")
	}
	attached, err := files.New(files.Options{Pool: pool, Clock: clk, Log: log, URL: cfg.Storage.URL, Max: cfg.Storage.MaxFileMB << 20})
	if err != nil {
		return err
	}
	_, port, _ := net.SplitHostPort(cfg.Server.Listen) // config has checked it
	portNumber, _ := strconv.Atoi(port)
	providers, ring := models.New(pool, secrets, clk, log), &bell.Bell{}
	known := catalog.New(catalog.Options{Pool: pool, Clock: clk, Log: log, URL: cfg.Models.Catalog})
	providers.Known = known.Efforts
	troubles := notices.New(pool, clk, log, ring)
	var containers *keeper.Client
	if cfg.Machines.Keeper != "" {
		containers = keeper.NewClient(cfg.Machines.Keeper)
	}
	spaces := space.New(space.Options{Pool: pool, Vault: secrets, Clock: clk, Log: log, Bell: ring, Notices: troubles, Daemon: daemonbin.Binary, Keeper: containers, Kibotos: cfg.Kibotos.API})
	links, err := forward.New(forward.Options{Pool: pool, Clock: clk, Log: log, Bell: ring, Spaces: spaces, URL: cfg.Server.ForwardURL, PublicURL: cfg.Server.PublicURL})
	if err != nil {
		return err
	}
	people := agents.New(pool, clk, ring)
	people.Machines = spaces
	tools := spacetools.New(spacetools.Options{Pool: pool, Clock: clk, Log: log, Bell: ring, Spaces: spaces, Files: attached})
	ways := skills.New(skills.Options{Pool: pool, Clock: clk, Log: log, Files: attached, Machine: func(agent uuid.UUID) skills.Machine { return spaces.As(agent).Quietly() }})
	chats := rooms.New(pool, clk, ring)
	chats.Title = titles.Queue
	chores := jobs.New(jobs.Options{Pool: pool, Clock: clk, Log: log, Bell: ring, Model: llm.NewClient(providers.Access, log), Line: providers.Line, Outages: providers.Outages, Kinds: []jobs.Kind{titles.Kind}})
	streaming := live.New(clk)
	coding := codingagent.New(codingagent.Options{
		Pool: pool, Clock: clk, Log: log, Bell: ring, Spaces: spaces, Rooms: chats, Files: attached, Live: streaming,
		Drivers: map[string]driver.Driver{"codex": driver.Codex(), "claude": driver.Claude(), "antigravity": driver.Antigravity(), "pi": driver.Pi()},
	})
	commands := command.New(command.Options{Pool: pool, Clock: clk, Bell: ring, Spaces: spaces})
	commands.Handle("forward", command.Forward(links))
	commands.Handle("process", command.Process(tools))
	commands.Handle("room", command.Room(command.Rooms{Pool: pool, Clock: clk, Bell: ring, Host: coding}))
	commands.Handle("coding-agent", command.CodingAgent(command.CodingAgents{Host: coding}))
	bots, larks := telegram.New(cfg.Telegram.API), lark.New(cfg.Lark.API, clk)
	pages := presence.New(presence.Options{Pool: pool, Clock: clk, Log: log, Bell: ring, InUse: time.Duration(inst.AwayMinutes) * time.Minute})
	at, _ := auth.PlaceAt(cfg.Server.PublicURL)
	alerts, err := push.New(ctx, push.Options{Pool: pool, Vault: secrets, Clock: clk, Log: log, Bell: ring, Presence: pages, Origin: at.Origin})
	if err != nil {
		return err
	}
	ears := speech.New(speech.Options{Pool: pool, Clock: clk, Log: log, Access: providers.Access, Models: providers.Transcribers, Dir: filepath.Dir(cfg.Secrets.KeyFile)})
	speak := voices.New(voices.Options{Pool: pool, Clock: clk, Log: log, Models: providers, Files: attached})
	messaging := im.New(im.Options{Pool: pool, Vault: secrets, Clock: clk, Log: log, Bell: ring, Files: attached, Speech: ears, Presence: pages, Notices: troubles, PublicURL: cfg.Server.PublicURL, Adapters: map[string]im.Adapter{telegram.Platform: bots, lark.Platform: larks}})
	commands.Handle("self", command.Self(command.Selves{Pool: pool, Agents: people, Spaces: spaces, Files: attached, IM: messaging}))
	commands.Handle("sticker", command.Sticker(command.Stickers{Pool: pool, Library: &stickers.Library{Clock: clk}, Files: attached, Spaces: spaces}))
	commands.Handle("draw", command.Draw(command.Drawings{
		Pool: pool, Clock: clk, Log: log, Files: attached, Spaces: spaces, Client: llm.NewClient(providers.Access, log), Models: providers.Painters, Dir: filepath.Dir(cfg.Secrets.KeyFile),
	}))
	scans := lark.NewScans(larks, messaging, log)
	runner := wake.New(wake.Options{
		Pool: pool, Clock: clk, Log: log, Bell: ring, Agents: people, Model: llm.NewClient(providers.Access, log),
		Line: providers.Line, Models: providers, Outages: providers.Outages, Searchers: providers.Searchers, Painters: providers.Painters, Voices: speak,
		Spaces: tools, Skills: ways, Coding: coding, IM: messaging, Push: alerts, Presence: pages, Notices: troubles, Files: attached, Sees: providers.Sees, Address: cfg.Server.PublicURL,
	})
	var awake sync.WaitGroup
	defer func() {
		stop() // the server may have failed on its own
		awake.Wait()
	}()
	awake.Go(func() { known.Run(ctx) })
	awake.Go(func() { runner.Run(ctx) })
	awake.Go(func() { chores.Run(ctx) })
	awake.Go(func() { spaces.Run(ctx) })
	awake.Go(func() { tools.Run(ctx) })
	awake.Go(func() { coding.Run(ctx) })
	awake.Go(func() { attached.Run(ctx) })
	awake.Go(func() { messaging.Run(ctx) })
	awake.Go(func() { scans.Run(ctx) })
	awake.Go(func() { pages.Run(ctx) })
	awake.Go(func() { alerts.Run(ctx) })
	awake.Go(func() { links.Run(ctx) })
	o := rpcapi.Options{
		Auth: owner, Models: providers, Agents: people, Rooms: chats, Coding: coding, Runner: runner, Spaces: spaces, Forwards: links, IM: messaging, Speech: ears, Voices: speak, Files: attached, Skills: ways, Telegram: bots, Lark: scans, Presence: pages, Push: alerts, Notices: troubles, Bell: ring, Live: streaming, Pool: pool, Clock: clk, Log: log,
		CookieName: "letterati_" + inst.InstallID.String()[:8], PublicURL: cfg.Server.PublicURL, Port: portNumber,
		Version: version, Migration: migration, StartedAt: started,
	}
	return server.Run(ctx, cfg.Server.Listen, links.Wrap(server.Handler(map[string]http.Handler{
		rpcapi.Prefix + "/":           rpcapi.Handler(o),
		rpcapi.FilesPath:              rpcapi.Files(o),
		"GET " + chatgpt.CallbackPath: rpcapi.ChatGPTCallback(o),
	}, web.Assets(), pool.Ping)), log)
}

// loginCode runs beside a live core. Whoever can run it can read the whole
// database, so it asks for nothing.
func loginCode(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, err := load("login-code", args, stderr)
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.Database.URL)
	if err != nil {
		return err
	}
	defer pool.Close()
	clk := clock.Real{}
	owner := auth.New(pool, clk, slog.New(slog.DiscardHandler))
	missing := func(err error) bool {
		e, ok := errors.AsType[*pgconn.PgError](err)
		return ok && e.Code == "42P01" // undefined_table
	}
	code, err := owner.IssueCode(ctx, auth.CodeTTL)
	// Asked right after the first start, the core is at it still.
	for range 20 {
		if !missing(err) {
			break
		}
		if err := clock.Sleep(ctx, clk, 500*time.Millisecond); err != nil {
			return err
		}
		code, err = owner.IssueCode(ctx, auth.CodeTTL)
	}
	if missing(err) {
		return errors.New("this database is not set up yet: is Letterati running?")
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, code)
	fmt.Fprintf(stderr, "It works once, for %d minutes.\n", int(auth.CodeTTL.Minutes()))
	return nil
}
