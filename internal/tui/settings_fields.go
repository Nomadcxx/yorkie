package tui

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
)

// The kinds of widget a settings row edits with.
const (
	fieldText = iota
	fieldSecret
	fieldChoice
	fieldColour
	fieldKey
)

// The section positions in settingsSections.
const (
	secSources = iota
	secIndexers
	secDownloaders
	secLibrary
	secDisplay
	secTheme
	secKeys
)

// indexerTarget marks a field that belongs to the indexer of its row; the
// row resolves it to "indexer:<name>".
const indexerTarget = "indexer:"

// settingsField describes one editable row. ix is the indexer index for
// indexer fields and -1 everywhere else.
type settingsField struct {
	label  string
	kind   int
	target string // service this row belongs to, "" when none
	opts   []string
	// deferred keeps typed text in the editor until Enter parses it, for
	// values that cannot hold an invalid draft (Categories).
	deferred bool
	value    func(c *config.Config, ix int) string
	store    func(c *config.Config, ix int, v string) error
	// check rejects a value on commit that could never validate.
	check func(v string) error
	// locked reports a field that stopped being editable, such as the name
	// of an indexer that exists in the saved file.
	locked func(c, saved *config.Config, ix int) bool
	// envKey names the dotted config.toml key this row edits, so a process
	// environment override of that key can hold the row read-only. Nil for
	// rows the environment never overrides.
	envKey func(c *config.Config, ix int) string
	// fileKey is an indexer field's key in config.toml, as errors name it.
	fileKey string
	// help says what the row wants, shown while it has the cursor.
	help string
}

// helped adds the help line; asURL also makes the row refuse a bad address
// when it is entered, not at the save.
func (f settingsField) helped(text string) settingsField {
	f.help = text
	return f
}

func (f settingsField) asURL() settingsField {
	f.check = func(v string) error {
		if config.CheckEndpoint(v) != nil {
			return errors.New("Needs a full address starting with http:// or https://, without a login, ? or #")
		}
		return nil
	}
	return f
}

// plainField wires a section field to its config accessor.
func plainField(kind int, label, target string, get func(*config.Config) string, set func(*config.Config, string)) settingsField {
	return settingsField{label: label, kind: kind, target: target,
		value: func(c *config.Config, _ int) string { return get(c) },
		store: func(c *config.Config, _ int, v string) error { set(c, v); return nil }}
}

// indexerField wires an indexer field to its struct accessor.
func indexerField(kind int, label string, get func(config.Indexer) string, set func(*config.Indexer, string)) settingsField {
	return settingsField{label: label, kind: kind, target: indexerTarget,
		value: func(c *config.Config, ix int) string { return get(c.Indexers[ix]) },
		store: func(c *config.Config, ix int, v string) error { set(&c.Indexers[ix], v); return nil }}
}

// envField is a plainField whose row an environment variable can lock; key
// is the dotted config.toml key the row edits.
func envField(kind int, label, target, key string, get func(*config.Config) string, set func(*config.Config, string)) settingsField {
	f := plainField(kind, label, target, get, set)
	f.envKey = func(*config.Config, int) string { return key }
	return f
}

// envIndexerField is an indexerField whose row an environment variable can
// lock; field is the indexer key the row edits, "url" or "api_key".
func envIndexerField(kind int, label, field string, get func(config.Indexer) string, set func(*config.Indexer, string)) settingsField {
	f := indexerField(kind, label, get, set)
	f.fileKey = field
	f.envKey = func(c *config.Config, ix int) string {
		if ix < 0 || ix >= len(c.Indexers) {
			return ""
		}
		return "indexers." + c.Indexers[ix].Name + "." + field
	}
	return f
}

// envLocked reports the environment override that holds a row read-only.
// Such a row never opens an editor and never shows a value: what it displays
// comes from the process environment, and only the variable's name is safe
// to render.
func (s settingsModel) envLocked(r settingsRow) (config.EnvOverride, bool) {
	if r.f == nil || r.f.envKey == nil {
		return config.EnvOverride{}, false
	}
	o, ok := s.draft.EnvOverrides[r.f.envKey(s.draft, r.ix)]
	return o, ok
}

