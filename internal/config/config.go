package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

type CoverProtocol string

const (
	CoverAuto  CoverProtocol = "auto"
	CoverKitty CoverProtocol = "kitty"
	CoverNone  CoverProtocol = "none"
)

type Config struct {
	AbookURL, AbookUsername, AbookPassword                           string
	BayURL, BayUsername, BayPassword                                 string
	QBittorrentURL, QBittorrentUsername, QBittorrentPassword         string
	QBittorrentCategory, QBittorrentPathRoot                         string
	SABnzbdURL, SABnzbdAPIKey, SABnzbdUsername, SABnzbdPassword      string
	SABnzbdCategory, SABnzbdPathRoot                                 string
	AudiobookshelfURL, AudiobookshelfAPIKey, AudiobookshelfLibraryID string
	AudiobookshelfPathRoot                                           string
	CoverProtocol                                                    CoverProtocol
	Indexers                                                         []Indexer
	Theme                                                            Theme
	Keys                                                             Keys
	Path, DatabasePath, CoverCache                                   string
	Exists                                                           bool
}

// keys are the environment variables that still override the file, for Docker
// and scripts. The indexer ones only override an indexer of that name.
var keys = []string{
	"ABOOKLINK_URL", "ABOOKLINK_USERNAME", "ABOOKLINK_PASSWORD",
	"AUDIOBOOKBAY_URL", "AUDIOBOOKBAY_USERNAME", "AUDIOBOOKBAY_PASSWORD",
	"QBITTORRENT_URL", "QBITTORRENT_USERNAME", "QBITTORRENT_PASSWORD", "QBITTORRENT_CATEGORY",
	"SABNZBD_URL", "SABNZBD_API_KEY", "SABNZBD_USERNAME", "SABNZBD_PASSWORD", "SABNZBD_CATEGORY",
	"AUDIOBOOKSHELF_URL", "AUDIOBOOKSHELF_API_KEY", "AUDIOBOOKSHELF_LIBRARY_ID",
	"QBITTORRENT_PATH_ROOT", "SABNZBD_PATH_ROOT", "AUDIOBOOKSHELF_PATH_ROOT",
	"ALTHUB_URL", "ALTHUB_API_KEY", "NZBGEEK_URL", "NZBGEEK_API_KEY", "DOGNZB_URL", "DOGNZB_API_KEY",
	"YORKIE_COVER_PROTOCOL",
}

// DefaultPath is config.toml in the user's configuration directory. XDG wins
// over the platform's own so the file sits in one place on every system.
func DefaultPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("cannot determine the user configuration directory; specify --env-file")
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "yorkie", "config.toml"), nil
}

// Load reads config.toml, applies the environment overrides and validates the
// result. An empty path uses DefaultPath; a missing default file gives Default
// with Exists false.
func Load(p string) (*Config, error) {
	explicit := p != ""
	if !explicit {
		var err error
		if p, err = DefaultPath(); err != nil {
			return nil, err
		}
	}
	var file fileConfig
	data, err := os.ReadFile(p)
	found := err == nil
	if err != nil && (explicit || !errors.Is(err, os.ErrNotExist)) {
		return nil, fmt.Errorf("read configuration: %w", err)
	}
	if found {
		md, err := toml.Decode(string(data), &file)
		if err != nil {
			return nil, tomlError(p, err)
		}
		if unknown := md.Undecoded(); len(unknown) > 0 {
			return nil, fileError(p, fmt.Sprintf("unknown key %s", unknown[0]))
		}
	}
	cfg := Default()
	merge(cfg, &file)
	applyEnv(cfg)
	cfg.normalise()
	if err := cfg.Validate(); err != nil {
		if found {
			return nil, fileError(p, err.Error())
		}
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	dataDir := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataDir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, errors.New("cannot determine the user data directory")
		}
		dataDir = filepath.Join(home, ".local", "share")
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return nil, errors.New("cannot determine the user cache directory")
	}
	cfg.Path = p
	cfg.Exists = found
	cfg.DatabasePath = filepath.Join(dataDir, "yorkie", "yorkie.db")
	cfg.CoverCache = filepath.Join(cacheDir, "yorkie", "covers")
	return cfg, nil
}

// fileError is the shape of every load failure the config file causes: the
// path, the problem, and a pointer at the backup Task 4's Save writes.
func fileError(p, problem string) error {
	return fmt.Errorf("%s: %s (Yorkie keeps the previous version in %s.bak each time it saves)", p, problem, p)
}

