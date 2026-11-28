package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/cli"
)

// --version prints the build version on stdout and exits 0 before any
// configuration is loaded, so an unreadable --config still prints it.
func TestVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--version", "--config", "/nonexistent/yorkie.toml"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr = %q)", code, stderr.String())
	}
	if got := stdout.String(); got != "yorkie dev\n" {
		t.Errorf("stdout = %q, want %q", got, "yorkie dev\n")
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}

// Flag handling keeps its exit codes: an unknown flag and an --config next to
// an --env-file exit 2, migrate-env without --env-file exits 2, and --help
// reports its usage on stderr and exits 0.
func TestFlagExitCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--nope"}, &stdout, &stderr); code != 2 {
		t.Errorf("unknown flag exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "flag provided but not defined") {
		t.Errorf("unknown flag stderr = %q, want the flag error", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--config", "a.toml", "--env-file", "b.env"}, &stdout, &stderr); code != 2 {
		t.Errorf("--config with --env-file exit code = %d, want 2", code)
	}
	if got := strings.TrimSpace(stderr.String()); got != "specify one of --config or --env-file" {
		t.Errorf("--config with --env-file stderr = %q", got)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"migrate-env"}, &stdout, &stderr); code != 2 {
		t.Errorf("migrate-env exit code = %d, want 2", code)
	}
	if got := strings.TrimSpace(stderr.String()); got != "migrate-env requires --env-file PATH and no --config" {
		t.Errorf("migrate-env stderr = %q", got)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Errorf("--help exit code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "-config") {
		t.Errorf("--help stderr = %q, want the usage", stderr.String())
	}
}

// A CLI subcommand on a machine with no configuration says how to start
// instead of opening the store and services a first run has not set up yet.
func TestCLIWithoutConfigSaysRunSetup(t *testing.T) {
	for _, dir := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "HOME"} {
		t.Setenv(dir, t.TempDir())
	}
	for _, args := range [][]string{
		{"search", "dune"},
		{"latest", "history"},
		{"details", "abooklink:1"},
		{"download", "--yes", "abooklink:1"},
		{"release", "--yes", "abooklink:1"},
		{"queue"},
		{"pause", "qbittorrent:1"},
		{"resume", "qbittorrent:1"},
		{"doctor"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 1 {
			t.Errorf("%v exit code = %d, want 1 (stderr = %q)", args, code, stderr.String())
		}
		if got := strings.TrimSpace(stderr.String()); got != "No configuration yet: run yorkie setup" {
			t.Errorf("%v stderr = %q, want the setup message", args, got)
		}
		if stdout.Len() != 0 {
			t.Errorf("%v stdout = %q, want empty", args, stdout.String())
		}
	}
	// migrate-env is exempt: it runs before the configuration is loaded.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"migrate-env"}, &stdout, &stderr); code != 2 {
		t.Errorf("migrate-env exit code = %d, want 2", code)
	}
	if strings.Contains(stderr.String(), "No configuration yet") {
		t.Errorf("migrate-env stderr = %q, want its own flag error", stderr.String())
	}
}

// The usage lists setup, which main handles before the CLI dispatch: cli.Run
// never sees it, so an unknown command there still prints the usage.
func TestSetupIsACommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := cli.Run(context.Background(), []string{"setup"}, cli.Services{}, &stdout, &stderr); code != 2 {
		t.Errorf("cli.Run exit code = %d, want 2 (setup runs in main)", code)
	}
	usage := stderr.String()
	if !strings.Contains(usage, "setup") {
		t.Errorf("usage does not list setup:\n%s", usage)
	}
	if !strings.Contains(usage, "edit the configuration in a guided screen") {
		t.Errorf("usage setup description missing:\n%s", usage)
	}
}