// sourcesFields edits the two source services and the NZBKing and EasyNews
// logins that look up abook.link releases.
var sourcesFields = []settingsField{
	envField(fieldText, "URL", "abooklink", "sources.abooklink.url",
		func(c *config.Config) string { return c.AbookURL },
		func(c *config.Config, v string) { c.AbookURL = v }).asURL().helped("The abook.link address: https://abook.link"),
	abookAPIKeyField(),
	envField(fieldText, "Username", "nzbking", "sources.nzbking.username",
		func(c *config.Config) string { return c.NZBKingUsername },
		func(c *config.Config, v string) { c.NZBKingUsername = v }).helped("A free account from nzbking.com. Yorkie looks for abook.link posts there first."),
	envField(fieldSecret, "Password", "nzbking", "sources.nzbking.password",
		func(c *config.Config) string { return c.NZBKingPassword },
		func(c *config.Config, v string) { c.NZBKingPassword = v }).helped("NZBKing gives out NZBs only when signed in. It has no password recovery."),
	envField(fieldText, "Username", "easynews", "sources.easynews.username",
		func(c *config.Config) string { return c.EasyNewsUsername },
		func(c *config.Config, v string) { c.EasyNewsUsername = v }).helped("Your EasyNews login. It finds abook.link posts the free indexes miss."),
	envField(fieldSecret, "Password", "easynews", "sources.easynews.password",
		func(c *config.Config) string { return c.EasyNewsPassword },
		func(c *config.Config, v string) { c.EasyNewsPassword = v }).helped("EasyNews only finds the NZB. SABnzbd still needs a Usenet provider that has the files."),
	envField(fieldText, "Mirror", "audiobookbay", "sources.audiobookbay.url",
		func(c *config.Config) string { return c.BayURL },
		func(c *config.Config, v string) { c.BayURL = v }).asURL().helped("The AudioBookBay address that works for you. Change it when the site moves."),
	envField(fieldText, "Username", "audiobookbay", "sources.audiobookbay.username",
		func(c *config.Config) string { return c.BayUsername },
		func(c *config.Config, v string) { c.BayUsername = v }).helped("Optional. Fill in both username and password, or neither."),
	envField(fieldSecret, "Password", "audiobookbay", "sources.audiobookbay.password",
		func(c *config.Config) string { return c.BayPassword },
		func(c *config.Config, v string) { c.BayPassword = v }).helped("Optional. Fill in both username and password, or neither."),
}

// abookAPIKeyField edits the abook.link developer key and rejects values
// that do not start with abook_.
func abookAPIKeyField() settingsField {
	f := envField(fieldSecret, "API key", "abooklink", "sources.abooklink.api_key",
		func(c *config.Config) string { return c.AbookAPIKey },
		func(c *config.Config, v string) { c.AbookAPIKey = v })
	f.help = `The "Look up and unlock" key from your abook.link Security page. It starts with abook_`
	f.check = func(v string) error {
		if v != "" && !strings.HasPrefix(v, "abook_") {
			return errors.New("API key must start with abook_")
		}
		return nil
	}
	return f
}

// indexerFields edits one indexer once it is open.
var indexerFields = []settingsField{
	lockedNameField(),
	indexerField(fieldText, "Label",
		func(ix config.Indexer) string { return ix.Label },
		func(ix *config.Indexer, v string) { ix.Label = v }).helped("The name shown in results. Empty uses the name above."),
	envIndexerField(fieldText, "URL", "url",
		func(ix config.Indexer) string { return ix.URL },
		func(ix *config.Indexer, v string) { ix.URL = v }).asURL().helped("The API address from your indexer, such as https://api.nzbgeek.info"),
	envIndexerField(fieldSecret, "API key", "api_key",
		func(ix config.Indexer) string { return ix.APIKey },
		func(ix *config.Indexer, v string) { ix.APIKey = v }).helped("From your profile page on the indexer."),
	categoriesField(),
	indexerColourField(),
}

