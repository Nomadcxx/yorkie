package install

import (
	"errors"
	"strings"
	"testing"
)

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

func TestDefaultPrefix(t *testing.T) {
	if got := DefaultPrefix(Platform{Home: "/h"}); got != "/h/.local/bin" {
		t.Errorf("DefaultPrefix = %q, want /h/.local/bin", got)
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
		if got := OnPath(tt.dir, tt.pathEnv); got != tt.want {
			t.Errorf("OnPath(%q, %q) = %t, want %t", tt.dir, tt.pathEnv, got, tt.want)
		}
	}
}

func TestPathLine(t *testing.T) {
	const dir = "/h/.local/bin"
	tests := []struct{ shell, file, line string }{
		{"bash", "~/.bashrc", `export PATH="/h/.local/bin:$PATH"`},
		{"zsh", "~/.zshrc", `export PATH="/h/.local/bin:$PATH"`},
		{"fish", "~/.config/fish/config.fish", "fish_add_path /h/.local/bin"},
		{"sh", "~/.profile", `export PATH="/h/.local/bin:$PATH"`},
	}
	for _, tt := range tests {
		file, line := PathLine(tt.shell, dir)
		if file != tt.file || line != tt.line {
			t.Errorf("PathLine(%q) = %q, %q; want %q, %q", tt.shell, file, line, tt.file, tt.line)
		}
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
	const existing, target = "/usr/bin/yorkie", "/h/.local/bin/yorkie"
	if got := Shadowing(existing, target, "/usr/bin:/h/.local/bin"); got != "/usr/bin/yorkie comes earlier on your PATH and will run instead of /h/.local/bin/yorkie" {
		t.Errorf("older first: got %q", got)
	}
	if got := Shadowing(existing, target, "/h/.local/bin:/usr/bin"); got != "/h/.local/bin/yorkie will run instead of the older /usr/bin/yorkie" {
		t.Errorf("new first: got %q", got)
	}
	if got := Shadowing(existing, existing, "/usr/bin"); got != "" {
		t.Errorf("same path: got %q, want no warning", got)
	}
	if got := Shadowing("/usr//bin/yorkie", "/usr/bin/./yorkie", "/usr/bin"); got != "" {
		t.Errorf("paths equal after cleaning: got %q, want no warning", got)
	}
	if got := Shadowing("", target, "/usr/bin:/h/.local/bin"); got != "" {
		t.Errorf("no existing install: got %q, want no warning", got)
	}
	if got := Shadowing(existing, target, "/usr/local/bin"); got != "" {
		t.Errorf("neither on PATH: got %q, want no warning", got)
	}
	if got := Shadowing(existing, target, "/usr/bin/"); got != "" && !strings.Contains(got, "earlier on your PATH") {
		t.Errorf("existing dir with a trailing slash: got %q", got)
	}
}
