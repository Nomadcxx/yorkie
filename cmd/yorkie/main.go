package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/cli"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/cover"
	"github.com/Nomadcxx/yorkie/internal/tui"
)

// version is the release tag stamped at build time with -ldflags; source
// builds report dev.
var version = "dev"

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run parses the flags, loads the configuration and starts the CLI or the
// TUI, reporting on the given writers and returning the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("yorkie", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "read this TOML configuration file")
	envPath := fs.String("env-file", "", "read this .env configuration file, without changing it")
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	args = fs.Args()

	if *showVersion {
		fmt.Fprintf(stdout, "yorkie %s\n", version)
		return 0
	}

	if len(args) == 1 && args[0] == "migrate-env" {
		if *envPath == "" || *configPath != "" {
			fmt.Fprintln(stderr, "migrate-env requires --env-file PATH and no --config")
			return 2
		}
		target, err := config.DefaultPath()
		if err == nil {
			_, err = config.Migrate(*envPath, target)
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	if *configPath != "" && *envPath != "" {
		fmt.Fprintln(stderr, "specify one of --config or --env-file")
		return 2
	}
	var cfg *config.Config
	var err error
	if *envPath != "" {
		cfg, err = config.LoadEnv(*envPath)
	} else {
		cfg, err = config.Load(*configPath)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	noColor := os.Getenv("NO_COLOR") != ""

	if len(args) == 1 && args[0] == "setup" {
		// Setup edits the configuration alone. A fresh machine has no
		// database and no sources yet, so nothing else is built.
		svc := tui.Services{Probe: probe, Save: saveSettings(*envPath != ""), Import: importServices}
		done, err := tea.NewProgram(tui.NewSetup(cfg, noColor, svc), tea.WithContext(ctx)).Run()
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if coder, ok := done.(interface{ ExitCode() int }); ok {
			return coder.ExitCode()
		}
		return 0
	}
	if len(args) > 0 && !cfg.Exists {
		// A command without a saved configuration can only fail; the TUI
		// may still start, since it opens on the setup screen.
		fmt.Fprintln(stderr, "No configuration yet: run yorkie setup")
		return 1
	}

	svc, err := services(ctx, cfg)
	if svc.DB != nil {
		defer svc.DB.Close()
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(args) > 0 {
		return cli.Run(ctx, args, svc, stdout, stderr)
	}
	// Placeholders carry the image id in their colour, so NO_COLOR disables covers.
	kitty := !noColor && cover.Detect(cfg.CoverProtocol, os.Getenv)
	tuiSvc := tui.Services{
		Catalog: svc.Catalog, Dispatcher: svc.Dispatcher, Queue: svc.Queue, Controls: svc.Controls,
		Covers:  cover.NewCache(cfg.CoverCache),
		Kitty:   kitty,
		Open:    tui.OpenURL,
		Sources: sourceInfos(cfg),
		Probe:   probe,
		Save:    saveSettings(*envPath != ""),
		Import:  importServices,
	}
	tuiSvc.Rebuild = rebuildOn(svc.DB, tuiSvc)
	app := tui.NewApp(cfg, noColor).WithServices(ctx, tuiSvc)
	_, err = tea.NewProgram(app, tea.WithContext(ctx)).Run()
	if kitty {
		// Free the cover on every exit path, signals included.
		fmt.Fprint(stdout, cover.Delete(tui.CoverID))
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