// lockedNameField makes the indexer name read-only once it exists in the
// saved file, because results already store it.
func lockedNameField() settingsField {
	f := indexerField(fieldText, "Name",
		func(ix config.Indexer) string { return ix.Name },
		func(ix *config.Indexer, v string) { ix.Name = v })
	f.fileKey = "name"
	f.help = "A short id: lower-case letters, digits and dashes. It can't change once saved."
	// A saved indexer of this name keeps working, so Validate allows it.
	f.check = func(v string) error {
		if v == "nzbking" || v == "easynews" {
			return fmt.Errorf("%s is reserved for the %s login", v, serviceNames[v])
		}
		return nil
	}
	f.locked = func(c, saved *config.Config, ix int) bool {
		name := c.Indexers[ix].Name
		return slices.ContainsFunc(saved.Indexers, func(s config.Indexer) bool { return s.Name == name })
	}
	return f
}

// categoriesField edits the comma-separated Newznab category numbers.
func categoriesField() settingsField {
	f := indexerField(fieldText, "Categories",
		func(ix config.Indexer) string { return joinInts(ix.Categories) },
		func(ix *config.Indexer, v string) { ix.Categories = splitInts(v) })
	f.deferred = true
	f.help = "Newznab category numbers, separated by commas. Audiobooks are usually 3030."
	f.check = func(v string) error {
		if v == "" {
			return nil
		}
		for _, part := range strings.Split(v, ",") {
			if _, err := strconv.Atoi(strings.TrimSpace(part)); err != nil {
				return errors.New("categories must be comma-separated numbers")
			}
		}
		return nil
	}
	return f
}

// indexerColourField edits the optional indexer colour.
func indexerColourField() settingsField {
	f := indexerField(fieldColour, "Colour",
		func(ix config.Indexer) string { return string(ix.Colour) },
		func(ix *config.Indexer, v string) { ix.Colour = config.Colour(v) })
	f.check = checkColour
	f.fileKey = "colour"
	f.help = "Optional. " + colourHelp
	return f
}

// colourHelp says how to write a colour.
const colourHelp = "A terminal colour number from 0 to 255, or a hex colour such as #5fd7d7."

// checkColour accepts what config.Colour.RGB can read.
func checkColour(v string) error {
	if v == "" {
		return nil
	}
	_, err := config.Colour(v).RGB()
	return err
}

