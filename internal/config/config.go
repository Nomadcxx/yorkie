package config

import (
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
	dir, err := xdgDir("configuration", "XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", fmt.Errorf("%w; specify --config", err)
	}
	return filepath.Join(dir, "config.toml"), nil
}

// Dirs returns the three Yorkie folders: configuration, data and cache. Each
// is the matching XDG directory when it holds an absolute path, otherwise the
// standard location under the home directory, on every platform: the cache
// follows XDG rules rather than ~/Library/Caches on macOS.
func Dirs() (configDir, dataDir, cacheDir string, err error) {
	if configDir, err = xdgDir("configuration", "XDG_CONFIG_HOME", ".config"); err != nil {
		return "", "", "", err
	}
	if dataDir, err = xdgDir("data", "XDG_DATA_HOME", filepath.Join(".local", "share")); err != nil {
		return "", "", "", err
	}
	if cacheDir, err = xdgDir("cache", "XDG_CACHE_HOME", ".cache"); err != nil {
		return "", "", "", err
	}
	return configDir, dataDir, cacheDir, nil
}

// xdgDir resolves one of the Yorkie folders: the environment variable when it
// holds an absolute path, otherwise the fallback under the user's home
// directory. The result carries the yorkie subdirectory.
func xdgDir(label, env, fallback string) (string, error) {
	dir := os.Getenv(env)
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot determine the user %s directory", label)
		}
		dir = filepath.Join(home, fallback)
	}
	return filepath.Join(dir, "yorkie"), nil
}

// Load reads config.toml, applies the environment overrides and validates the
// result. An empty path uses DefaultPath; a missing default file gives Default
// with Exists false, unless the config directory still holds only a pre-TOML
// .env, which is migrated once.
func Load(p string) (*Config, error) {
	explicit := p != ""
	if !explicit {
		var err error
		if p, err = DefaultPath(); err != nil {
			return nil, err
		}
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			if env := filepath.Join(filepath.Dir(p), ".env"); isRegular(env) {
				return Migrate(env, p)
			}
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
	if err := derivedPaths(cfg, p, found); err != nil {
		return nil, err
	}
	return cfg, nil
}

// derivedPaths records where the configuration lives and the storage
// locations its readers compute from the Yorkie folders.
func derivedPaths(cfg *Config, p string, found bool) error {
	_, dataDir, cacheDir, err := Dirs()
	if err != nil {
		return err
	}
	cfg.Path = p
	cfg.Exists = found
	cfg.DatabasePath = filepath.Join(dataDir, "yorkie.db")
	cfg.CoverCache = filepath.Join(cacheDir, "covers")
	return nil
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
