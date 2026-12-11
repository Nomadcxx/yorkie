package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// legacyEnvFixture is the labelled unprefixed layout shipped before
// KEY=value files: sections pick the service, URL/user/pass/API/category are
// its fields, and anything Audiobookshelf does not use is dropped.
const legacyEnvFixture = "SOURCES:\nAudioBookBay:\nURL=https://bay.invalid\n\nabook.link:\nURL=https://forum.invalid/book\nuser=book\npass=forum#literal\n\nSERVERS:\nAudiobookshelf:\nURL=https://shelf.invalid\nAPI=shelf-secret\nuser=legacy-shelf-user\npass=legacy-shelf-password\n\nSABnzbd:\nURL=https://news.invalid\nAPI=api-secret\nuser=proxy\npass=proxy#$literal\ncategory=audio-test\n\nqBittorrent:\nURL=https://qbit.invalid\n"

// clearEnv removes every environment override so a test sees only the file.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, key := range keys {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

// exampleTOML is the spec's schema with fake values.
const exampleTOML = `
[sources.abooklink]
url = "https://abook.link/book/"
username = ""
password = ""

[sources.audiobookbay]
url = "https://audiobookbay.lu/"
username = "reader"
password = "forum#literal"

[[indexers]]
name = "althub"
label = "altHUB"
url = "https://api.althub.co.za"
api_key = "indexer-secret"
categories = [3030]
colour = 185

[downloaders.qbittorrent]
url = "http://localhost:8085"
username = ""
password = ""
category = "AUDIOBOOK"
path_root = ""

[downloaders.sabnzbd]
url = "http://localhost:9999"
api_key = "saber-secret"
username = "proxy"
password = "proxy#$literal"
category = "audio"
path_root = ""

[library.audiobookshelf]
url = "http://127.0.0.1:13378"
api_key = "shelf-secret"
library_id = ""
path_root = ""

[display]
covers = "auto"

[theme]
list = [80, 66]
details = [141, 97]
accent = 80
header = 73
label = 140
title = 183
good = 114
warn = 179
bad = 203

[theme.sources]
audiobookbay = 215
abooklink = 111

[keys]
search = "/"
download = "d"
open_source = "o"
open_cover = "c"
refresh = "r"
pause = "p"
resume = "u"
filter_backend = "b"
filter_state = "s"
quit = "q"
`

func TestLoadTOML(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	clearEnv(t)
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(exampleTOML), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Exists || cfg.Path != path {
		t.Fatal("file not marked present or path wrong")
	}
	if cfg.SABnzbdCategory != "audio" || cfg.QBittorrentCategory != "AUDIOBOOK" {
		t.Fatal("categories wrong")
	}
	if cfg.AbookURL != "https://abook.link/book/" || cfg.BayPassword != "forum#literal" || cfg.SABnzbdPassword != "proxy#$literal" {
		t.Fatal("file values changed")
	}
	if cfg.AudiobookshelfURL != "http://127.0.0.1:13378" || cfg.AudiobookshelfAPIKey != "shelf-secret" {
		t.Fatal("library values wrong")
	}
	if len(cfg.Indexers) != 1 {
		t.Fatalf("indexers = %d entries, want 1", len(cfg.Indexers))
	}
	ix := cfg.Indexers[0]
	if ix.Name != "althub" || ix.Label != "altHUB" || ix.URL != "https://api.althub.co.za" || ix.Colour != "185" || !slices.Equal(ix.Categories, []int{3030}) {
		t.Fatal("indexer entry wrong")
	}
	if cfg.Theme.List != [2]Colour{"80", "66"} || cfg.Theme.Details != [2]Colour{"141", "97"} || cfg.Theme.Accent != "80" || cfg.Theme.Bad != "203" {
		t.Fatal("theme colours wrong")
	}
	if cfg.Theme.Sources["audiobookbay"] != "215" || cfg.Theme.Sources["dognzb"] != "149" {
		t.Fatal("theme sources not merged with defaults")
	}
	if cfg.Keys.Download != "d" || cfg.Keys.Search != "/" || cfg.Keys.FilterState != "s" {
		t.Fatal("keys wrong")
	}
	if cfg.CoverProtocol != CoverAuto {
		t.Fatal("cover protocol wrong")
	}
	if !strings.Contains(cfg.Redacted(), "altHUB configured=true") {
		t.Fatal("redacted output lacks the indexer")
	}
	for _, secret := range []string{"indexer-secret", "saber-secret", "proxy#$literal", "forum#literal", "shelf-secret", "althub.co.za"} {
		if strings.Contains(cfg.Redacted(), secret) {
			t.Fatal("redacted output exposed a sensitive value")
		}
	}
}

func TestLoadDefaultsWhenMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Exists {
		t.Fatal("missing file reported as present")
	}
	if cfg.Path != filepath.Join(dir, "yorkie", "config.toml") {
		t.Fatal("default path wrong")
	}
	if cfg.QBittorrentCategory != "AUDIOBOOK" || cfg.SABnzbdCategory != "audio" || cfg.CoverProtocol != CoverAuto {
		t.Fatal("missing defaults")
	}
	if len(cfg.Indexers) != 0 {
		t.Fatal("defaults carry indexers")
	}
	want := Theme{
		List: [2]Colour{"80", "66"}, Details: [2]Colour{"141", "97"},
		Accent: "80", Header: "73", Label: "140", Title: "183", Good: "114", Warn: "179", Bad: "203",
		Sources: map[string]Colour{"audiobookbay": "215", "abooklink": "111", "althub": "185", "nzbgeek": "211", "dognzb": "149"},
	}
	if cfg.Theme.List != want.List || cfg.Theme.Details != want.Details || cfg.Theme.Accent != want.Accent || cfg.Theme.Header != want.Header ||
		cfg.Theme.Label != want.Label || cfg.Theme.Title != want.Title || cfg.Theme.Good != want.Good || cfg.Theme.Warn != want.Warn || cfg.Theme.Bad != want.Bad {
		t.Fatal("theme defaults wrong")
	}
	if len(cfg.Theme.Sources) != len(want.Sources) {
		t.Fatalf("source colour count %d", len(cfg.Theme.Sources))
	}
	for name, colour := range want.Sources {
		if cfg.Theme.Sources[name] != colour {
			t.Fatalf("source %s colour default wrong", name)
		}
	}
	wantKeys := Keys{Search: "/", Download: "d", OpenSource: "o", OpenCover: "c", Refresh: "r", Pause: "p", Resume: "u", FilterBackend: "b", FilterState: "s", Quit: "q"}
	if cfg.Keys != wantKeys {
		t.Fatal("key defaults wrong")
	}
	if cfg.DatabasePath != filepath.Join(dir, "yorkie", "yorkie.db") || cfg.CoverCache != filepath.Join(dir, "yorkie", "covers") {
		t.Fatal("incorrect XDG paths")
	}
}

func indexerFrag(name, label string) string {
	return "[[indexers]]\nname = \"" + name + "\"\nlabel = \"" + label + "\"\nurl = \"https://api.indexer.invalid\"\napi_key = \"ix-secret\"\ncolour = 211\n"
}

func TestValidationRules(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	clearEnv(t)
	tests := []struct{ fragment, key string }{
		{"[downloaders.sabnzbd]\nurl = \"ftp://news.invalid\"\n", "downloaders.sabnzbd.url"},
		{"[downloaders.sabnzbd]\nurl = \"https://sab.invalid\"\n", "downloaders.sabnzbd.api_key"},
		{"[downloaders.qbittorrent]\nusername = \"admin\"\n", "downloaders.qbittorrent"},
		{"[library.audiobookshelf]\nurl = \"https://shelf.invalid\"\n", "library.audiobookshelf"},
		{"[downloaders.sabnzbd]\npath_root = \"media\"\n", "downloaders.sabnzbd.path_root"},
		{"[downloaders.qbittorrent]\npath_root = \"/dl\"\n", "library.audiobookshelf.path_root"},
		{"[display]\ncovers = \"sixel\"\n", "display.covers"},
		{indexerFrag("Bad Name", "altHUB"), "indexers[0].name"},
		{indexerFrag("althub", "A") + indexerFrag("althub", "B"), "indexers[1].name"},
		{indexerFrag("abooklink", "abook"), "indexers[0].name"},
		{"[theme]\naccent = \"300\"\n", "theme.accent"},
		{"[keys]\ndownload = \"o\"\n", "keys.download"},
		{"[keys]\nquit = \"y\"\n", "keys.quit"},
		{"[keys]\nrefresh = \"C\"\n", "keys.refresh"},
	}
	for _, tt := range tests {
		path := filepath.Join(dir, "config.toml")
		body := "[sources.audiobookbay]\nusername = \"reader\"\npassword = \"s3cret-value\"\n" + tt.fragment
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(path)
		if err == nil {
			t.Errorf("%s: accepted", tt.key)
			continue
		}
		if strings.Contains(err.Error(), "s3cret-value") || strings.Contains(err.Error(), "ix-secret") {
			t.Fatal("error exposed a secret")
		}
		if !strings.Contains(err.Error(), tt.key) {
			t.Errorf("%s: error does not name the key: %v", tt.key, err)
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("error does not name the file: %v", err)
		}
		if !strings.Contains(err.Error(), "config.toml.bak") {
			t.Errorf("%s: error lacks the backup hint: %v", tt.key, err)
		}
	}
}

