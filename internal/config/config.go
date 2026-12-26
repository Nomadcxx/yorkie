package config

import (
	"errors"
	"fmt"
	"maps"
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
	AbookURL, AbookAPIKey                                            string
	NZBKingUsername, NZBKingPassword                                 string
	EasyNewsUsername, EasyNewsPassword                               string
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
	// EnvOverrides records every field the process environment overrides,
	// keyed by the dotted config.toml key, with the value the file itself
	// held. Save writes the file value back, so environment values (often
	// secrets) never reach config.toml, and the Settings screen keeps the
	// rows read-only.
	EnvOverrides map[string]EnvOverride
}

// EnvOverride names the environment variable that overrides a configuration
// field and the value the file held for it.
type EnvOverride struct {
	Var       string
	FileValue string
}

// keys are the environment variables that still override the file, for Docker
// and scripts. The indexer ones only override an indexer of that name.
var keys = []string{
	"ABOOKLINK_URL", "ABOOKLINK_API_KEY",
	"NZBKING_USERNAME", "NZBKING_PASSWORD",
	"EASYNEWS_USERNAME", "EASYNEWS_PASSWORD",
	"AUDIOBOOKBAY_URL", "AUDIOBOOKBAY_USERNAME", "AUDIOBOOKBAY_PASSWORD",
	"QBITTORRENT_URL", "QBITTORRENT_USERNAME", "QBITTORRENT_PASSWORD", "QBITTORRENT_CATEGORY",
	"SABNZBD_URL", "SABNZBD_API_KEY", "SABNZBD_USERNAME", "SABNZBD_PASSWORD", "SABNZBD_CATEGORY",
	"AUDIOBOOKSHELF_URL", "AUDIOBOOKSHELF_API_KEY", "AUDIOBOOKSHELF_LIBRARY_ID",
	"QBITTORRENT_PATH_ROOT", "SABNZBD_PATH_ROOT", "AUDIOBOOKSHELF_PATH_ROOT",
	"ALTHUB_URL", "ALTHUB_API_KEY", "NZBGEEK_URL", "NZBGEEK_API_KEY", "DOGNZB_URL", "DOGNZB_API_KEY",
	"YORKIE_COVER_PROTOCOL",
}