// downloaderFields edits the two download clients.
var downloaderFields = []settingsField{
	envField(fieldText, "URL", "qbittorrent", "downloaders.qbittorrent.url",
		func(c *config.Config) string { return c.QBittorrentURL },
		func(c *config.Config, v string) { c.QBittorrentURL = v }).asURL().helped("The Web UI address, such as http://localhost:8080"),
	envField(fieldText, "Username", "qbittorrent", "downloaders.qbittorrent.username",
		func(c *config.Config) string { return c.QBittorrentUsername },
		func(c *config.Config, v string) { c.QBittorrentUsername = v }).helped("The Web UI login. Leave both empty if it needs none."),
	envField(fieldSecret, "Password", "qbittorrent", "downloaders.qbittorrent.password",
		func(c *config.Config) string { return c.QBittorrentPassword },
		func(c *config.Config, v string) { c.QBittorrentPassword = v }).helped("The Web UI login. Leave both empty if it needs none."),
	envField(fieldText, "Category", "qbittorrent", "downloaders.qbittorrent.category",
		func(c *config.Config) string { return c.QBittorrentCategory },
		func(c *config.Config, v string) { c.QBittorrentCategory = v }).helped("The category torrents are added under."),
	envField(fieldText, "Path root", "qbittorrent", "downloaders.qbittorrent.path_root",
		func(c *config.Config) string { return c.QBittorrentPathRoot },
		func(c *config.Config, v string) { c.QBittorrentPathRoot = v }).helped("Only if qBittorrent and Audiobookshelf see the files at different paths: the folder as qBittorrent sees it."),
	envField(fieldText, "URL", "sabnzbd", "downloaders.sabnzbd.url",
		func(c *config.Config) string { return c.SABnzbdURL },
		func(c *config.Config, v string) { c.SABnzbdURL = v }).asURL().helped("The SABnzbd address, such as http://localhost:8080"),
	envField(fieldSecret, "API key", "sabnzbd", "downloaders.sabnzbd.api_key",
		func(c *config.Config) string { return c.SABnzbdAPIKey },
		func(c *config.Config, v string) { c.SABnzbdAPIKey = v }).helped("In SABnzbd: Config, General, API Key."),
	envField(fieldText, "Username", "sabnzbd", "downloaders.sabnzbd.username",
		func(c *config.Config) string { return c.SABnzbdUsername },
		func(c *config.Config, v string) { c.SABnzbdUsername = v }).helped("Only if SABnzbd sits behind a login. The API key is usually enough."),
	envField(fieldSecret, "Password", "sabnzbd", "downloaders.sabnzbd.password",
		func(c *config.Config) string { return c.SABnzbdPassword },
		func(c *config.Config, v string) { c.SABnzbdPassword = v }).helped("Only if SABnzbd sits behind a login. The API key is usually enough."),
	envField(fieldText, "Category", "sabnzbd", "downloaders.sabnzbd.category",
		func(c *config.Config) string { return c.SABnzbdCategory },
		func(c *config.Config, v string) { c.SABnzbdCategory = v }).helped("The category NZBs are added under."),
	envField(fieldText, "Path root", "sabnzbd", "downloaders.sabnzbd.path_root",
		func(c *config.Config) string { return c.SABnzbdPathRoot },
		func(c *config.Config, v string) { c.SABnzbdPathRoot = v }).helped("Only if SABnzbd and Audiobookshelf see the files at different paths: the folder as SABnzbd sees it."),
}

// libraryFields edit the Audiobookshelf server.
var libraryFields = []settingsField{
	envField(fieldText, "URL", "audiobookshelf", "library.audiobookshelf.url",
		func(c *config.Config) string { return c.AudiobookshelfURL },
		func(c *config.Config, v string) { c.AudiobookshelfURL = v }).asURL().helped("The Audiobookshelf address, such as http://localhost:13378"),
	envField(fieldSecret, "API key", "audiobookshelf", "library.audiobookshelf.api_key",
		func(c *config.Config) string { return c.AudiobookshelfAPIKey },
		func(c *config.Config, v string) { c.AudiobookshelfAPIKey = v }).helped("In Audiobookshelf: Settings, API Keys."),
	envField(fieldText, "Library ID", "audiobookshelf", "library.audiobookshelf.library_id",
		func(c *config.Config) string { return c.AudiobookshelfLibraryID },
		func(c *config.Config, v string) { c.AudiobookshelfLibraryID = v }).helped("Optional. The ID at the end of the library page address in Audiobookshelf."),
	envField(fieldText, "Path root", "audiobookshelf", "library.audiobookshelf.path_root",
		func(c *config.Config) string { return c.AudiobookshelfPathRoot },
		func(c *config.Config, v string) { c.AudiobookshelfPathRoot = v }).helped("Only with a downloader path root: the same folder as Audiobookshelf sees it."),
}