func TestSyntaxErrorHidesValue(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	clearEnv(t)
	tests := []struct {
		name, body string
		wants      []string
	}{
		{"syntax", "[sources.audiobookbay]\nurl = \"https://audiobookbay.lu/\"\npassword = s3cretvalue\n",
			[]string{"line 3", "sources.audiobookbay.password"}},
		{"type", "[[indexers]]\nname = \"custom\"\nurl = \"https://api.custom.invalid\"\napi_key = \"k\"\ncategories = \"not-a-list\"\n",
			[]string{"line ", "indexers", "categories"}},
	}
	for _, tt := range tests {
		path := filepath.Join(dir, "config.toml")
		if err := os.WriteFile(path, []byte(tt.body), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(path)
		if err == nil {
			t.Fatalf("%s: accepted", tt.name)
		}
		for _, want := range append(tt.wants, path, "config.toml.bak") {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error lacks %q: %v", tt.name, want, err)
			}
		}
		if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), `"s"`) || strings.Contains(err.Error(), "not-a-list") {
			t.Errorf("%s: error exposes a file value: %v", tt.name, err)
		}
	}
}

func TestUnknownKeyNamesFileAndKey(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	clearEnv(t)
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[downloaders.sabnzbd]\napi_kye = \"s3cret-value\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil {
		t.Fatal("unknown key accepted")
	}
	for _, want := range []string{path, "downloaders.sabnzbd.api_kye", "config.toml.bak"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "s3cret-value") {
		t.Fatal("error exposed a secret")
	}
}

func TestEnvironmentOverridesFixedServices(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	clearEnv(t)
	path := filepath.Join(dir, "config.toml")
	body := "[downloaders.sabnzbd]\nurl = \"http://sab.invalid\"\napi_key = \"file-key\"\n\n[[indexers]]\nname = \"althub\"\nurl = \"https://api.file.althub.invalid\"\napi_key = \"file-althub-key\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SABnzbdAPIKey != "file-key" || cfg.Indexers[0].URL != "https://api.file.althub.invalid" {
		t.Fatal("file values overridden without environment")
	}
	t.Setenv("SABNZBD_URL", "http://sab.invalid")
	t.Setenv("SABNZBD_API_KEY", "env-key")
	t.Setenv("ALTHUB_URL", "https://api.env.althub.invalid")
	t.Setenv("ALTHUB_API_KEY", "env-althub-key")
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SABnzbdAPIKey != "env-key" {
		t.Fatal("environment did not override the fixed service")
	}
	if cfg.Indexers[0].URL != "https://api.env.althub.invalid" || cfg.Indexers[0].APIKey != "env-althub-key" {
		t.Fatal("environment did not override the named indexer")
	}
	other := filepath.Join(dir, "other.toml")
	if err := os.WriteFile(other, []byte("[[indexers]]\nname = \"nzbgeek\"\nurl = \"https://api.file.nzbgeek.invalid\"\napi_key = \"geek-key\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(other)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Indexers) != 1 || cfg.Indexers[0].Name != "nzbgeek" || cfg.Indexers[0].URL != "https://api.file.nzbgeek.invalid" {
		t.Fatal("ALTHUB_* touched a file without that indexer")
	}
}