// legacyEnvKeys are retired .env keys accepted and ignored on migration so
// older .env files convert cleanly without carrying dead credentials forward.
var legacyEnvKeys = []string{
	"ABOOKLINK_USERNAME", "ABOOKLINK_PASSWORD",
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
				return MigrateDefault(p)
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
	cfg.AbookURL, cfg.AbookAPIKey = f.Sources.Abooklink.URL, f.Sources.Abooklink.APIKey
	cfg.NZBKingUsername, cfg.NZBKingPassword = f.Sources.NZBKing.Username, f.Sources.NZBKing.Password
	cfg.EasyNewsUsername, cfg.EasyNewsPassword = f.Sources.Easynews.Username, f.Sources.Easynews.Password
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
// services. An indexer variable only touches an indexer of that name. Every
// override is recorded with the value the file held, so Save can write that
// value back.
func applyEnv(cfg *Config) {
	for _, e := range envFields(cfg) {
		if value, ok := os.LookupEnv(e.name); ok {
			cfg.record(e.key, e.name, *e.dst)
			*e.dst = value
		}
	}
	if value, ok := os.LookupEnv("YORKIE_COVER_PROTOCOL"); ok {
		cfg.record("display.covers", "YORKIE_COVER_PROTOCOL", string(cfg.CoverProtocol))
		cfg.CoverProtocol = CoverProtocol(value)
	}
	for _, preset := range indexerEnv {
		for i := range cfg.Indexers {
			if cfg.Indexers[i].Name != preset.name {
				continue
			}
			if value, ok := os.LookupEnv(preset.urlKey); ok {
				cfg.record("indexers."+preset.name+".url", preset.urlKey, cfg.Indexers[i].URL)
				cfg.Indexers[i].URL = value
			}
			if value, ok := os.LookupEnv(preset.keyKey); ok {
				cfg.record("indexers."+preset.name+".api_key", preset.keyKey, cfg.Indexers[i].APIKey)
				cfg.Indexers[i].APIKey = value
			}
		}
	}
}

// envFields maps every environment variable that overrides a fixed service
// field to the field itself and the dotted config.toml key it edits.
func envFields(cfg *Config) []struct {
	name string
	key  string
	dst  *string
} {
	return []struct {
		name string
		key  string
		dst  *string
	}{
		{"ABOOKLINK_URL", "sources.abooklink.url", &cfg.AbookURL},
		{"ABOOKLINK_API_KEY", "sources.abooklink.api_key", &cfg.AbookAPIKey},
		{"NZBKING_USERNAME", "sources.nzbking.username", &cfg.NZBKingUsername},
		{"NZBKING_PASSWORD", "sources.nzbking.password", &cfg.NZBKingPassword},
		{"EASYNEWS_USERNAME", "sources.easynews.username", &cfg.EasyNewsUsername},
		{"EASYNEWS_PASSWORD", "sources.easynews.password", &cfg.EasyNewsPassword},
		{"AUDIOBOOKBAY_URL", "sources.audiobookbay.url", &cfg.BayURL},
		{"AUDIOBOOKBAY_USERNAME", "sources.audiobookbay.username", &cfg.BayUsername},
		{"AUDIOBOOKBAY_PASSWORD", "sources.audiobookbay.password", &cfg.BayPassword},
		{"QBITTORRENT_URL", "downloaders.qbittorrent.url", &cfg.QBittorrentURL},
		{"QBITTORRENT_USERNAME", "downloaders.qbittorrent.username", &cfg.QBittorrentUsername},
		{"QBITTORRENT_PASSWORD", "downloaders.qbittorrent.password", &cfg.QBittorrentPassword},
		{"QBITTORRENT_CATEGORY", "downloaders.qbittorrent.category", &cfg.QBittorrentCategory},
		{"QBITTORRENT_PATH_ROOT", "downloaders.qbittorrent.path_root", &cfg.QBittorrentPathRoot},
		{"SABNZBD_URL", "downloaders.sabnzbd.url", &cfg.SABnzbdURL},
		{"SABNZBD_API_KEY", "downloaders.sabnzbd.api_key", &cfg.SABnzbdAPIKey},
		{"SABNZBD_USERNAME", "downloaders.sabnzbd.username", &cfg.SABnzbdUsername},
		{"SABNZBD_PASSWORD", "downloaders.sabnzbd.password", &cfg.SABnzbdPassword},
		{"SABNZBD_CATEGORY", "downloaders.sabnzbd.category", &cfg.SABnzbdCategory},
		{"SABNZBD_PATH_ROOT", "downloaders.sabnzbd.path_root", &cfg.SABnzbdPathRoot},
		{"AUDIOBOOKSHELF_URL", "library.audiobookshelf.url", &cfg.AudiobookshelfURL},
		{"AUDIOBOOKSHELF_API_KEY", "library.audiobookshelf.api_key", &cfg.AudiobookshelfAPIKey},
		{"AUDIOBOOKSHELF_LIBRARY_ID", "library.audiobookshelf.library_id", &cfg.AudiobookshelfLibraryID},
		{"AUDIOBOOKSHELF_PATH_ROOT", "library.audiobookshelf.path_root", &cfg.AudiobookshelfPathRoot},
	}
}

// envKeyOf gives the dotted config.toml key every environment variable Yorkie
// reads overrides. It serves the .env reader, where the "file value" of an
// override is the variable the file itself held.
var envKeyOf = func() map[string]string {
	m := map[string]string{"YORKIE_COVER_PROTOCOL": "display.covers"}
	for _, f := range envFields(&Config{}) {
		m[f.name] = f.key
	}
	for _, preset := range indexerEnv {
		m[preset.urlKey] = "indexers." + preset.name + ".url"
		m[preset.keyKey] = "indexers." + preset.name + ".api_key"
	}
	return m
}()

// record marks the dotted key as overridden by the environment variable name,
// keeping the value the field held before the override.
func (c *Config) record(key, name, fileValue string) {
	if c.EnvOverrides == nil {
		c.EnvOverrides = make(map[string]EnvOverride)
	}
	c.EnvOverrides[key] = EnvOverride{Var: name, FileValue: fileValue}
}

// forFile returns c as the file must hold it: every field the process
// environment overrides is wound back to the value the file itself had, so a
// save never writes an environment value into config.toml. Without overrides
// it returns c unchanged.
func (c *Config) forFile() *Config {
	if len(c.EnvOverrides) == 0 {
		return c
	}
	out := *c
	out.Indexers = slices.Clone(c.Indexers)
	for _, f := range envFields(&out) {
		if o, ok := c.EnvOverrides[f.key]; ok {
			*f.dst = o.FileValue
		}
	}
	if o, ok := c.EnvOverrides["display.covers"]; ok {
		out.CoverProtocol = CoverProtocol(o.FileValue)
	}
	for i := range out.Indexers {
		if o, ok := c.EnvOverrides["indexers."+out.Indexers[i].Name+".url"]; ok {
			out.Indexers[i].URL = o.FileValue
		}
		if o, ok := c.EnvOverrides["indexers."+out.Indexers[i].Name+".api_key"]; ok {
			out.Indexers[i].APIKey = o.FileValue
		}
	}
	return &out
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

// Normalised returns a deep copy of c with the same defaults Save fills in,
// so callers can hand services the very shape that reaches the file.
func Normalised(c *Config) *Config {
	if c == nil {
		return nil
	}
	out := *c
	out.Indexers = make([]Indexer, len(c.Indexers))
	for i, ix := range c.Indexers {
		ix.Categories = slices.Clone(ix.Categories)
		out.Indexers[i] = ix
	}
	out.Theme.Sources = maps.Clone(c.Theme.Sources)
	out.EnvOverrides = maps.Clone(c.EnvOverrides)
	out.normalise()
	return &out
}

func (c *Config) Redacted() string {
	lines := []string{
		fmt.Sprintf("abook.link configured=%t", c.AbookEnabled()),
		fmt.Sprintf("NZBKing configured=%t", c.NZBKingEnabled()),
		fmt.Sprintf("EasyNews configured=%t", c.EasyNewsEnabled()),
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