// displayFields hold the cover protocol choice.
var displayFields = []settingsField{{
	label: "Covers", kind: fieldChoice, opts: []string{"auto", "kitty", "none"},
	help:   "auto shows cover art where the terminal supports Kitty graphics, kitty always tries, none never does.",
	envKey: func(*config.Config, int) string { return "display.covers" },
	value:  func(c *config.Config, _ int) string { return string(c.CoverProtocol) },
	store: func(c *config.Config, _ int, v string) error {
		switch config.CoverProtocol(v) {
		case config.CoverAuto:
			c.CoverProtocol = config.CoverAuto
		case config.CoverKitty:
			c.CoverProtocol = config.CoverKitty
		case config.CoverNone:
			c.CoverProtocol = config.CoverNone
		default:
			return errors.New("covers must be auto, kitty or none")
		}
		return nil
	},
}}

// themeFields edit the palette; every colour validates like config.Colour.
func themeFields() []settingsField {
	colour := func(label string, at func(t *config.Theme) *config.Colour) settingsField {
		f := plainField(fieldColour, label, "",
			func(c *config.Config) string { return string(*at(&c.Theme)) },
			func(c *config.Config, v string) { *at(&c.Theme) = config.Colour(v) })
		f.check = checkColour
		f.help = colourHelp
		return f
	}
	return []settingsField{
		colour("List (focused)", func(t *config.Theme) *config.Colour { return &t.List[0] }),
		colour("List (unfocused)", func(t *config.Theme) *config.Colour { return &t.List[1] }),
		colour("Details (focused)", func(t *config.Theme) *config.Colour { return &t.Details[0] }),
		colour("Details (unfocused)", func(t *config.Theme) *config.Colour { return &t.Details[1] }),
		colour("Accent", func(t *config.Theme) *config.Colour { return &t.Accent }),
		colour("Header", func(t *config.Theme) *config.Colour { return &t.Header }),
		colour("Label", func(t *config.Theme) *config.Colour { return &t.Label }),
		colour("Title", func(t *config.Theme) *config.Colour { return &t.Title }),
		colour("Good", func(t *config.Theme) *config.Colour { return &t.Good }),
		colour("Warn", func(t *config.Theme) *config.Colour { return &t.Warn }),
		colour("Bad", func(t *config.Theme) *config.Colour { return &t.Bad }),
	}
}

// keyFields list the rebindable actions. Task 12 binds them by press: enter
// or space arms a capture and the next key is stored, never typed.
func keyFields() []settingsField {
	key := func(label string, at func(k *config.Keys) *string) settingsField {
		return plainField(fieldKey, label, "",
			func(c *config.Config) string { return *at(&c.Keys) },
			func(c *config.Config, v string) { *at(&c.Keys) = v }).helped("Press enter, then the key you want.")
	}
	return []settingsField{
		key("Search", func(k *config.Keys) *string { return &k.Search }),
		key("Download", func(k *config.Keys) *string { return &k.Download }),
		key("Open source", func(k *config.Keys) *string { return &k.OpenSource }),
		key("Open cover", func(k *config.Keys) *string { return &k.OpenCover }),
		key("Refresh", func(k *config.Keys) *string { return &k.Refresh }),
		key("Pause", func(k *config.Keys) *string { return &k.Pause }),
		key("Resume", func(k *config.Keys) *string { return &k.Resume }),
		key("Filter backend", func(k *config.Keys) *string { return &k.FilterBackend }),
		key("Filter state", func(k *config.Keys) *string { return &k.FilterState }),
		key("Quit", func(k *config.Keys) *string { return &k.Quit }),
	}
}

// settingsSections lists the form sections in screen order. The Indexers
// section builds its rows from the draft instead of a field table.
var settingsSections = []struct {
	name   string
	fields []settingsField
}{
	{name: "Sources", fields: sourcesFields},
	{name: "Indexers"},
	{name: "Downloaders", fields: downloaderFields},
	{name: "Library", fields: libraryFields},
	{name: "Display", fields: displayFields},
	{name: "Theme", fields: themeFields()},
	{name: "Keys", fields: keyFields()},
}

