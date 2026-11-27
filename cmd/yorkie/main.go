package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/cli"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/cover"
	"github.com/Nomadcxx/yorkie/internal/tui"
)

func main() { os.Exit(run()) }

func run() int {
	configPath := flag.String("config", "", "read this TOML configuration file")
	envPath := flag.String("env-file", "", "read this .env configuration file, without changing it")
	flag.Parse()
	args := flag.Args()

	if len(args) == 1 && args[0] == "migrate-env" {
		if *envPath == "" || *configPath != "" {
			fmt.Fprintln(os.Stderr, "migrate-env requires --env-file PATH and no --config")
			return 2
		}
		target, err := config.DefaultPath()
		if err == nil {
			_, err = config.Migrate(*envPath, target)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}

	if *configPath != "" && *envPath != "" {
		fmt.Fprintln(os.Stderr, "specify one of --config or --env-file")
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
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	svc, err := services(ctx, cfg)
	if svc.DB != nil {
		defer svc.DB.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(args) > 0 {
		return cli.Run(ctx, args, svc, os.Stdout, os.Stderr)
	}
	noColor := os.Getenv("NO_COLOR") != ""
	// Placeholders carry the image id in their colour, so NO_COLOR disables covers.
	kitty := !noColor && cover.Detect(cfg.CoverProtocol, os.Getenv)
	app := tui.NewApp(cfg, noColor).WithServices(ctx, tui.Services{
		Catalog: svc.Catalog, Dispatcher: svc.Dispatcher, Queue: svc.Queue, Controls: svc.Controls,
		Covers:  cover.NewCache(cfg.CoverCache),
		Kitty:   kitty,
		Open:    tui.OpenURL,
		Sources: sourceInfos(cfg),
	})
	_, err = tea.NewProgram(app, tea.WithContext(ctx)).Run()
	if kitty {
		// Free the cover on every exit path, signals included.
		fmt.Print(cover.Delete(tui.CoverID))
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
