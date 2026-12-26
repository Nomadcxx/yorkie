package config

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Colour is a terminal colour: an xterm-256 index ("0".."255") or a "#rrggbb"
// hex value. The file may give either spelling, and an integer is normalised
// to its decimal string.
type Colour string

// UnmarshalTOML accepts a bare integer or a string. Values are range-checked
// by Validate, so errors can name the key that carries them.
func (c *Colour) UnmarshalTOML(v any) error {
	switch value := v.(type) {
	case int64:
		*c = Colour(strconv.FormatInt(value, 10))
		return nil
	case string:
		*c = Colour(value)
		return nil
	default:
		return errors.New(`colour must be an integer from 0 to 255 or a "#rrggbb" string`)
	}
}

// RGB is the colour's red, green and blue bytes. Indexes 0 to 15 are xterm's
// system colours, 16 to 231 the 6x6x6 cube and 232 to 255 the grey ramp.
func (c Colour) RGB() ([3]uint8, error) {
	var out [3]uint8
	s := string(c)
	if strings.HasPrefix(s, "#") {
		if len(s) != 7 {
			return out, errors.New(`must be an integer 0-255 or "#rrggbb"`)
		}
		for i := 0; i < 3; i++ {
			// ParseUint takes no sign, spaces or underscores at base 16, so it is the digit check.
			n, err := strconv.ParseUint(s[1+2*i:3+2*i], 16, 8)
			if err != nil {
				return out, errors.New(`must be an integer 0-255 or "#rrggbb"`)
			}
			out[i] = uint8(n)
		}
		return out, nil
	}
	n, err := strconv.ParseUint(s, 10, 8)
	if err != nil {
		return out, errors.New(`must be an integer 0-255 or "#rrggbb"`)
	}
	switch idx := int(n); {
	case idx < 16:
		return systemColours[idx], nil
	case idx < 232:
		idx -= 16
		return [3]uint8{cubeLevels[idx/36], cubeLevels[idx/6%6], cubeLevels[idx%6]}, nil
	default:
		grey := uint8(8 + 10*(idx-232))
		return [3]uint8{grey, grey, grey}, nil
	}
}

// systemColours are xterm's sixteen system colours.
var systemColours = [16][3]uint8{
	{0, 0, 0}, {128, 0, 0}, {0, 128, 0}, {128, 128, 0}, {0, 0, 128}, {128, 0, 128}, {0, 128, 128}, {192, 192, 192},
	{128, 128, 128}, {255, 0, 0}, {0, 255, 0}, {255, 255, 0}, {0, 0, 255}, {255, 0, 255}, {0, 255, 255}, {255, 255, 255},
}

// cubeLevels are the six intensities of the 6x6x6 colour cube.
var cubeLevels = [6]uint8{0, 95, 135, 175, 215, 255}

// Indexer is a Newznab server. Name is stored with every result, so renaming
// would orphan history; Settings changes the label, never the name.
type Indexer struct {
	Name       string `toml:"name"`
	Label      string `toml:"label"`
	URL        string `toml:"url"`
	APIKey     string `toml:"api_key"`
	Categories []int  `toml:"categories"`
	Colour     Colour `toml:"colour"`
}

// Theme is Yorkie's palette. List and Details carry the focused and unfocused
// border colours of the two panels. Sources colours a source's label and
// empty means "pick the next from the rotation" for a user indexer.
type Theme struct {
	List    [2]Colour         `toml:"list"`
	Details [2]Colour         `toml:"details"`
	Accent  Colour            `toml:"accent"`
	Header  Colour            `toml:"header"`
	Label   Colour            `toml:"label"`
	Title   Colour            `toml:"title"`
	Good    Colour            `toml:"good"`
	Warn    Colour            `toml:"warn"`
	Bad     Colour            `toml:"bad"`
	Sources map[string]Colour `toml:"sources"`
}

// Keys are the rebindable actions; navigation and confirmation stay fixed.
// Bindings use the spelling of Bubble Tea's KeyPressMsg.String().
type Keys struct {
	Search        string `toml:"search"`
	Download      string `toml:"download"`
	OpenSource    string `toml:"open_source"`
	OpenCover     string `toml:"open_cover"`
	Refresh       string `toml:"refresh"`
	Pause         string `toml:"pause"`
	Resume        string `toml:"resume"`
	FilterBackend string `toml:"filter_backend"`
	FilterState   string `toml:"filter_state"`
	Quit          string `toml:"quit"`
}