// tomlError rephrases a decode failure without quoting file content: the
// library's parse message contains the first character of the offending
// value, which may be the start of a secret. Its type errors only name a
// line, a key path and Go types, so those are safe to carry over.
func tomlError(p string, err error) error {
	var pe toml.ParseError
	if errors.As(err, &pe) {
		if pe.LastKey == "" {
			return fileError(p, fmt.Sprintf("line %d: invalid TOML syntax", pe.Position.Line))
		}
		return fileError(p, fmt.Sprintf("line %d: invalid TOML value for %s", pe.Position.Line, pe.LastKey))
	}
	return fileError(p, strings.TrimPrefix(err.Error(), "toml: "))
}

// merge copies the file over the defaults. Empty strings leave a default in
// place; service fields have no default and are taken as given.
func merge(cfg *Config, f *fileConfig) {
	cfg.AbookURL, cfg.AbookUsername, cfg.AbookPassword = f.Sources.Abooklink.URL, f.Sources.Abooklink.Username, f.Sources.Abooklink.Password
	cfg.BayURL, cfg.BayUsername, cfg.BayPassword = f.Sources.Audiobookbay.URL, f.Sources.Audiobookbay.Username, f.Sources.Audiobookbay.Password
	q, s := f.Downloaders.QBittorrent, f.Downloaders.SABnzbd
	cfg.QBittorrentURL, cfg.QBittorrentUsername, cfg.QBittorrentPassword = q.URL, q.Username, q.Password
	cfg.QBittorrentCategory, cfg.QBittorrentPathRoot = q.Category, q.PathRoot
	cfg.SABnzbdURL, cfg.SABnzbdAPIKey, cfg.SABnzbdUsername, cfg.SABnzbdPassword = s.URL, s.APIKey, s.Username, s.Password
	cfg.SABnzbdCategory, cfg.SABnzbdPathRoot = s.Category, s.PathRoot
	abs := f.Library.Audiobookshelf
	cfg.AudiobookshelfURL, cfg.AudiobookshelfAPIKey, cfg.AudiobookshelfLibraryID = abs.URL, abs.APIKey, abs.LibraryID
	cfg.AudiobookshelfPathRoot = abs.PathRoot
	if f.Display.Covers != "" {
		cfg.CoverProtocol = CoverProtocol(f.Display.Covers)
	}
	if len(f.Indexers) > 0 {
		cfg.Indexers = f.Indexers
	}
	colour := func(dst *Colour, src Colour) {
		if src != "" {
			*dst = src
		}
	}
	for i := range cfg.Theme.List {
		colour(&cfg.Theme.List[i], f.Theme.List[i])
	}
	for i := range cfg.Theme.Details {
		colour(&cfg.Theme.Details[i], f.Theme.Details[i])
	}
	for _, pair := range []struct{ dst, src *Colour }{
		{&cfg.Theme.Accent, &f.Theme.Accent}, {&cfg.Theme.Header, &f.Theme.Header}, {&cfg.Theme.Label, &f.Theme.Label},
		{&cfg.Theme.Title, &f.Theme.Title}, {&cfg.Theme.Good, &f.Theme.Good}, {&cfg.Theme.Warn, &f.Theme.Warn}, {&cfg.Theme.Bad, &f.Theme.Bad},
	} {
		colour(pair.dst, *pair.src)
	}
	for name, src := range f.Theme.Sources {
		cfg.Theme.Sources[name] = src
	}
	key := func(dst *string, src string) {
		if src != "" {
			*dst = src
		}
	}
	fileKeys := f.Keys
	key(&cfg.Keys.Search, fileKeys.Search)
	key(&cfg.Keys.Download, fileKeys.Download)
	key(&cfg.Keys.OpenSource, fileKeys.OpenSource)
	key(&cfg.Keys.OpenCover, fileKeys.OpenCover)
	key(&cfg.Keys.Refresh, fileKeys.Refresh)
	key(&cfg.Keys.Pause, fileKeys.Pause)
	key(&cfg.Keys.Resume, fileKeys.Resume)
	key(&cfg.Keys.FilterBackend, fileKeys.FilterBackend)
	key(&cfg.Keys.FilterState, fileKeys.FilterState)
	key(&cfg.Keys.Quit, fileKeys.Quit)
}

