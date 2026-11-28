package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// command builds an external command; tests replace it to avoid compiling
// the real binary.
var command = exec.CommandContext

// InstallBinary copies src over dest atomically: the bytes land in a random
// temporary file in dest's directory, are made executable and synced, then
// renamed into place. Any failure removes the temporary file and leaves an
// existing dest untouched. The dest directory is created with mode 0755.
func InstallBinary(src, dest string) (err error) {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("read %s: %w", src, err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dir, filepath.Base(dest)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary file in %s: %w", dir, err)
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err = io.Copy(tmp, in); err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	if err = tmp.Chmod(0o755); err != nil {
		return fmt.Errorf("mark %s executable: %w", tmp.Name(), err)
	}
	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", tmp.Name(), err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp.Name(), err)
	}
	if err = os.Rename(tmp.Name(), dest); err != nil {
		return fmt.Errorf("replace %s: %w", dest, err)
	}
	return nil
}

// BuildFromSource compiles ./cmd/yorkie in the repository at repo into out,
// the way the Makefile does, and reports the compiler's own output on
// failure; it contains no secrets.
func BuildFromSource(ctx context.Context, repo, out, version string) error {
	cmd := command(ctx, "go", "build", "-buildvcs=false", "-trimpath",
		"-ldflags", "-X main.version="+version, "-o", out, "./cmd/yorkie")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("build from source: %s: %w", msg, err)
		}
		return fmt.Errorf("build from source: %w", err)
	}
	return nil
}

// CreateDirs makes the installer's folders: the configuration directory
// private (existing ones are tightened to 0700), data and cache only when
// missing. Existing data and cache folders keep the mode the user gave them,
// even a tighter one: the data folder holds the history database.
func CreateDirs(config, data, cache string) error {
	if err := os.MkdirAll(config, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", config, err)
	}
	if err := os.Chmod(config, 0o700); err != nil {
		return fmt.Errorf("protect %s: %w", config, err)
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", data, err)
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", cache, err)
	}
	return nil
}

// Uninstall removes the binary (an absent one is fine) and, only when asked,
// the configuration, data and cache folders. It never touches anything else.
// Every requested folder is validated first, so a refused path leaves a
// complete installation rather than a partial uninstall.
func Uninstall(binary string, removeConfig, removeData, removeCache bool, config, data, cache string) error {
	wanted := []struct {
		remove bool
		path   string
	}{
		{removeConfig, config},
		{removeData, data},
		{removeCache, cache},
	}
	folders := make([]string, 0, len(wanted))
	for _, folder := range wanted {
		if !folder.remove {
			continue
		}
		cleaned, err := folderToRemove(folder.path)
		if err != nil {
			return err
		}
		folders = append(folders, cleaned)
	}
	if err := os.Remove(binary); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", binary, err)
	}
	for _, folder := range folders {
		if err := os.RemoveAll(folder); err != nil {
			return fmt.Errorf("remove %s: %w", folder, err)
		}
	}
	return nil
}

// folderToRemove checks that a path can only be the Yorkie folder it claims:
// absolute, with no ".." element anywhere (checked before cleaning, which
// would collapse the climb), named yorkie once cleaned, and never the
// filesystem root, the home directory or a folder holding it. The result is
// the cleaned path to delete.
func folderToRemove(path string) (string, error) {
	if path == "" {
		return "", errors.New("refusing to remove an empty folder path")
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("refusing to remove %s: the path is not absolute", path)
	}
	for _, element := range strings.Split(path, string(filepath.Separator)) {
		if element == ".." {
			return "", fmt.Errorf("refusing to remove %s: path contains %q", path, "..")
		}
	}
	cleaned := filepath.Clean(path)
	if cleaned == "/" {
		return "", fmt.Errorf("refusing to remove %s: it is the filesystem root", path)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		home = filepath.Clean(home)
		if cleaned == home || wraps(cleaned, home) {
			return "", fmt.Errorf("refusing to remove %s: it is the home directory or holds it", path)
		}
	}
	if filepath.Base(cleaned) != "yorkie" {
		return "", fmt.Errorf("refusing to remove %s: the folder is not named yorkie", path)
	}
	return cleaned, nil
}

// wraps reports whether folder sits strictly above target; both are cleaned.
func wraps(folder, target string) bool {
	return target != folder && strings.HasPrefix(target, folder+string(filepath.Separator))
}
