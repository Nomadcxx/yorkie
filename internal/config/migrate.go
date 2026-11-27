package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MigrateFile converts the labeled workspace file after backing up the original.
func MigrateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect configuration: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("migration requires a regular configuration file")
	}
	original, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read configuration: %w", err)
	}
	if values, err := parseEnv(string(original)); err == nil && len(values) != 0 {
		if _, err := decode(values); err != nil {
			return err
		}
		return os.Chmod(path, 0600)
	}

	migrated, err := migrateLegacy(original)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	replacement, err := writePrivate(dir, filepath.Base(path), migrated)
	if err != nil {
		return fmt.Errorf("stage configuration: %w", err)
	}
	defer os.Remove(replacement)

	oldCopy, err := writePrivate(dir, filepath.Base(path), original)
	if err != nil {
		return fmt.Errorf("stage configuration backup: %w", err)
	}
	defer os.Remove(oldCopy)
	backup := path + ".pre-yorkie.bak"
	if err := os.Link(oldCopy, backup); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("create configuration backup: %w", err)
		}
		backupInfo, err := os.Lstat(backup)
		if err != nil || !backupInfo.Mode().IsRegular() || backupInfo.Mode().Perm() != 0600 {
			return errors.New("existing configuration backup must be a private regular file")
		}
		previous, err := os.ReadFile(backup)
		if err != nil || !bytes.Equal(previous, original) {
			return errors.New("existing configuration backup differs from the source file")
		}
	}
	folder, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open configuration directory: %w", err)
	}
	defer folder.Close()
	if err := folder.Sync(); err != nil {
		return fmt.Errorf("sync configuration backup: %w", err)
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return errors.New("configuration changed during migration")
	}
	if err := os.Rename(replacement, path); err != nil {
		return fmt.Errorf("replace configuration: %w", err)
	}
	return folder.Sync()
}

// writePrivate stages data in a hidden temporary file next to the file named
// base, and returns its path. CreateTemp makes it at mode 600.
func writePrivate(dir, base string, data []byte) (string, error) {
	if !strings.HasPrefix(base, ".") {
		base = "." + base
	}
	file, err := os.CreateTemp(dir, base+".*.tmp")
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func migrateLegacy(data []byte) ([]byte, error) {
	var output strings.Builder
	var service string
	scan := bufio.NewScanner(bytes.NewReader(data))
	for line := 1; scan.Scan(); line++ {
		raw := strings.TrimLeft(scan.Text(), " \t")
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), ":")) {
		case "audiobookbay", "audiobook bay":
			service = "AUDIOBOOKBAY"
			continue
		case "abook.link", "abooklink":
			service = "ABOOKLINK"
			continue
		case "qbittorrent":
			service = "QBITTORRENT"
			continue
		case "sabnzbd":
			service = "SABNZBD"
			continue
		case "audiobookshelf":
			service = "AUDIOBOOKSHELF"
			continue
		case "sources", "source", "servers", "server":
			service = ""
			continue
		}
		legacyKey, value, ok := strings.Cut(raw, "=")
		key := map[string]string{"URL": "URL", "user": "USERNAME", "pass": "PASSWORD", "API": "API_KEY", "category": "CATEGORY"}[strings.TrimSpace(legacyKey)]
		if service == "AUDIOBOOKSHELF" && key != "URL" && key != "API_KEY" {
			continue
		}
		if !ok || service == "" || key == "" {
			return nil, fmt.Errorf("unrecognized legacy configuration at line %d", line)
		}
		fmt.Fprintf(&output, "%s_%s=%s\n", service, key, value)
	}
	if scan.Err() != nil {
		return nil, errors.New("legacy configuration line is too long")
	}
	values, err := parseEnv(output.String())
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return nil, errors.New("legacy configuration contains no Yorkie services")
	}
	if _, err := decode(values); err != nil {
		return nil, err
	}
	return []byte(output.String()), nil
}