// CoverAlias is the upper-case spelling of a lower-case open_cover key: with
// the default c, C opens the cover too. It is empty when open_cover binds
// anything else. No other action may claim it.
func (k Keys) CoverAlias() string {
	r := []rune(k.OpenCover)
	if len(r) != 1 || r[0] < 'a' || r[0] > 'z' {
		return ""
	}
	return strings.ToUpper(k.OpenCover)
}

// FixedKeys can never be rebound: navigation, panel switching and the
// confirmation of downloads and pause/resume.
var FixedKeys = []string{
	"up", "down", "left", "right", "j", "k", "g", "G", "enter", "esc", "tab", "shift+tab",
	"f1", "f2", "f3", "f4", "f5", "ctrl+c", "ctrl+u", "space", "backspace", "pgup", "pgdown", "home", "end",
	"y", "n",
}

// indexerName is a result source id: short, lower-case, and safe to store.
var indexerName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// defaultCategories is the Newznab audiobook category.
var defaultCategories = []int{3030}

// indexerEnv names the environment overrides of the three preset indexers,
// with the labels and colours today's build-in ones carry. decode gives a
// migrated .env these entries, so stored source names do not change.
var indexerEnv = []struct {
	name   string
	label  string
	urlKey string
	keyKey string
	colour Colour
}{
	{"althub", "altHUB", "ALTHUB_URL", "ALTHUB_API_KEY", "185"},
	{"nzbgeek", "NZBgeek", "NZBGEEK_URL", "NZBGEEK_API_KEY", "211"},
	{"dognzb", "DOGnzb", "DOGNZB_URL", "DOGNZB_API_KEY", "149"},
}

// fileConfig mirrors the tables of config.toml. Defaults live in Default and
// the rules in Validate.
type fileConfig struct {
	Sources     fileSources     `toml:"sources"`
	Indexers    []Indexer       `toml:"indexers"`
	Downloaders fileDownloaders `toml:"downloaders"`
	Library     fileLibrary     `toml:"library"`
	Display     fileDisplay     `toml:"display"`
	Theme       Theme           `toml:"theme"`
	Keys        Keys            `toml:"keys"`
}

// fileService is the url/username/password triple shared by the web sources
// and the two download clients.
type fileService struct {
	URL      string `toml:"url"`
	Username string `toml:"username"`
	Password string `toml:"password"`
}

// fileAbooklink keeps username and password declared so older config.toml
// files still load; both are ignored and dropped on the next Save.
type fileAbooklink struct {
	URL      string `toml:"url"`
	APIKey   string `toml:"api_key"`
	Username string `toml:"username"`
	Password string `toml:"password"`
}

// fileLogin is an account that looks up abook.link releases. It is no source
// of its own, so it has no URL to set.
type fileLogin struct {
	Username string `toml:"username"`
	Password string `toml:"password"`
}

type fileSources struct {
	Abooklink    fileAbooklink `toml:"abooklink"`
	NZBKing      fileLogin     `toml:"nzbking"`
	Easynews     fileLogin     `toml:"easynews"`
	Audiobookbay fileService   `toml:"audiobookbay"`
}

type fileDownloaders struct {
	QBittorrent struct {
		fileService
		Category string `toml:"category"`
		PathRoot string `toml:"path_root"`
	} `toml:"qbittorrent"`
	SABnzbd struct {
		fileService
		APIKey   string `toml:"api_key"`
		Category string `toml:"category"`
		PathRoot string `toml:"path_root"`
	} `toml:"sabnzbd"`
}

type fileLibrary struct {
	Audiobookshelf struct {
		URL       string `toml:"url"`
		APIKey    string `toml:"api_key"`
		LibraryID string `toml:"library_id"`
		PathRoot  string `toml:"path_root"`
	} `toml:"audiobookshelf"`
}

type fileDisplay struct {
	Covers string `toml:"covers"`
}

