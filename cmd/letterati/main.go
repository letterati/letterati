// Command letterati is the Letterati core.
//
//	letterati serve     run the core and its Web UI
//	letterati version   print the version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // the image has no zone data of its own

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/config"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/server"
	"github.com/letterati/letterati/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: letterati <command> [flags]

commands:
  serve     run the core and its Web UI
  version   print the version

Run "letterati serve -h" for its flags.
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
	case "serve":
		err := serve(ctx, args[1:], stderr)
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

func serve(ctx context.Context, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("letterati serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	f := config.Bind(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	cfg, err := f.Load()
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
	if err := db.Migrate(ctx, pool, log); err != nil {
		return err
	}
	if _, err := dbq.New(pool).EnsureInstallation(ctx, started); err != nil {
		return fmt.Errorf("read the installation: %w", err)
	}
	if !web.Built() {
		log.Warn("this binary has no Web UI; build it with `mise run build`, or use the container image")
	}
	api := rpcapi.Handler(rpcapi.Options{Clock: clk, Version: version, StartedAt: started})
	return server.Run(ctx, cfg.Server.Listen, server.Handler(api, rpcapi.Prefix, web.Assets(), pool.Ping), log)
}
