package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// LoadEnv reads the .env file at path, in today's prefixed form or the older
// labelled one, and returns the configuration it describes. The file is only
// read: LoadEnv never changes its bytes, its mode or its modification time.
// Process environment variables override the file, as they do for Load.
// Errors name the path and the variables involved, never a value.
func LoadEnv(p string) (*Config, error) {
	return readEnvFile(p, true)
}

// loadEnvFile reads the .env file at path without consulting the process
// environment, so a migration stores the file's own values: exported
// variables must not leak into a config.toml, and set-but-empty ones must
// not blank what the file says.
func loadEnvFile(p string) (*Config, error) {
	return readEnvFile(p, false)
}

func readEnvFile(p string, withEnvironment bool) (*Config, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", p, err)
	}
	values, err := envValues(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	var fileValues map[string]string
	if withEnvironment {
		fileValues = values
		values = maps.Clone(values)
		for _, key := range keys {
			if value, ok := os.LookupEnv(key); ok {
				values[key] = value
			}
		}
	}
	cfg, err := decode(values)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if withEnvironment {
		recordEnvOverrides(cfg, fileValues)
	}
	if err := derivedPaths(cfg, p, true); err != nil {
		return nil, err
	}
	return cfg, nil
}

// recordEnvOverrides marks every variable the process environment sets as an
// override of cfg, remembering the value the .env file held for it, so a
// later save writes the file's own values.
func recordEnvOverrides(cfg *Config, fileValues map[string]string) {
	for _, name := range keys {
		if _, ok := os.LookupEnv(name); ok {
			cfg.record(envKeyOf[name], name, fileValues[name])
		}
	}
}

// Migrate reads the .env file at envPath, writes it as config.toml at
// configPath through Save, and returns the Config loaded back from
// configPath. Only the file is converted: process environment variables
// never enter the new config. An existing configPath is refused: Migrate
// never replaces a configuration by surprise.
// The explicit source keeps its path, bytes, mode and modification time.
func Migrate(envPath, configPath string) (*Config, error) {
	return migrate(envPath, configPath, false)
}

// MigrateDefault imports the .env next to configPath and keeps a private
// timestamped copy. First run and the installer use this path.
func MigrateDefault(configPath string) (*Config, error) {
	return migrate(filepath.Join(filepath.Dir(configPath), ".env"), configPath, true)
}