// serviceNames label the fixed services in the save prompt.
var serviceNames = map[string]string{
	"abooklink":      "abook.link",
	"nzbking":        "NZBKing",
	"easynews":       "EasyNews",
	"audiobookbay":   "AudioBookBay",
	"qbittorrent":    "qBittorrent",
	"sabnzbd":        "SABnzbd",
	"audiobookshelf": "Audiobookshelf",
}

// serviceSnapshot returns the draft values that belong to a service, joined
// so any edit changes it and nothing else does. It holds secret text and is
// never rendered.
func serviceSnapshot(c *config.Config, target string) string {
	switch target {
	case "abooklink":
		return strings.Join([]string{c.AbookURL, c.AbookAPIKey}, "\x00")
	case "nzbking":
		return strings.Join([]string{c.NZBKingUsername, c.NZBKingPassword}, "\x00")
	case "easynews":
		return strings.Join([]string{c.EasyNewsUsername, c.EasyNewsPassword}, "\x00")
	case "audiobookbay":
		return strings.Join([]string{c.BayURL, c.BayUsername, c.BayPassword}, "\x00")
	case "qbittorrent":
		return strings.Join([]string{c.QBittorrentURL, c.QBittorrentUsername, c.QBittorrentPassword,
			c.QBittorrentCategory, c.QBittorrentPathRoot}, "\x00")
	case "sabnzbd":
		return strings.Join([]string{c.SABnzbdURL, c.SABnzbdAPIKey, c.SABnzbdUsername, c.SABnzbdPassword,
			c.SABnzbdCategory, c.SABnzbdPathRoot}, "\x00")
	case "audiobookshelf":
		return strings.Join([]string{c.AudiobookshelfURL, c.AudiobookshelfAPIKey,
			c.AudiobookshelfLibraryID, c.AudiobookshelfPathRoot}, "\x00")
	}
	if name, ok := strings.CutPrefix(target, indexerTarget); ok {
		for _, ix := range c.Indexers {
			if ix.Name == name {
				return strings.Join([]string{ix.Label, ix.URL, ix.APIKey,
					string(ix.Colour), joinInts(ix.Categories)}, "\x00")
			}
		}
		return "\x01gone"
	}
	return ""
}

// ixLabel is what the indexer is called on screen.
func ixLabel(ix config.Indexer) string {
	if ix.Label != "" {
		return ix.Label
	}
	return ix.Name
}

// copySettings deep-copies the mutable parts of a config, so a draft stays
// separate from the saved file and from any probe.
func copySettings(c *config.Config) *config.Config {
	out := *c
	out.Indexers = make([]config.Indexer, len(c.Indexers))
	for i, ix := range c.Indexers {
		ix.Categories = slices.Clone(ix.Categories)
		out.Indexers[i] = ix
	}
	out.Theme.Sources = maps.Clone(c.Theme.Sources)
	out.EnvOverrides = maps.Clone(c.EnvOverrides)
	return &out
}

// joinInts and splitInts translate category lists for the editor.
func joinInts(v []int) string {
	out := make([]string, len(v))
	for i, n := range v {
		out[i] = strconv.Itoa(n)
	}
	return strings.Join(out, ", ")
}

func splitInts(s string) []int {
	var out []int
	for _, part := range strings.Split(s, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// probeFailureText names why a test failed. A missing-category error from an
// indexer adds up to three of its audio categories, so the fix is visible;
// probe errors never carry secrets.
func probeFailureText(err error) string {
	text := err.Error()
	var withCats interface{ Categories() map[int]string }
	if errors.As(err, &withCats) {
		caps := withCats.Categories()
		var ids []int
		for id, name := range caps {
			if strings.Contains(strings.ToLower(name), "audio") {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		if len(ids) > 3 {
			ids = ids[:3]
		}
		if len(ids) > 0 {
			try := make([]string, 0, len(ids))
			for _, id := range ids {
				try = append(try, fmt.Sprintf("%d %s", id, caps[id]))
			}
			text += " · try: " + strings.Join(try, ", ")
		}
	}
	return catalog.CleanText(text, 120)
}
