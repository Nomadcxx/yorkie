// Package install holds the installer's testable logic: what the machine
// looks like, what is already installed, and how files land. The guided front
// end lives in cmd/installer; downloading release archives is install.sh's
// job, so nothing here touches the network.
package install

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// Binary is the yorkie command's file name on the system the installer
// runs on.
var Binary = func() string {
	if runtime.GOOS == "windows" {
		return "yorkie.exe"
	}
	return "yorkie"
}()

// Platform is where Yorkie will run: the Go OS and architecture, the login
// shell mapped to one of the four rc-file dialects (powershell on Windows),
// and the home directory.
type Platform struct{ OS, Arch, Shell, Home string }

// Detect reads the environment through getenv and pairs it with the build
// target. Anything in $SHELL that is not bash, zsh or fish is treated as
// plain sh. Windows reads the home directory from USERPROFILE.
func Detect(getenv func(string) string, goos, goarch string) Platform {
	if goos == "windows" {
		return Platform{OS: goos, Arch: goarch, Shell: "powershell", Home: getenv("USERPROFILE")}
	}
	shell := "sh"
	switch base := filepath.Base(getenv("SHELL")); base {
	case "bash", "zsh", "fish":
		shell = base
	}
	return Platform{OS: goos, Arch: goarch, Shell: shell, Home: getenv("HOME")}
}

// DefaultPrefix is the per-user install root; the binary lands in its bin.
func DefaultPrefix(p Platform) string {
	return filepath.Join(p.Home, ".local", "bin")
}

// OnPath reports whether dir is one of the PATH entries.
func OnPath(dir, pathEnv string) bool {
	if dir == "" {
		return false
	}
	want := filepath.Clean(dir)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry != "" && filepath.Clean(entry) == want {
			return true
		}
	}
	return false
}

// PathLine is what to do with line, and the line that puts dir on PATH for
// the given shell. Rc files are named relative to home with a tilde so they
// display short in the installer. On Windows the line is a PowerShell command
// that appends dir to the user's PATH; the installer never runs it itself.
func PathLine(shell, dir string) (hint, line string) {
	exportPath := func() string { return `export PATH="` + dir + `:$PATH"` }
	switch shell {
	case "powershell":
		quoted := "'" + strings.ReplaceAll(dir, "'", "''") + "'"
		return "Run this in PowerShell, then open a new terminal",
			`[Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';' + ` + quoted + `, 'User')`
	case "fish":
		return "Add this to ~/.config/fish/config.fish", "fish_add_path " + dir
	case "zsh":
		return "Add this to ~/.zshrc", exportPath()
	case "bash":
		return "Add this to ~/.bashrc", exportPath()
	default:
		return "Add this to ~/.profile", exportPath()
	}
}

// Existing is a Yorkie found on the machine before the install. Version is
// what it reports, empty when it cannot be read.
type Existing struct{ Path, Version string }

// FindExisting looks for a yorkie binary through lookPath and asks it for its
// version through run. The second result says whether a binary was found.
func FindExisting(lookPath func(string) (string, error), run func(string, ...string) ([]byte, error)) (Existing, bool) {
	path, err := lookPath("yorkie")
	if err != nil || path == "" {
		return Existing{}, false
	}
	found := Existing{Path: path}
	if out, err := run(path, "--version"); err == nil {
		found.Version = parseVersion(out)
	}
	return found, true
}

// parseVersion takes the version out of `yorkie <version>` output.
func parseVersion(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "yorkie "); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// Shadowing warns when an existing install and the target dir compete for the
// same command name: it returns who will actually run, or "" when there is
// nothing to say. The two paths are the full binary paths.
func Shadowing(existing, target, pathEnv string) string {
	if existing == "" {
		return ""
	}
	target, existing = filepath.Clean(target), filepath.Clean(existing)
	if existing == target {
		return ""
	}
	targetDir, existingDir := filepath.Dir(target), filepath.Dir(existing)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry == "" {
			continue
		}
		switch filepath.Clean(entry) {
		case existingDir:
			return fmt.Sprintf("%s comes earlier on your PATH and will run instead of %s", existing, target)
		case targetDir:
			return fmt.Sprintf("%s will run instead of the older %s", target, existing)
		}
	}
	return ""
}