func migrate(envPath, configPath string, archive bool) (*Config, error) {
	if _, err := os.Stat(configPath); err == nil {
		return nil, fmt.Errorf("%s: config.toml already exists", configPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: inspect configuration: %w", configPath, err)
	}
	cfg, err := loadEnvFile(envPath)
	if err != nil {
		return nil, err
	}
	cfg.Path = configPath
	if err := save(cfg, false); err != nil {
		return nil, err
	}
	if !archive {
		return Load(configPath)
	}
	if err := os.Chmod(envPath, 0600); err != nil {
		return nil, fmt.Errorf("%s: secure the migration source: %w", envPath, err)
	}
	kept := envPath + ".migrated-" + time.Now().Format("20060102150405")
	if err := os.Rename(envPath, kept); err != nil {
		return nil, fmt.Errorf("%s: rename the migration source: %w", envPath, err)
	}
	return Load(configPath)
}

// isRegular reports whether path names an ordinary file.
func isRegular(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// envKeyShape matches a plausible variable name. An unsupported line carries
// its name into the error only when the text before the = has that shape, so
// a pasted secret on a line of its own is never echoed back.
var envKeyShape = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func parseEnv(data string) (map[string]string, error) {
	values := make(map[string]string)
	seen := make(map[string]bool)
	scan := bufio.NewScanner(strings.NewReader(data))
	for line := 1; scan.Scan(); line++ {
		raw := strings.TrimLeft(scan.Text(), " \t")
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		key, value, ok := strings.Cut(raw, "=")
		key = strings.TrimSpace(key)
		retired := slices.Contains(legacyEnvKeys, key)
		if !ok || (!slices.Contains(keys, key) && !retired) {
			if ok && envKeyShape.MatchString(key) {
				return nil, fmt.Errorf("unsupported configuration key %s at line %d", key, line)
			}
			return nil, fmt.Errorf("unsupported configuration at line %d", line)
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate configuration key at line %d", line)
		}
		if strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("invalid configuration value at line %d", line)
		}
		seen[key] = true
		if !retired {
			values[key] = value
		}
	}
	if scan.Err() != nil {
		return nil, errors.New("configuration line is too long")
	}
	return values, nil
}

// envValues maps a .env file's bytes to its variables: the literal KEY=value
// form first, then the older labelled layout when that does not parse.
func envValues(data []byte) (map[string]string, error) {
	values, err := parseEnv(string(data))
	if err == nil {
		return values, nil
	}
	converted, legacyErr := migrateLegacy(data)
	if legacyErr != nil {
		// The prefixed complaint is the better diagnosis: it can name the
		// variable the file got wrong, where the legacy one cannot.
		return nil, err
	}
	return converted, nil
}

// migrateLegacy translates the labelled pre-.env layout into its variables:
// section headers pick the service, and URL/user/pass/API/category are its
// fields. Services that take API keys only drop legacy user/pass fields.
func migrateLegacy(data []byte) (map[string]string, error) {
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
		if (service == "AUDIOBOOKSHELF" || service == "ABOOKLINK") && key != "URL" && key != "API_KEY" {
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
	return values, nil
}

// decode maps a parsed .env onto a fresh Default. Its errors name the
// variables, so the file can be fixed without guessing which field a rule
// refers to; Validate still checks the result it stands for.
func decode(v map[string]string) (*Config, error) {
	for _, e := range []struct{ variable, value string }{
		{"ABOOKLINK_URL", v["ABOOKLINK_URL"]}, {"AUDIOBOOKBAY_URL", v["AUDIOBOOKBAY_URL"]},
		{"QBITTORRENT_URL", v["QBITTORRENT_URL"]}, {"SABNZBD_URL", v["SABNZBD_URL"]},
		{"AUDIOBOOKSHELF_URL", v["AUDIOBOOKSHELF_URL"]},
		{"ALTHUB_URL", v["ALTHUB_URL"]}, {"NZBGEEK_URL", v["NZBGEEK_URL"]}, {"DOGNZB_URL", v["DOGNZB_URL"]},
	} {
		if err := CheckEndpoint(e.value); err != nil {
			return nil, fmt.Errorf("%s %s", e.variable, err)
		}
	}
	for _, service := range []string{"NZBKING", "EASYNEWS", "AUDIOBOOKBAY", "QBITTORRENT", "SABNZBD"} {
		if (v[service+"_USERNAME"] == "") != (v[service+"_PASSWORD"] == "") {
			return nil, fmt.Errorf("%s requires both username and password when using credentials", service)
		}
	}
	for _, pair := range []struct{ urlKey, keyKey string }{
		{"AUDIOBOOKSHELF_URL", "AUDIOBOOKSHELF_API_KEY"},
		{"ALTHUB_URL", "ALTHUB_API_KEY"}, {"NZBGEEK_URL", "NZBGEEK_API_KEY"}, {"DOGNZB_URL", "DOGNZB_API_KEY"},
	} {
		if (v[pair.urlKey] == "") != (v[pair.keyKey] == "") {
			return nil, fmt.Errorf("%s and %s must be set together", pair.urlKey, pair.keyKey)
		}
	}
	for _, key := range []string{"QBITTORRENT_PATH_ROOT", "SABNZBD_PATH_ROOT", "AUDIOBOOKSHELF_PATH_ROOT"} {
		if value := v[key]; value != "" && !path.IsAbs(value) {
			return nil, fmt.Errorf("%s must be an absolute server-side path", key)
		}
	}
	if (v["QBITTORRENT_PATH_ROOT"] != "" || v["SABNZBD_PATH_ROOT"] != "") && v["AUDIOBOOKSHELF_PATH_ROOT"] == "" {
		return nil, errors.New("path translation requires AUDIOBOOKSHELF_PATH_ROOT")
	}
	switch protocol := CoverProtocol(v["YORKIE_COVER_PROTOCOL"]); protocol {
	case "", CoverAuto, CoverKitty, CoverNone:
	default:
		return nil, errors.New("YORKIE_COVER_PROTOCOL must be auto, kitty, or none")
	}
	cfg := Default()
	cfg.AbookURL, cfg.AbookAPIKey = v["ABOOKLINK_URL"], v["ABOOKLINK_API_KEY"]
	cfg.NZBKingUsername, cfg.NZBKingPassword = v["NZBKING_USERNAME"], v["NZBKING_PASSWORD"]
	cfg.EasyNewsUsername, cfg.EasyNewsPassword = v["EASYNEWS_USERNAME"], v["EASYNEWS_PASSWORD"]
	cfg.BayURL, cfg.BayUsername, cfg.BayPassword = v["AUDIOBOOKBAY_URL"], v["AUDIOBOOKBAY_USERNAME"], v["AUDIOBOOKBAY_PASSWORD"]
	cfg.QBittorrentURL, cfg.QBittorrentUsername, cfg.QBittorrentPassword = v["QBITTORRENT_URL"], v["QBITTORRENT_USERNAME"], v["QBITTORRENT_PASSWORD"]
	cfg.SABnzbdURL, cfg.SABnzbdAPIKey, cfg.SABnzbdUsername, cfg.SABnzbdPassword = v["SABNZBD_URL"], v["SABNZBD_API_KEY"], v["SABNZBD_USERNAME"], v["SABNZBD_PASSWORD"]
	cfg.AudiobookshelfURL, cfg.AudiobookshelfAPIKey, cfg.AudiobookshelfLibraryID = v["AUDIOBOOKSHELF_URL"], v["AUDIOBOOKSHELF_API_KEY"], v["AUDIOBOOKSHELF_LIBRARY_ID"]
	if category := v["QBITTORRENT_CATEGORY"]; category != "" {
		cfg.QBittorrentCategory = category
	}
	if category := v["SABNZBD_CATEGORY"]; category != "" {
		cfg.SABnzbdCategory = category
	}
	cfg.QBittorrentPathRoot, cfg.SABnzbdPathRoot, cfg.AudiobookshelfPathRoot = v["QBITTORRENT_PATH_ROOT"], v["SABNZBD_PATH_ROOT"], v["AUDIOBOOKSHELF_PATH_ROOT"]
	if protocol := CoverProtocol(v["YORKIE_COVER_PROTOCOL"]); protocol != "" {
		cfg.CoverProtocol = protocol
	}
	for _, preset := range indexerEnv {
		if v[preset.urlKey] == "" {
			continue
		}
		cfg.Indexers = append(cfg.Indexers, Indexer{
			Name: preset.name, Label: preset.label, URL: v[preset.urlKey], APIKey: v[preset.keyKey],
			Categories: slices.Clone(defaultCategories), Colour: preset.colour,
		})
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// writePrivate stages data in a hidden temporary file next to the file named
// base, and returns its path. CreateTemp makes it at mode 600.
func writePrivate(dir, base string, data []byte) (string, error) {
	if !strings.HasPrefix(base, ".") {
		base = "." + base
	}
	f, err := os.CreateTemp(dir, base+".*.tmp")
	if err != nil {
		return "", err
	}
	staged := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(staged)
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(staged)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(staged)
		return "", err
	}
	return staged, nil
}