func TestDirs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	configDir, dataDir, cacheDir, err := Dirs()
	if err != nil {
		t.Fatal(err)
	}
	if configDir != filepath.Join(dir, "config", "yorkie") || dataDir != filepath.Join(dir, "data", "yorkie") || cacheDir != filepath.Join(dir, "cache", "yorkie") {
		t.Fatalf("Dirs = %q %q %q, want the XDG directories with yorkie", configDir, dataDir, cacheDir)
	}

	// Unset or relative variables fall back to the home directory on every
	// platform, including the cache: XDG rules, not ~/Library/Caches.
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, "")
	}
	t.Setenv("HOME", "/h")
	t.Setenv("USERPROFILE", "/h") // the home directory on Windows
	configDir, dataDir, cacheDir, err = Dirs()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ got, want string }{
		{configDir, filepath.FromSlash("/h/.config/yorkie")},
		{dataDir, filepath.FromSlash("/h/.local/share/yorkie")},
		{cacheDir, filepath.FromSlash("/h/.cache/yorkie")},
	} {
		if tt.got != tt.want {
			t.Errorf("Dir = %q, want %q", tt.got, tt.want)
		}
	}
	t.Setenv("XDG_CACHE_HOME", "relative")
	if _, _, cacheDir, err := Dirs(); err != nil || cacheDir != filepath.FromSlash("/h/.cache/yorkie") {
		t.Errorf("relative XDG_CACHE_HOME = %q, err %v; want the home fallback", cacheDir, err)
	}
}

func TestDefaultPathIgnoresLibraryOnDarwin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/h")
	t.Setenv("USERPROFILE", "/h") // the home directory on Windows
	got, err := DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.FromSlash("/h/.config/yorkie/config.toml"); got != want {
		t.Fatalf("DefaultPath = %q, want %q", got, want)
	}
}

func TestDefaultPathErrorPointsAtConfigFlag(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "") // the home directory on Windows
	_, err := DefaultPath()
	if err == nil {
		t.Fatal("DefaultPath accepted a homeless environment")
	}
	if !strings.Contains(err.Error(), "--config") || strings.Contains(err.Error(), "--env-file") {
		t.Errorf("error should point at --config: %v", err)
	}
}

func TestColourRGB(t *testing.T) {
	for _, tt := range []struct {
		colour Colour
		want   [3]uint8
	}{
		{"0", [3]uint8{0, 0, 0}},
		{"1", [3]uint8{128, 0, 0}},
		{"8", [3]uint8{128, 128, 128}},
		{"15", [3]uint8{255, 255, 255}},
		{"16", [3]uint8{0, 0, 0}},
		{"80", [3]uint8{95, 215, 215}},
		{"111", [3]uint8{135, 175, 255}},
		{"114", [3]uint8{135, 215, 135}},
		{"141", [3]uint8{175, 135, 255}},
		{"149", [3]uint8{175, 215, 95}},
		{"185", [3]uint8{215, 215, 95}},
		{"211", [3]uint8{255, 135, 175}},
		{"231", [3]uint8{255, 255, 255}},
		{"232", [3]uint8{8, 8, 8}},
		{"255", [3]uint8{238, 238, 238}},
		{"#00ff88", [3]uint8{0, 255, 136}},
		{"#D7AF5F", [3]uint8{215, 175, 95}},
	} {
		if got, err := tt.colour.RGB(); err != nil || got != tt.want {
			t.Errorf("RGB(%q) = %v, %v; want %v", tt.colour, got, err, tt.want)
		}
	}
	for _, bad := range []Colour{"", "300", "-4", "256", "1e2", "#12345", "#ff00gg", "auto"} {
		if _, err := bad.RGB(); err == nil {
			t.Errorf("RGB(%q) accepted", bad)
		}
	}
}

