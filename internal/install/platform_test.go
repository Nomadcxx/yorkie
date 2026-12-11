package install

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// native turns a slash path, or a colon-separated PATH of them, into this
// system's form, so one table runs on Unix and Windows.
func native(paths string) string {
	parts := strings.Split(paths, ":")
	for i, part := range parts {
		parts[i] = filepath.FromSlash(part)
	}
	return strings.Join(parts, string(filepath.ListSeparator))
}

func TestDetect(t *testing.T) {
	env := map[string]string{"SHELL": "/usr/bin/fish", "HOME": "/h"}
	p := Detect(func(key string) string { return env[key] }, "linux", "amd64")
	if p.OS != "linux" || p.Arch != "amd64" {
		t.Errorf("Detect = %+v, want linux/amd64", p)
	}
	if p.Shell != "fish" {
		t.Errorf("Shell = %q, want fish", p.Shell)
	}
	if p.Home != "/h" {
		t.Errorf("Home = %q, want the passed-through HOME", p.Home)
	}
	for _, tt := range []struct{ shell, want string }{
		{"/bin/bash", "bash"},
		{"/usr/zsh", "zsh"},
		{"bash", "bash"},
		{"/bin/sh", "sh"},
		{"/usr/local/bin/csh", "sh"},
		{"", "sh"},
	} {
		env["SHELL"] = tt.shell
		if got := Detect(func(key string) string { return env[key] }, "darwin", "arm64").Shell; got != tt.want {
			t.Errorf("SHELL=%q gives Shell %q, want %q", tt.shell, got, tt.want)
		}
	}
}

func TestDetectWindows(t *testing.T) {
	env := map[string]string{"SHELL": "/usr/bin/zsh", "HOME": `C:\msys\home`, "USERPROFILE": `C:\Users\reader`}
	p := Detect(func(key string) string { return env[key] }, "windows", "amd64")
	if p.Shell != "powershell" || p.Home != `C:\Users\reader` {
		t.Errorf("Detect on Windows = %+v, want PowerShell and the USERPROFILE home", p)
	}
}

func TestDefaultPrefix(t *testing.T) {
	if got, want := DefaultPrefix(Platform{Home: native("/h")}), native("/h/.local/bin"); got != want {
		t.Errorf("DefaultPrefix = %q, want %q", got, want)
	}
}

func TestOnPath(t *testing.T) {
	tests := []struct {
		dir, pathEnv string
		want         bool
	}{
		{"/h/.local/bin", "/usr/bin:/h/.local/bin:/usr/local/bin", true},
		{"/h/.local/bin/", "/usr/bin:/h/.local/bin", true},        // trailing slash on either side
		{"/h/.local/bin", "/usr/bin:/h/.local/bin/", true},        //
		{"/h/.local/bin", "/a:/h/.local/bin:/h/.local/bin", true}, // duplicates
		{"/h/.local/bin", "/usr/bin:/usr/local/bin", false},
		{"/h/bin", "", false},
		{"", "/a::", false}, // an empty PATH entry is the cwd, not a match
	}
	for _, tt := range tests {
		if got := OnPath(native(tt.dir), native(tt.pathEnv)); got != tt.want {
			t.Errorf("OnPath(%q, %q) = %t, want %t", tt.dir, tt.pathEnv, got, tt.want)
		}
	}
}