// Default is a fresh install: today's categories, palette and keys, no
// sources, and indexers only as the file configures them.
func Default() *Config {
	return &Config{
		QBittorrentCategory: "AUDIOBOOK",
		SABnzbdCategory:     "audio",
		CoverProtocol:       CoverAuto,
		Theme:               defaultTheme(),
		Keys:                defaultKeys(),
	}
}

// defaultTheme is today's hard-coded palette, unchanged.
func defaultTheme() Theme {
	return Theme{
		List: [2]Colour{"80", "66"}, Details: [2]Colour{"141", "97"},
		Accent: "80", Header: "73", Label: "140", Title: "183",
		Good: "114", Warn: "179", Bad: "203",
		Sources: map[string]Colour{"audiobookbay": "215", "abooklink": "111", "althub": "185", "nzbgeek": "211", "dognzb": "149"},
	}
}

// defaultKeys is today's set of key hints.
func defaultKeys() Keys {
	return Keys{
		Search: "/", Download: "d", OpenSource: "o", OpenCover: "c", Refresh: "r",
		Pause: "p", Resume: "u", FilterBackend: "b", FilterState: "s", Quit: "q",
	}
}

// AbookEnabled reports whether abook.link has both a URL and an API key.
func (c *Config) AbookEnabled() bool {
	return c.AbookURL != "" && c.AbookAPIKey != ""
}

// NZBKingEnabled reports whether an NZBKing login is set.
func (c *Config) NZBKingEnabled() bool {
	return c.NZBKingUsername != "" && c.NZBKingPassword != ""
}

// EasyNewsEnabled reports whether an EasyNews login is set.
func (c *Config) EasyNewsEnabled() bool {
	return c.EasyNewsUsername != "" && c.EasyNewsPassword != ""
}

// ValidateForSave checks the configuration before writing config.toml.
func (c *Config) ValidateForSave() error {
	return c.Validate()
}