func TestConfiguration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	for _, key := range keys {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load("")
	if err != nil || cfg.QBittorrentCategory != "AUDIOBOOK" || cfg.SABnzbdCategory != "audio" || cfg.CoverProtocol != CoverAuto {
		t.Fatal("missing defaults or configuration failed")
	}
	if cfg.DatabasePath != filepath.Join(dir, "yorkie", "yorkie.db") || cfg.CoverCache != filepath.Join(dir, "yorkie", "covers") {
		t.Fatal("incorrect XDG paths")
	}

	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte(legacyEnvFixture), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AudiobookshelfURL != "https://shelf.invalid" || cfg.AudiobookshelfAPIKey != "shelf-secret" {
		t.Fatal("the legacy Audiobookshelf API configuration was lost")
	}
	if cfg.AbookURL != "https://forum.invalid/book" || cfg.BayURL != "https://bay.invalid" || cfg.QBittorrentURL != "https://qbit.invalid" {
		t.Fatal("legacy service URLs changed")
	}
	if cfg.AbookAPIKey != "" || cfg.SABnzbdPassword != "proxy#$literal" || cfg.SABnzbdAPIKey != "api-secret" || cfg.SABnzbdCategory != "audio-test" {
		t.Fatal("credential values changed")
	}
	if len(cfg.Indexers) != 0 {
		t.Fatal("a legacy file without indexer sections grew indexers")
	}

	tomlPath := filepath.Join(dir, "config.toml")
	body := "[downloaders.qbittorrent]\nurl = \"https://qbit.invalid\"\n\n[downloaders.sabnzbd]\nurl = \"https://news.invalid\"\napi_key = \"api-secret\"\nusername = \"proxy\"\npassword = \"proxy#$literal\"\ncategory = \"audio-test\"\n"
	if err := os.WriteFile(tomlPath, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QBITTORRENT_CATEGORY", "BOOKS")
	cfg, err = Load(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.QBittorrentCategory != "BOOKS" || cfg.SABnzbdCategory != "audio-test" {
		t.Fatal("invalid category override")
	}
	for _, secret := range []string{"forum#literal", "proxy#$literal", "api-secret", "qbit.invalid", "shelf-secret", "shelf.invalid"} {
		if strings.Contains(cfg.Redacted(), secret) {
			t.Fatal("configuration output exposed a sensitive value")
		}
	}
	t.Setenv("QBITTORRENT_URL", "https://user:endpoint-secret@qbit.invalid/?token=endpoint-secret")
	if _, err := Load(tomlPath); err == nil || strings.Contains(err.Error(), "endpoint-secret") {
		t.Fatal("invalid endpoint accepted or exposed")
	}
	t.Setenv("QBITTORRENT_URL", "https://qbit.invalid")
	t.Setenv("QBITTORRENT_PATH_ROOT", "/downloader")
	if _, err := Load(tomlPath); err == nil {
		t.Fatal("path translation accepted a missing Audiobookshelf root")
	}
	t.Setenv("AUDIOBOOKSHELF_PATH_ROOT", "/library")
	if _, err := Load(tomlPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YORKIE_COVER_PROTOCOL", "bad")
	if _, err := Load(tomlPath); err == nil {
		t.Fatal("invalid cover protocol accepted")
	}
}

// envLoad writes values to a private .env file and reads it back.
func envLoad(t *testing.T, values map[string]string) (*Config, error) {
	t.Helper()
	var body strings.Builder
	for _, key := range keys {
		if value, ok := values[key]; ok {
			fmt.Fprintf(&body, "%s=%s\n", key, value)
		}
	}
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(body.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return LoadEnv(path)
}

func TestIndexerConfiguration(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	cfg, err := envLoad(t, map[string]string{
		"ALTHUB_URL": "https://api.althub.co.za", "ALTHUB_API_KEY": "k1",
		"NZBGEEK_URL": "https://api.nzbgeek.info", "NZBGEEK_API_KEY": "k2",
		"DOGNZB_URL": "https://api.dognzb.cr", "DOGNZB_API_KEY": "k3",
	})
	want := []Indexer{
		{Name: "althub", Label: "altHUB", URL: "https://api.althub.co.za", APIKey: "k1", Categories: []int{3030}, Colour: "185"},
		{Name: "nzbgeek", Label: "NZBgeek", URL: "https://api.nzbgeek.info", APIKey: "k2", Categories: []int{3030}, Colour: "211"},
		{Name: "dognzb", Label: "DOGnzb", URL: "https://api.dognzb.cr", APIKey: "k3", Categories: []int{3030}, Colour: "149"},
	}
	if err != nil || len(cfg.Indexers) != len(want) {
		t.Fatalf("indexers = %d entries, err %v", len(cfg.Indexers), err)
	}
	for i, w := range want {
		got := cfg.Indexers[i]
		if got.Name != w.Name || got.Label != w.Label || got.URL != w.URL || got.APIKey != w.APIKey || got.Colour != w.Colour || !slices.Equal(got.Categories, w.Categories) {
			t.Errorf("indexer %d differs from the expected entry", i)
		}
	}
	if strings.Contains(cfg.Redacted(), "k1") || !strings.Contains(cfg.Redacted(), "altHUB configured=true") || !strings.Contains(cfg.Redacted(), "NZBgeek configured=true") || !strings.Contains(cfg.Redacted(), "DOGnzb configured=true") {
		t.Fatal("redacted: indexer lines wrong")
	}
	for _, bad := range []struct {
		name   string
		values map[string]string
		wants  []string
	}{
		{"althub without api key", map[string]string{"ALTHUB_URL": "https://api.althub.co.za"}, []string{"ALTHUB_URL", "ALTHUB_API_KEY"}},
		{"nzbgeek without url", map[string]string{"NZBGEEK_API_KEY": "k2"}, []string{"NZBGEEK_URL", "NZBGEEK_API_KEY"}},
		{"dognzb without api key", map[string]string{"DOGNZB_URL": "https://api.dognzb.cr"}, []string{"DOGNZB_URL", "DOGNZB_API_KEY"}},
		{"nzbgeek url carries the key", map[string]string{"NZBGEEK_URL": "https://api.nzbgeek.info/api?apikey=k2", "NZBGEEK_API_KEY": "k2"}, []string{"NZBGEEK_URL"}},
	} {
		_, err := envLoad(t, bad.values)
		if err == nil {
			t.Errorf("%s: accepted", bad.name)
			continue
		}
		for _, name := range bad.wants {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("%s: error does not name %s: %v", bad.name, name, err)
			}
		}
		if strings.Contains(err.Error(), "k2") {
			t.Errorf("%s: error exposed a value: %v", bad.name, err)
		}
	}
}

func TestLoadAcceptsLegacyAbookLogin(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	path := filepath.Join(dir, "config.toml")
	body := "[sources.abooklink]\nurl = \"https://abook.link/book/\"\nusername = \"u\"\npassword = \"legacy-secret\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load legacy abook.link config: %v", err)
	}
	if cfg.AbookEnabled() {
		t.Fatal("legacy abook.link login without api_key reported enabled")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if strings.Contains(cfg.Redacted(), "abook.link configured=true") {
		t.Fatalf("Redacted reported inactive abook.link configured:\n%s", cfg.Redacted())
	}
}

func TestLoadReadsAbookAPIKey(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	path := filepath.Join(dir, "config.toml")
	body := "[sources.abooklink]\nurl = \"https://abook.link/book/\"\nusername = \"u\"\npassword = \"legacy-secret\"\napi_key = \"abook_TESTKEY\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load abook.link api_key: %v", err)
	}
	if !cfg.AbookEnabled() || cfg.AbookAPIKey != "abook_TESTKEY" {
		t.Fatalf("AbookEnabled=%t key=%q", cfg.AbookEnabled(), cfg.AbookAPIKey)
	}
	if !strings.Contains(cfg.Redacted(), "abook.link configured=true") || strings.Contains(cfg.Redacted(), "abook_TESTKEY") {
		t.Fatalf("Redacted wrong:\n%s", cfg.Redacted())
	}
}

func TestAbookAPIKeyMustLookLikeAKey(t *testing.T) {
	cfg := Default()
	cfg.AbookURL = "https://abook.link/"
	cfg.AbookAPIKey = "nope"
	err := cfg.Validate()
	if err == nil {
		t.Fatal("invalid abook.link key accepted")
	}
	if !strings.Contains(err.Error(), "sources.abooklink.api_key") || strings.Contains(err.Error(), "nope") {
		t.Fatalf("Validate error = %v", err)
	}
}
