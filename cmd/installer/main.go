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

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run picks the install mode, wires the real steps, and returns the exit
// code: 2 for a bad mode, 1 for a failed install, 0 to leave.
func run(args []string, stdout, stderr io.Writer) int {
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
	m := newInstaller(realSteps(), options{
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
	return postRun(m, stdout, stderr)
}

// postRun prints the copyable facts of a finished install and honours a
// recorded setup intent, both after the terminal left the alt screen.
func postRun(m *installer, stdout, stderr io.Writer) int {
	m.cancelRun() // nothing may still be running once the screen is back
	if m.installed {
		recap(stdout, m)
	}
	if m.setup {
		binary := filepath.Join(m.prefix, install.Binary)
		if err := m.exec(binary, []string{"yorkie", "setup"}, os.Environ()); err != nil {
			fmt.Fprintln(stderr, "setup did not start: "+err.Error())
			return 1
		}
	}
	return m.ExitCode()
}

// recap prints plain-text lines a user can select and copy from the
// terminal: where the binary went, the PATH line with what to do with it,
// and any shadowing warning.
func recap(w io.Writer, m *installer) {
	fmt.Fprintf(w, "Yorkie installed at %s\n", filepath.Join(m.prefix, install.Binary))
	if m.needPath {
		fmt.Fprintf(w, "%s:\n%s\n", m.pathHint, m.pathLine)
	}
	if m.shadow != "" {
		fmt.Fprintln(w, m.shadow)
	}
}

// realSteps wires the model to the system, matching internal/install.
// The steps that run processes take their context from the model, so a
// Ctrl+C cancel reaches the children.
func realSteps() steps {
	return steps{
		detect:        install.Detect,
		findExisting:  install.FindExisting,
		build:         install.BuildFromSource,
		installBinary: install.InstallBinary,
		createDirs:    install.CreateDirs,
		migrateConfig: func(path string) error {
			_, err := config.MigrateDefault(path)
			return err
		},
		uninstall: install.Uninstall,
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		},
		lookup: exec.LookPath,
		stat:   os.Stat,
	}
}