func TestPathLine(t *testing.T) {
	const dir = "/h/.local/bin"
	tests := []struct{ shell, hint, line string }{
		{"bash", "Add this to ~/.bashrc", `export PATH="/h/.local/bin:$PATH"`},
		{"zsh", "Add this to ~/.zshrc", `export PATH="/h/.local/bin:$PATH"`},
		{"fish", "Add this to ~/.config/fish/config.fish", "fish_add_path /h/.local/bin"},
		{"sh", "Add this to ~/.profile", `export PATH="/h/.local/bin:$PATH"`},
	}
	for _, tt := range tests {
		hint, line := PathLine(tt.shell, dir)
		if hint != tt.hint || line != tt.line {
			t.Errorf("PathLine(%q) = %q, %q; want %q, %q", tt.shell, hint, line, tt.hint, tt.line)
		}
	}
	// PowerShell appends to the user PATH, with a quote in the folder doubled
	// so the command stays one single-quoted string.
	hint, line := PathLine("powershell", `C:\Users\O'Neil\.local\bin`)
	want := `[Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';' + 'C:\Users\O''Neil\.local\bin', 'User')`
	if hint != "Run this in PowerShell, then open a new terminal" || line != want {
		t.Errorf("PathLine(powershell) = %q, %q; want the PowerShell hint and %q", hint, line, want)
	}
}

func TestFindExisting(t *testing.T) {
	lookPath := func(name string) (string, error) {
		if name == "yorkie" {
			return "/usr/bin/yorkie", nil
		}
		return "", errors.New("not found")
	}
	found, ok := FindExisting(lookPath, func(path string, args ...string) ([]byte, error) {
		if path != "/usr/bin/yorkie" || len(args) != 1 || args[0] != "--version" {
			t.Errorf("ran %s %v, want /usr/bin/yorkie --version", path, args)
		}
		return []byte("yorkie 1.2.3\n"), nil // what yorkie --version prints
	})
	if !ok || found.Path != "/usr/bin/yorkie" || found.Version != "1.2.3" {
		t.Fatalf("FindExisting = %+v, %t; want /usr/bin/yorkie at 1.2.3", found, ok)
	}

	// A version that cannot be read leaves the path with an empty version.
	found, ok = FindExisting(lookPath, func(string, ...string) ([]byte, error) {
		return nil, errors.New("exit status 1")
	})
	if !ok || found.Path != "/usr/bin/yorkie" || found.Version != "" {
		t.Fatalf("FindExisting = %+v, %t; want the path with an unknown version", found, ok)
	}
	found, ok = FindExisting(lookPath, func(string, ...string) ([]byte, error) {
		return []byte("usage: yorkie [flags]\n"), nil
	})
	if !ok || found.Version != "" {
		t.Fatalf("FindExisting = %+v, %t; want an unknown version for foreign output", found, ok)
	}

	notFound := func(string) (string, error) { return "", errors.New("not found") }
	if _, ok := FindExisting(notFound, nil); ok {
		t.Fatal("FindExisting found a binary the lookup missed")
	}
}

func TestShadowing(t *testing.T) {
	existing, target := native("/usr/bin/yorkie"), native("/h/.local/bin/yorkie")
	if got := Shadowing(existing, target, native("/usr/bin:/h/.local/bin")); got != existing+" comes earlier on your PATH and will run instead of "+target {
		t.Errorf("older first: got %q", got)
	}
	if got := Shadowing(existing, target, native("/h/.local/bin:/usr/bin")); got != target+" will run instead of the older "+existing {
		t.Errorf("new first: got %q", got)
	}
	if got := Shadowing(existing, existing, native("/usr/bin")); got != "" {
		t.Errorf("same path: got %q, want no warning", got)
	}
	if got := Shadowing(native("/usr//bin/yorkie"), native("/usr/bin/./yorkie"), native("/usr/bin")); got != "" {
		t.Errorf("paths equal after cleaning: got %q, want no warning", got)
	}
	if got := Shadowing("", target, native("/usr/bin:/h/.local/bin")); got != "" {
		t.Errorf("no existing install: got %q, want no warning", got)
	}
	if got := Shadowing(existing, target, native("/usr/local/bin")); got != "" {
		t.Errorf("neither on PATH: got %q, want no warning", got)
	}
	if got := Shadowing(existing, target, native("/usr/bin/")); got != "" && !strings.Contains(got, "earlier on your PATH") {
		t.Errorf("existing dir with a trailing slash: got %q", got)
	}
}