// Validate checks the rules for reading the file format. Errors name the offending
// dotted key, never a value.
func (c *Config) Validate() error {
	for _, e := range []struct{ key, value string }{
		{"sources.abooklink.url", c.AbookURL},
		{"sources.audiobookbay.url", c.BayURL},
		{"downloaders.qbittorrent.url", c.QBittorrentURL},
		{"downloaders.sabnzbd.url", c.SABnzbdURL},
		{"library.audiobookshelf.url", c.AudiobookshelfURL},
	} {
		if err := CheckEndpoint(e.value); err != nil {
			return fmt.Errorf("%s %s", e.key, err)
		}
	}
	if c.AbookAPIKey != "" && !strings.HasPrefix(c.AbookAPIKey, "abook_") {
		return errors.New("sources.abooklink.api_key must start with abook_")
	}
	for _, s := range []struct{ table, username, password string }{
		{"sources.nzbking", c.NZBKingUsername, c.NZBKingPassword},
		{"sources.easynews", c.EasyNewsUsername, c.EasyNewsPassword},
		{"sources.audiobookbay", c.BayUsername, c.BayPassword},
		{"downloaders.qbittorrent", c.QBittorrentUsername, c.QBittorrentPassword},
		{"downloaders.sabnzbd", c.SABnzbdUsername, c.SABnzbdPassword},
	} {
		if (s.username == "") != (s.password == "") {
			return fmt.Errorf("%s requires both username and password when using credentials", s.table)
		}
	}
	for _, p := range []struct{ urlKey, keyKey, url, apiKey string }{
		{"library.audiobookshelf.url", "library.audiobookshelf.api_key", c.AudiobookshelfURL, c.AudiobookshelfAPIKey},
		{"downloaders.sabnzbd.url", "downloaders.sabnzbd.api_key", c.SABnzbdURL, c.SABnzbdAPIKey},
	} {
		if (p.url == "") != (p.apiKey == "") {
			return fmt.Errorf("%s and %s must be set together", p.urlKey, p.keyKey)
		}
	}
	for i, ix := range c.Indexers {
		switch {
		case !indexerName.MatchString(ix.Name):
			return fmt.Errorf("indexers[%d].name must be lower-case letters, digits or dashes, starting with a letter or digit", i)
		case ix.Name == "audiobookbay" || ix.Name == "abooklink":
			return fmt.Errorf("indexers[%d].name is reserved for the built-in sources", i)
		}
		for _, other := range c.Indexers[:i] {
			if other.Name == ix.Name {
				return fmt.Errorf("indexers[%d].name duplicates an earlier indexer", i)
			}
		}
		if err := CheckEndpoint(ix.URL); err != nil {
			return fmt.Errorf("indexers[%d].url %s", i, err)
		}
		if (ix.URL == "") != (ix.APIKey == "") {
			return fmt.Errorf("indexers[%d].url and api_key must be set together", i)
		}
		if ix.Colour != "" {
			if _, err := ix.Colour.RGB(); err != nil {
				return fmt.Errorf("indexers[%d].colour %s", i, err)
			}
		}
	}
	for _, p := range []struct{ key, value string }{
		{"downloaders.qbittorrent.path_root", c.QBittorrentPathRoot},
		{"downloaders.sabnzbd.path_root", c.SABnzbdPathRoot},
		{"library.audiobookshelf.path_root", c.AudiobookshelfPathRoot},
	} {
		if p.value != "" && (!path.IsAbs(p.value) || strings.ContainsRune(p.value, 0)) {
			return fmt.Errorf("%s must be an absolute server-side path", p.key)
		}
	}
	if (c.QBittorrentPathRoot != "" || c.SABnzbdPathRoot != "") && c.AudiobookshelfPathRoot == "" {
		return errors.New("path translation requires library.audiobookshelf.path_root")
	}
	switch c.CoverProtocol {
	case CoverAuto, CoverKitty, CoverNone:
	default:
		return errors.New("display.covers must be auto, kitty, or none")
	}
	for _, f := range []struct {
		key    string
		colour Colour
	}{
		{"theme.list", c.Theme.List[0]}, {"theme.list", c.Theme.List[1]},
		{"theme.details", c.Theme.Details[0]}, {"theme.details", c.Theme.Details[1]},
		{"theme.accent", c.Theme.Accent}, {"theme.header", c.Theme.Header}, {"theme.label", c.Theme.Label},
		{"theme.title", c.Theme.Title}, {"theme.good", c.Theme.Good}, {"theme.warn", c.Theme.Warn}, {"theme.bad", c.Theme.Bad},
	} {
		if _, err := f.colour.RGB(); err != nil {
			return fmt.Errorf("%s %s", f.key, err)
		}
	}
	for name, colour := range c.Theme.Sources {
		if _, err := colour.RGB(); err != nil {
			return fmt.Errorf("theme.sources.%s %s", name, err)
		}
	}
	alias := c.Keys.CoverAlias()
	for i, b := range c.bindings() {
		switch {
		case b.key == "":
			return fmt.Errorf("keys.%s must name a key", b.name)
		case slices.Contains(FixedKeys, b.key):
			return fmt.Errorf("keys.%s collides with a fixed key", b.name)
		case alias != "" && b.name != "open_cover" && b.key == alias:
			return fmt.Errorf("keys.%s collides with the upper-case alias of keys.open_cover", b.name)
		}
		for _, other := range c.bindings()[:i] {
			if other.key == b.key {
				return fmt.Errorf("keys.%s collides with keys.%s", b.name, other.name)
			}
		}
	}
	return nil
}

// binding is one rebindable action and its key.
type binding struct{ name, key string }

// CheckEndpoint is today's URL rule: an absolute HTTP(S) endpoint with no
// credentials, query or fragment.
func CheckEndpoint(value string) error {
	if value == "" {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") {
		return errors.New("must be an absolute HTTP(S) endpoint without credentials, query, or fragment")
	}
	return nil
}

// bindings lists the rebinding actions in file order.
func (c *Config) bindings() []binding {
	k := c.Keys
	return []binding{
		{"search", k.Search}, {"download", k.Download}, {"open_source", k.OpenSource}, {"open_cover", k.OpenCover},
		{"refresh", k.Refresh}, {"pause", k.Pause}, {"resume", k.Resume},
		{"filter_backend", k.FilterBackend}, {"filter_state", k.FilterState}, {"quit", k.Quit},
	}
}