// applyEnv lets today's variable names still override the file for the fixed
// services. An indexer variable only touches an indexer of that name.
func applyEnv(cfg *Config) {
	env := []struct {
		name string
		dst  *string
	}{
		{"ABOOKLINK_URL", &cfg.AbookURL}, {"ABOOKLINK_USERNAME", &cfg.AbookUsername}, {"ABOOKLINK_PASSWORD", &cfg.AbookPassword},
		{"AUDIOBOOKBAY_URL", &cfg.BayURL}, {"AUDIOBOOKBAY_USERNAME", &cfg.BayUsername}, {"AUDIOBOOKBAY_PASSWORD", &cfg.BayPassword},
		{"QBITTORRENT_URL", &cfg.QBittorrentURL}, {"QBITTORRENT_USERNAME", &cfg.QBittorrentUsername},
		{"QBITTORRENT_PASSWORD", &cfg.QBittorrentPassword}, {"QBITTORRENT_CATEGORY", &cfg.QBittorrentCategory},
		{"QBITTORRENT_PATH_ROOT", &cfg.QBittorrentPathRoot},
		{"SABNZBD_URL", &cfg.SABnzbdURL}, {"SABNZBD_API_KEY", &cfg.SABnzbdAPIKey}, {"SABNZBD_USERNAME", &cfg.SABnzbdUsername},
		{"SABNZBD_PASSWORD", &cfg.SABnzbdPassword}, {"SABNZBD_CATEGORY", &cfg.SABnzbdCategory}, {"SABNZBD_PATH_ROOT", &cfg.SABnzbdPathRoot},
		{"AUDIOBOOKSHELF_URL", &cfg.AudiobookshelfURL}, {"AUDIOBOOKSHELF_API_KEY", &cfg.AudiobookshelfAPIKey},
		{"AUDIOBOOKSHELF_LIBRARY_ID", &cfg.AudiobookshelfLibraryID}, {"AUDIOBOOKSHELF_PATH_ROOT", &cfg.AudiobookshelfPathRoot},
	}
	for _, e := range env {
		if value, ok := os.LookupEnv(e.name); ok {
			*e.dst = value
		}
	}
	if value, ok := os.LookupEnv("YORKIE_COVER_PROTOCOL"); ok {
		cfg.CoverProtocol = CoverProtocol(value)
	}
	for _, preset := range indexerEnv {
		for i := range cfg.Indexers {
			if cfg.Indexers[i].Name != preset.name {
				continue
			}
			if value, ok := os.LookupEnv(preset.urlKey); ok {
				cfg.Indexers[i].URL = value
			}
			if value, ok := os.LookupEnv(preset.keyKey); ok {
				cfg.Indexers[i].APIKey = value
			}
		}
	}
}

// normalise fills in the values an empty field defaults to.
func (c *Config) normalise() {
	if c.QBittorrentCategory == "" {
		c.QBittorrentCategory = "AUDIOBOOK"
	}
	if c.SABnzbdCategory == "" {
		c.SABnzbdCategory = "audio"
	}
	if c.CoverProtocol == "" {
		c.CoverProtocol = CoverAuto
	}
	for i := range c.Indexers {
		ix := &c.Indexers[i]
		if ix.Label == "" {
			ix.Label = ix.Name
		}
		if len(ix.Categories) == 0 {
			ix.Categories = slices.Clone(defaultCategories)
		}
	}
}

func parseEnv(data string) (map[string]string, error) {
	values := make(map[string]string)
	scan := bufio.NewScanner(strings.NewReader(data))
	for line := 1; scan.Scan(); line++ {
		raw := strings.TrimLeft(scan.Text(), " \t")
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		key, value, ok := strings.Cut(raw, "=")
		key = strings.TrimSpace(key)
		if !ok || !slices.Contains(keys, key) {
			return nil, fmt.Errorf("unsupported configuration at line %d", line)
		}
		if _, ok := values[key]; ok {
			return nil, fmt.Errorf("duplicate configuration key at line %d", line)
		}
		if strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("invalid configuration value at line %d", line)
		}
		values[key] = value
	}
	if scan.Err() != nil {
		return nil, errors.New("configuration line is too long")
	}
	return values, nil
}

// decode maps a parsed .env onto a fresh Default; the rules are Validate's.
// Task 5 keeps this for migrating old files, which carry no indexer entries
// beyond the three preset ones.
func decode(v map[string]string) (*Config, error) {
	cfg := Default()
	cfg.AbookURL, cfg.AbookUsername, cfg.AbookPassword = v["ABOOKLINK_URL"], v["ABOOKLINK_USERNAME"], v["ABOOKLINK_PASSWORD"]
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
		if v[preset.urlKey] == "" && v[preset.keyKey] == "" {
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

func (c *Config) Redacted() string {
	lines := []string{
		fmt.Sprintf("abook.link configured=%t", c.AbookURL != ""),
		fmt.Sprintf("AudioBookBay configured=%t", c.BayURL != ""),
	}
	for _, ix := range c.Indexers {
		if ix.URL != "" {
			lines = append(lines, fmt.Sprintf("%s configured=true", ix.Label))
		}
	}
	return strings.Join(append(lines,
		fmt.Sprintf("qBittorrent configured=%t category=%+q", c.QBittorrentURL != "", c.QBittorrentCategory),
		fmt.Sprintf("SABnzbd configured=%t category=%+q", c.SABnzbdURL != "", c.SABnzbdCategory),
		fmt.Sprintf("Audiobookshelf configured=%t", c.AudiobookshelfURL != ""),
		fmt.Sprintf("Cover protocol=%s", c.CoverProtocol),
	), "\n")
}
