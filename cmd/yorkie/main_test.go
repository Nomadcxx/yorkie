package main

import (
	"bytes"
	"strings"
	"testing"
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
