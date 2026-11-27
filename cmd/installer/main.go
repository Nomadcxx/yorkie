package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/install"
)

// version is stamped by -ldflags at release time.
var version = "dev"

func main() { os.Exit(run(os.Args[1:], os.Stderr)) }

// run picks the install mode, wires the real steps, and returns the exit
// code: 2 for a bad mode, 1 for a failed install, 0 to leave.
func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("installer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "directory holding a bundled yorkie binary")
	source := fs.String("source", "", "build from this checkout instead of using a bundle")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	switch {
	case *from != "" && *source != "":
		fmt.Fprintln(stderr, "specify one of --from or --source")
		return 2
	case *from == "" && *source == "":
		// A checkout gets built; a shipped binary reuses its own directory.
		if info, err := os.Stat(filepath.Join("cmd", "yorkie")); err == nil && info.IsDir() {
			*source = "."
		} else if exe, err := os.Executable(); err == nil {
			*from = filepath.Dir(exe)
		} else {
			fmt.Fprintln(stderr, "cannot tell where yorkie lives: pass --from or --source")
			return 2
		}
	}
	configDir, dataDir, cacheDir, err := config.Dirs()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	m := newInstaller(realSteps(ctx), options{
		ctx:     ctx,
		from:    *from,
		source:  *source,
		version: version,
		dirs:    dirs{config: configDir, data: dataDir, cache: cacheDir},
		noColor: os.Getenv("NO_COLOR") != "",
		seed:    time.Now().UnixNano(),
	})
	p := tea.NewProgram(m, tea.WithContext(ctx))
	if _, err := p.Run(); err != nil && ctx.Err() == nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return m.ExitCode()
}

// realSteps wires the model to the system, matching internal/install.
func realSteps(ctx context.Context) steps {
	return steps{
		detect:        install.Detect,
		findExisting:  install.FindExisting,
		build:         install.BuildFromSource,
		installBinary: install.InstallBinary,
		createDirs:    install.CreateDirs,
		uninstall:     install.Uninstall,
		run: func(name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		},
		lookup: exec.LookPath,
		stat:   os.Stat,
	}
}
