package config

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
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
	QBittorrentCategory                                              string
	SABnzbdURL, SABnzbdAPIKey, SABnzbdUsername, SABnzbdPassword      string
	SABnzbdCategory                                                  string
	AltHUBURL, AltHUBAPIKey, NZBgeekURL, NZBgeekAPIKey               string
	DOGnzbURL, DOGnzbAPIKey                                          string
	AudiobookshelfURL, AudiobookshelfAPIKey, AudiobookshelfLibraryID string
	QBittorrentPathRoot, SABnzbdPathRoot, AudiobookshelfPathRoot     string
	CoverProtocol                                                    CoverProtocol
	EnvFile, DatabasePath, CoverCache                                string
}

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

func Load(path string) (*Config, error) {
	explicit := path != ""
	if !explicit {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, errors.New("cannot determine the user configuration directory; specify --env-file")
		}
		path = filepath.Join(dir, "yorkie", ".env")
	}
	data, err := os.ReadFile(path)
	if err != nil && (explicit || !errors.Is(err, os.ErrNotExist)) {
		return nil, fmt.Errorf("read configuration: %w", err)
	}
	values, err := parseEnv(string(data))
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			values[key] = value
		}
	}
	cfg, err := decode(values)
	if err != nil {
		return nil, err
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
	cfg.EnvFile = path
	cfg.DatabasePath = filepath.Join(dataDir, "yorkie", "yorkie.db")
	cfg.CoverCache = filepath.Join(cacheDir, "yorkie", "covers")
	return cfg, nil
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

func decode(v map[string]string) (*Config, error) {
	for _, key := range []string{"ABOOKLINK_URL", "AUDIOBOOKBAY_URL", "QBITTORRENT_URL", "SABNZBD_URL", "AUDIOBOOKSHELF_URL", "ALTHUB_URL", "NZBGEEK_URL", "DOGNZB_URL"} {
		if v[key] == "" {
			continue
		}
		u, err := url.Parse(v[key])
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
			u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(v[key], "#") {
			return nil, fmt.Errorf("%s must be an absolute HTTP(S) endpoint without credentials, query, or fragment", key)
		}
	}
	for _, service := range []string{"ABOOKLINK", "AUDIOBOOKBAY", "QBITTORRENT", "SABNZBD"} {
		if (v[service+"_USERNAME"] == "") != (v[service+"_PASSWORD"] == "") {
			return nil, fmt.Errorf("%s requires both username and password when using credentials", service)
		}
	}
	for _, service := range []string{"AUDIOBOOKSHELF", "ALTHUB", "NZBGEEK", "DOGNZB"} {
		if (v[service+"_URL"] == "") != (v[service+"_API_KEY"] == "") {
			return nil, fmt.Errorf("%s_URL and %s_API_KEY must be set together", service, service)
		}
	}
	for _, key := range []string{"QBITTORRENT_PATH_ROOT", "SABNZBD_PATH_ROOT", "AUDIOBOOKSHELF_PATH_ROOT"} {
		if value := v[key]; value != "" && (!path.IsAbs(value) || strings.ContainsRune(value, 0)) {
			return nil, fmt.Errorf("%s must be an absolute server-side path", key)
		}
	}
	if (v["QBITTORRENT_PATH_ROOT"] != "" || v["SABNZBD_PATH_ROOT"] != "") && v["AUDIOBOOKSHELF_PATH_ROOT"] == "" {
		return nil, errors.New("path translation requires AUDIOBOOKSHELF_PATH_ROOT")
	}
	protocol := CoverProtocol(v["YORKIE_COVER_PROTOCOL"])
	switch protocol {
	case "":
		protocol = CoverAuto
	case CoverAuto, CoverKitty, CoverNone:
	default:
		return nil, errors.New("YORKIE_COVER_PROTOCOL must be auto, kitty, or none")
	}

	cfg := &Config{
		AbookURL: v["ABOOKLINK_URL"], AbookUsername: v["ABOOKLINK_USERNAME"], AbookPassword: v["ABOOKLINK_PASSWORD"],
		BayURL: v["AUDIOBOOKBAY_URL"], BayUsername: v["AUDIOBOOKBAY_USERNAME"], BayPassword: v["AUDIOBOOKBAY_PASSWORD"],
		QBittorrentURL: v["QBITTORRENT_URL"], QBittorrentUsername: v["QBITTORRENT_USERNAME"], QBittorrentPassword: v["QBITTORRENT_PASSWORD"],
		QBittorrentCategory: v["QBITTORRENT_CATEGORY"],
		SABnzbdURL:          v["SABNZBD_URL"], SABnzbdAPIKey: v["SABNZBD_API_KEY"],
		SABnzbdUsername: v["SABNZBD_USERNAME"], SABnzbdPassword: v["SABNZBD_PASSWORD"],
		SABnzbdCategory: v["SABNZBD_CATEGORY"], CoverProtocol: protocol,
		AudiobookshelfURL: v["AUDIOBOOKSHELF_URL"], AudiobookshelfAPIKey: v["AUDIOBOOKSHELF_API_KEY"],
		AudiobookshelfLibraryID: v["AUDIOBOOKSHELF_LIBRARY_ID"], AudiobookshelfPathRoot: v["AUDIOBOOKSHELF_PATH_ROOT"],
		QBittorrentPathRoot: v["QBITTORRENT_PATH_ROOT"], SABnzbdPathRoot: v["SABNZBD_PATH_ROOT"],
		AltHUBURL: v["ALTHUB_URL"], AltHUBAPIKey: v["ALTHUB_API_KEY"], NZBgeekURL: v["NZBGEEK_URL"], NZBgeekAPIKey: v["NZBGEEK_API_KEY"],
		DOGnzbURL: v["DOGNZB_URL"], DOGnzbAPIKey: v["DOGNZB_API_KEY"],
	}
	if cfg.QBittorrentCategory == "" {
		cfg.QBittorrentCategory = "AUDIOBOOK"
	}
	if cfg.SABnzbdCategory == "" {
		cfg.SABnzbdCategory = "audio"
	}
	return cfg, nil
}

func (c *Config) Redacted() string {
	return fmt.Sprintf("abook.link configured=%t\nAudioBookBay configured=%t\naltHUB configured=%t\nNZBgeek configured=%t\nDOGnzb configured=%t\nqBittorrent configured=%t category=%+q\nSABnzbd configured=%t category=%+q\nAudiobookshelf configured=%t\nCover protocol=%s",
		c.AbookURL != "", c.BayURL != "", c.AltHUBURL != "", c.NZBgeekURL != "", c.DOGnzbURL != "", c.QBittorrentURL != "", c.QBittorrentCategory,
		c.SABnzbdURL != "", c.SABnzbdCategory, c.AudiobookshelfURL != "", c.CoverProtocol)
}
