package tui

import (
	"context"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Nomadcxx/yorkie/internal/config"
)

// settingsKey builds a key press message, including the ctrl chords the
// settings screen uses.
func settingsKey(k string) tea.KeyPressMsg {
	if code, ok := map[string]rune{"ctrl+s": 's', "ctrl+u": 'u'}[k]; ok {
		return tea.KeyPressMsg(tea.Key{Code: code, Mod: tea.ModCtrl})
	}
	if code, ok := map[string]rune{"left": tea.KeyLeft, "right": tea.KeyRight}[k]; ok {
		return tea.KeyPressMsg(tea.Key{Code: code})
	}
	return keyMsg(k)
}

// pressSettings drives the settings model with keys, feeding back any
// messages its commands produce.
func pressSettings(t *testing.T, s *settingsModel, svc Services, keys ...string) {
	t.Helper()
	for _, k := range keys {
		var cmd tea.Cmd
		*s, cmd = s.update(settingsKey(k), svc)
		drainSettings(t, s, svc, cmd)
	}
}

func drainSettings(t *testing.T, s *settingsModel, svc Services, cmd tea.Cmd) {
	t.Helper()
	for _, msg := range collect(cmd) {
		var next tea.Cmd
		*s, next = s.update(msg, svc)
		drainSettings(t, s, svc, next)
	}
}

// settingsView renders the whole screen at width×height, without colour.
func settingsView(s settingsModel, width, height int) string {
	return strings.Join(s.view(width, height, style{noColor: true}), "\n")
}

// Secret values are never rendered, stored or editing; they show as
// "set · N chars".
func TestSecretNeverRendered(t *testing.T) {
	cfg := config.Default()
	cfg.SABnzbdAPIKey = "abcdef123456"
	cfg.AbookAPIKey = "abook_abcdefpw"
	cfg.Indexers = []config.Indexer{{Name: "nzbgeek", Label: "NZBgeek",
		URL: "https://api.nzbgeek.info", APIKey: "abcdefkey", Categories: []int{3030}}}
	s := newSettings(cfg)

	check := func(state string) {
		t.Helper()
		for _, w := range []int{50, 80, 100, 140} {
			if view := settingsView(s, w, 20); strings.Contains(view, "abcdef") {
				t.Fatalf("%s: secret leaked at width %d:\n%s", state, w, view)
			}
		}
	}

	for sec := range settingsSections {
		s.section, s.field, s.open, s.listFocus = sec, 0, -1, false
		check("browsing")
	}

	// The API key field renders its length, not its value.
	s.section, s.open = secDownloaders, -1
	s.field = 6 // SABnzbd API key
	if view := settingsView(s, 100, 20); !strings.Contains(view, "set · 12 chars") {
		t.Fatalf("no char count for the stored key:\n%s", view)
	}
	// The secret editor starts empty whatever opened it; typing sets the
	// new value and Enter commits it.
	pressSettings(t, &s, Services{}, "enter", "z", "enter")
	if got := s.draft.SABnzbdAPIKey; got != "z" {
		t.Fatalf("typed-over secret = %q, want z", got)
	}
	// An untouched editor commits no change.
	pressSettings(t, &s, Services{}, "enter", "enter")
	if got := s.draft.SABnzbdAPIKey; got != "z" {
		t.Fatalf("untouched editor dropped the secret to %q", got)
	}
	// Esc restores the previous value.
	pressSettings(t, &s, Services{}, "enter", "q", "esc")
	if got := s.draft.SABnzbdAPIKey; got != "z" {
		t.Fatalf("cancelled edit left %q, want z", got)
	}
	pressSettings(t, &s, Services{}, "enter") // while open it shows a length
	check("editing secret")
	pressSettings(t, &s, Services{}, "esc")
	if got := s.draft.SABnzbdAPIKey; got != "z" {
		t.Fatalf("esc cancelled the secret's stored value: %q", got)
	}
	s.open = 0
	s.section, s.field = secIndexers, 4 // the stored indexer's API key
	check("indexer fields")

	// ctrl+u inside the editor clears it on commit.
	s.section, s.open, s.field = secDownloaders, -1, 6
	pressSettings(t, &s, Services{}, "enter", "ctrl+u", "enter")
	if s.draft.SABnzbdAPIKey != "" {
		t.Fatal("ctrl+u did not clear the open editor")
	}
	// ctrl+u on the row clears the secret in place.
	s.draft.SABnzbdAPIKey = "abcdef123456"
	pressSettings(t, &s, Services{}, "ctrl+u")
	if s.draft.SABnzbdAPIKey != "" {
		t.Fatal("ctrl+u did not clear the API key")
	}
	if view := settingsView(s, 100, 20); !strings.Contains(view, "not set") {
		t.Fatalf("cleared secret still renders as set:\n%s", view)
	}
}

// Typing in an open text field changes the draft right away and makes the
// model dirty, while a letter at rest never touches the value; esc restores the previous value.
func TestEditAndDirty(t *testing.T) {
	s := newSettings(config.Default())
	svc := Services{}
	if s.dirty() {
		t.Fatal("a fresh model is dirty")
	}
	s.section, s.field = secDownloaders, 0 // qBittorrent URL
	pressSettings(t, &s, svc, "h", "z", "p")
	if s.dirty() || s.editing != nil {
		t.Fatal("a letter at rest edited the field")
	}
	pressSettings(t, &s, svc, "enter")
	pressSettings(t, &s, svc, strings.Split("http://a", "")...)
	if !s.dirty() {
		t.Fatal("typing did not make the model dirty")
	}
	if got := s.draft.QBittorrentURL; got != "http://a" {
		t.Fatalf("draft URL = %q, want %q", got, "http://a")
	}
	pressSettings(t, &s, svc, "enter") // commits; stays put
	if got := s.draft.QBittorrentURL; got != "http://a" {
		t.Fatalf("commit changed the URL to %q", got)
	}
	pressSettings(t, &s, svc, "enter", "9", "esc")
	if got := s.draft.QBittorrentURL; got != "http://a" {
		t.Fatalf("esc left %q, want the pre-edit value", got)
	}
}

// ctrl+s with an invalid draft shows the validation error and never saves.
func TestSaveRequiresValidDraft(t *testing.T) {
	var saves int
	svc := Services{Save: func(*config.Config) error { saves++; return nil }}
	cfg := config.Default()
	s := newSettings(cfg)
	s.draft.QBittorrentURL = "not a url"
	pressSettings(t, &s, svc, "ctrl+s")
	view := settingsView(s, 120, 24)
	if !strings.Contains(view, "Needs a full address") || s.section != secDownloaders || s.field != 0 || s.listFocus {
		t.Fatalf("no validation error shown:\n%s", view)
	}
	if strings.Contains(view, "Save anyway") {
		t.Fatalf("an invalid draft reached the confirmation:\n%s", view)
	}
	if saves != 0 {
		t.Fatalf("Save called %d times for an invalid draft", saves)
	}
}

// Services changed since the last save without a passing test require a
// confirmation naming them; y saves, n does not.
func TestUntestedServicesNeedConfirmation(t *testing.T) {
	var saves int
	var got *config.Config
	svc := Services{Save: func(c *config.Config) error {
		saves++
		got = c
		c.Exists = true // like config.Save, filling fields in place
		return nil
	}}
	s := newSettings(config.Default())
	s.draft.QBittorrentURL = "http://localhost:8085"
	pressSettings(t, &s, svc, "ctrl+s")
	view := settingsView(s, 120, 24)
	if !strings.Contains(view, "Save anyway? y/n") || !strings.Contains(view, "untested: qBittorrent") {
		t.Fatalf("no untested confirmation:\n%s", view)
	}
	if saves != 0 {
		t.Fatal("Save ran before confirmation")
	}
	pressSettings(t, &s, svc, "n")
	if strings.Contains(settingsView(s, 120, 24), "Save anyway") {
		t.Fatal("n left the prompt up")
	}
	if saves != 0 {
		t.Fatal("n called Save")
	}
	draft := s.draft
	pressSettings(t, &s, svc, "ctrl+s", "y")
	if saves != 1 {
		t.Fatalf("Save called %d times, want 1", saves)
	}
	if got == draft {
		t.Fatal("Save received the draft itself, not a copy")
	}
	if got.QBittorrentURL != "http://localhost:8085" {
		t.Fatalf("Save received URL %q", got.QBittorrentURL)
	}
	if !s.saved.Exists || s.dirty() {
		t.Fatalf("saved copy not adopted: exists %v dirty %v", s.saved.Exists, s.dirty())
	}
}

// A passing test turns into "untested" once that service's fields change.
func TestProbeResultGoesStale(t *testing.T) {
	var targets []string
	var passed *config.Config
	svc := Services{Probe: func(_ context.Context, c *config.Config, target string) error {
		targets = append(targets, target)
		passed = c
		return nil
	}}
	s := newSettings(config.Default())
	s.draft.QBittorrentURL = "http://a"
	s.section, s.field = secDownloaders, 0 // qBittorrent URL
	pressSettings(t, &s, svc, "t")
	if len(targets) != 1 || targets[0] != "qbittorrent" {
		t.Fatalf("probe targets = %v, want [qbittorrent]", targets)
	}
	if passed == s.draft {
		t.Fatal("the probe received the draft itself, not a copy")
	}
	line := func() string {
		for _, l := range s.view(100, 20, style{noColor: true}) {
			if strings.Contains(l, "qBittorrent") {
				return l
			}
		}
		return ""
	}
	if row := line(); !strings.Contains(row, "ok") || strings.Contains(row, "untested") {
		t.Fatalf("the service heading is %q, want ok", row)
	}
	pressSettings(t, &s, svc, "enter", "x", "enter") // edit the URL
	if row := line(); !strings.Contains(row, "untested") || strings.Contains(row, "ok") {
		t.Fatalf("the service heading is %q, want untested", row)
	}
}

// The result line for a failed indexer test lists up to three categories
// whose names contain "audio", never the key.
func TestIndexerTryCategories(t *testing.T) {
	svc := Services{Probe: func(context.Context, *config.Config, string) error {
		return missingCatsError{map[int]string{
			3030: "Audio/Audiobook", 7010: "Other", 1: "Audio Books",
			2: "audio stuff", 3: "Music",
		}}
	}}
	cfg := config.Default()
	cfg.Indexers = []config.Indexer{{Name: "nzbgeek", Label: "NZBgeek",
		URL: "https://api.nzbgeek.info", APIKey: "secretkey", Categories: []int{9999}}}
	s := newSettings(cfg)
	s.section, s.field = secIndexers, 0
	pressSettings(t, &s, svc, "t")
	view := settingsView(s, 140, 24)
	if !strings.Contains(view, "try: 1 Audio Books, 2 audio stuff, 3030 Audio/Audiobook") {
		t.Fatalf("no audio categories in:\n%s", view)
	}
	if strings.Contains(view, "7010") || strings.Contains(view, "Music") {
		t.Fatalf("non-audio categories listed:\n%s", view)
	}
	if strings.Contains(view, "secretkey") {
		t.Fatal("the indexer key leaked into the view")
	}
}

type missingCatsError struct{ caps map[int]string }

func (e missingCatsError) Error() string { return "not an audiobook indexer" }

func (e missingCatsError) Categories() map[int]string { return e.caps }

// The indexer name is stored once the indexer exists in the saved file.
func TestSavedIndexerNameReadOnly(t *testing.T) {
	cfg := config.Default()
	cfg.Indexers = []config.Indexer{{Name: "nzbgeek", Label: "NZBgeek",
		URL: "https://api.nzbgeek.info", APIKey: "k", Categories: []int{3030}}}
	s := newSettings(cfg)
	s.section, s.field = secIndexers, 0
	pressSettings(t, &s, Services{}, "enter") // opens the indexer
	if s.open != 0 {
		t.Fatalf("open = %d, want 0", s.open)
	}
	pressSettings(t, &s, Services{}, "enter", "z", "z", "enter")
	if got := s.draft.Indexers[0].Name; got != "nzbgeek" {
		t.Fatalf("stored name edited to %q", got)
	}
	pressSettings(t, &s, Services{}, "down", "enter", "1", "enter") // the Label row
	if got := s.draft.Indexers[0].Label; got != "NZBgeek1" {
		t.Fatalf("label = %q, want the typed append", got)
	}
	// A brand-new indexer keeps its name editable until saved.
	pressSettings(t, &s, Services{}, "esc", "a")
	if len(s.draft.Indexers) != 2 || s.draft.Indexers[1].Name != "indexer" {
		t.Fatalf("added indexers = %+v", s.draft.Indexers)
	}
	// The cursor lands on the new indexer's editable Name row.
	pressSettings(t, &s, Services{}, "enter", "x", "enter")
	if got := s.draft.Indexers[1].Name; got != "indexerx" {
		t.Fatalf("fresh name editable = %q, want the typed append", got)
	}
}

// a adds unique indexers; x removes with a y/n prompt.
func TestIndexerAddRemove(t *testing.T) {
	s := newSettings(config.Default())
	svc := Services{}
	s.section, s.field = secIndexers, 0
	pressSettings(t, &s, svc, "a")
	if len(s.draft.Indexers) != 1 || s.draft.Indexers[0].Name != "indexer" {
		t.Fatalf("added = %+v", s.draft.Indexers)
	}
	if got := s.draft.Indexers[0].Categories; !reflect.DeepEqual(got, []int{3030}) {
		t.Fatalf("categories = %v, want [3030]", got)
	}
	if s.open != 0 {
		t.Fatalf("a new indexer opens for editing: open = %d", s.open)
	}
	pressSettings(t, &s, svc, "esc", "a")
	if got := s.draft.Indexers[1].Name; got != "indexer-2" {
		t.Fatalf("second name = %q, want indexer-2", got)
	}
	pressSettings(t, &s, svc, "esc")
	s.field = 1 // the second indexer's list row
	pressSettings(t, &s, svc, "x")
	if view := settingsView(s, 100, 20); !strings.Contains(view, "Remove indexer-2? y/n") {
		t.Fatalf("no remove prompt:\n%s", view)
	}
	pressSettings(t, &s, svc, "n")
	if len(s.draft.Indexers) != 2 {
		t.Fatal("n removed the indexer")
	}
	if strings.Contains(settingsView(s, 100, 20), "Remove") {
		t.Fatal("the prompt stayed up after n")
	}
	pressSettings(t, &s, svc, "x", "y")
	if len(s.draft.Indexers) != 1 || s.draft.Indexers[0].Name != "indexer" {
		t.Fatalf("after y = %+v", s.draft.Indexers)
	}
	if !s.dirty() {
		t.Fatal("adding and removing left the model clean")
	}
}

// Choice fields cycle with the arrows and space; they never open an editor.
func TestChoiceCycles(t *testing.T) {
	s := newSettings(config.Default())
	s.section, s.field = secDisplay, 0
	if s.draft.CoverProtocol != config.CoverAuto {
		t.Fatalf("covers = %q, want auto", s.draft.CoverProtocol)
	}
	pressSettings(t, &s, Services{}, "right", "right", "right")
	if s.draft.CoverProtocol != config.CoverAuto {
		t.Fatalf("after a full cycle covers = %q", s.draft.CoverProtocol)
	}
	pressSettings(t, &s, Services{}, " ")
	if s.draft.CoverProtocol != config.CoverKitty {
		t.Fatalf("space covers = %q, want kitty", s.draft.CoverProtocol)
	}
	pressSettings(t, &s, Services{}, "left")
	if s.draft.CoverProtocol != config.CoverKitty || !s.listFocus {
		t.Fatalf("left: covers %q, section list focused %v", s.draft.CoverProtocol, s.listFocus)
	}
	s.listFocus = false
	pressSettings(t, &s, Services{}, "enter")
	if s.editing != nil {
		t.Fatal("a choice field opened an editor")
	}
}

// A probe in flight reads "testing…" until its message arrives.
func TestProbeShowsTesting(t *testing.T) {
	release := make(chan struct{})
	svc := Services{Probe: func(context.Context, *config.Config, string) error {
		<-release
		return nil
	}}
	s := newSettings(config.Default())
	s.section, s.field = secDownloaders, 0
	pressSettings(t, &s, svc, "t") // collect() drops the blocked command
	if view := settingsView(s, 100, 20); !strings.Contains(view, "testing…") {
		t.Fatalf("no testing line:\n%s", view)
	}
	close(release)
}

// At 80×24 the screen stays inside the terminal.
func TestSettingsFitsAt80x24(t *testing.T) {
	cfg := config.Default()
	cfg.Indexers = []config.Indexer{
		{Name: "nzbgeek", Label: "NZBgeek", URL: "https://api.nzbgeek.info", APIKey: "k", Categories: []int{3030, 7010}},
		{Name: "althub", Label: "altHUB with a very long label", URL: "https://api.althub.co.za/api?t=query", Categories: []int{3030}},
	}
	s := newSettings(cfg)
	for sec := range settingsSections {
		s.section = sec
		for _, open := range []int{-1, 0} {
			s.open = open
			for _, focus := range []bool{true, false} {
				s.listFocus = focus
				for _, field := range []int{0, 3, 99} {
					s.field = field
					for _, size := range [][2]int{{40, 23}, {60, 23}, {80, 23}, {100, 23}, {140, 30}, {220, 40}} {
						lines := s.view(size[0], size[1], style{noColor: true})
						if len(lines) > size[1] {
							t.Fatalf("section %d open %d focus %v field %d at %v: %d lines",
								sec, open, focus, field, size, len(lines))
						}
						for _, l := range lines {
							if got := cells(l); got > size[0] {
								t.Fatalf("section %d open %d focus %v field %d at %v: %d cells in %q",
									sec, open, focus, field, size, got, l)
							}
						}
					}
				}
			}
		}
	}
}

// The hints line matches the spec and follows the screen state.
func TestSettingsHints(t *testing.T) {
	s := newSettings(config.Default())
	s.section, s.field = secSources, 0
	if got, want := s.hints(), "← sections · ↑↓ move · enter edit · t test · ctrl+s save"; got != want {
		t.Fatalf("hints = %q, want %q", got, want)
	}
	s.section = secIndexers
	if got, want := s.hints(), "← sections · enter edit · a add · x remove · i import · t test · ctrl+s save"; got != want {
		t.Fatalf("indexer hints = %q, want %q", got, want)
	}
	s.section = secDownloaders
	if got, want := s.hints(), "← sections · ↑↓ move · enter edit · i import · t test · ctrl+s save"; got != want {
		t.Fatalf("downloader hints = %q, want %q", got, want)
	}
	s.listFocus = true
	if got, want := s.hints(), "↑↓ section · → or enter open · ctrl+s save · esc home"; got != want {
		t.Fatalf("list hints = %q, want %q", got, want)
	}
	if s.consumesEsc() {
		t.Fatal("esc on the section list belongs to the app")
	}
	s.listFocus = false
	if !s.consumesEsc() {
		t.Fatal("esc in the form leads back to the section list")
	}
	s.section = secDownloaders
	pressSettings(t, &s, Services{}, "enter") // edit the focused text field
	if !strings.Contains(s.hints(), "enter done · tab next") {
		t.Fatalf("edit hints = %q", s.hints())
	}
	if !s.consumesEsc() {
		t.Fatal("esc during an edit belongs to the model")
	}
}

// Enter and space both open the editor on text, secret and colour rows;
// key rows arm press-to-capture instead. The secret editor still starts
// from an empty value, and choices cycle.
func TestSpaceOpensEditor(t *testing.T) {
	cfg := config.Default()
	cfg.SABnzbdAPIKey = "abcdef123456"
	s := newSettings(cfg)
	svc := Services{}
	openAt := func(name string) {
		t.Helper()
		pressSettings(t, &s, svc, "space")
		if s.editing == nil {
			t.Fatalf("space did not open the %s editor", name)
		}
		pressSettings(t, &s, svc, "esc")
	}
	s.section, s.field = secDownloaders, 0
	openAt("URL")
	if s.draft.QBittorrentURL != "" {
		t.Fatalf("cancelled URL = %q, want it restored", s.draft.QBittorrentURL)
	}
	s.section, s.field = secDownloaders, 6 // the stored API key
	pressSettings(t, &s, svc, "space")
	if s.editing == nil || s.draft.SABnzbdAPIKey != "" {
		t.Fatalf("secret editor started from %q, want empty", s.draft.SABnzbdAPIKey)
	}
	if view := settingsView(s, 100, 20); strings.Contains(view, "abcdef") {
		t.Fatalf("opening the secret editor leaked it:\n%s", view)
	}
	pressSettings(t, &s, svc, "esc")
	if s.draft.SABnzbdAPIKey != "abcdef123456" {
		t.Fatal("esc did not restore the secret")
	}
	s.section, s.field = secTheme, 0
	openAt("colour")
	s.section, s.field = secKeys, 0
	pressSettings(t, &s, svc, "enter")
	if s.editing != nil || s.capture == nil {
		t.Fatalf("enter on a key row must arm capture, not open an editor (editing %v, capture %v)", s.editing != nil, s.capture != nil)
	}
	pressSettings(t, &s, svc, "esc")
	if s.capture != nil {
		t.Fatal("esc did not cancel the capture")
	}
	s.section, s.field = secDisplay, 0
	pressSettings(t, &s, svc, "space")
	if s.editing != nil {
		t.Fatal("space opened an editor on a choice row")
	}
	if s.draft.CoverProtocol != config.CoverKitty {
		t.Fatalf("space covers = %q, want kitty", s.draft.CoverProtocol)
	}
}

// The save prompt leads with the question and wraps its service names onto
// extra lines instead of clipping them.
func TestSavePromptWraps(t *testing.T) {
	svc := Services{Save: func(*config.Config) error { return nil }}
	s := newSettings(config.Default())
	s.draft.AbookURL = "https://abook.link/book/"
	s.draft.AbookAPIKey = "abook_fixture_key"
	s.draft.BayURL = "https://audiobookbay.lu/"
	s.draft.QBittorrentURL = "http://localhost:8085"
	s.draft.SABnzbdURL = "http://localhost:9999"
	s.draft.SABnzbdAPIKey = "key"
	s.draft.AudiobookshelfURL = "http://127.0.0.1:13378"
	s.draft.AudiobookshelfAPIKey = "key"
	pressSettings(t, &s, svc, "ctrl+s")
	lines := s.view(80, 24, style{noColor: true})
	view := strings.Join(lines, "\n")
	if !strings.Contains(view, "Save anyway? y/n") {
		t.Fatalf("question clipped:\n%s", view)
	}
	for _, name := range []string{"abook.link", "AudioBookBay", "qBittorrent", "SABnzbd", "Audiobookshelf"} {
		if !strings.Contains(view, name) {
			t.Fatalf("%s missing from the prompt:\n%s", name, view)
		}
	}
	if len(lines) > 24 {
		t.Fatalf("%d lines at 80x24", len(lines))
	}
	for _, l := range lines {
		if got := cells(l); got > 80 {
			t.Fatalf("%d cells in %q", got, l)
		}
	}
	pressSettings(t, &s, svc, "n")
	if strings.Contains(settingsView(s, 80, 24), "Save anyway") {
		t.Fatal("n left the prompt up")
	}
}

// While editing, the cursor stays visible at the tail of a long value.
func TestEditTailVisible(t *testing.T) {
	s := newSettings(config.Default())
	s.draft.QBittorrentURL = strings.Repeat("x", 120)
	s.section, s.field = secDownloaders, 0
	pressSettings(t, &s, Services{}, "enter")
	for _, w := range []int{60, 80, 100} {
		lines := s.view(w, 20, style{noColor: true})
		row := ""
		for _, l := range lines {
			if strings.Contains(l, "▸") && strings.Contains(l, "URL") {
				row = l
			}
		}
		if !strings.Contains(row, "█") {
			t.Fatalf("cursor cut off at width %d: %q", w, row)
		}
		for _, l := range lines {
			if got := cells(l); got > w {
				t.Fatalf("%d cells at width %d in %q", got, w, l)
			}
		}
	}
}

// Bracketed paste inserts into the focused field, opening its editor first;
// line breaks are stripped and secrets stay hidden.
func TestPasteIntoFields(t *testing.T) {
	cfg := config.Default()
	cfg.SABnzbdAPIKey = "abcdef123456"
	s := newSettings(cfg)
	svc := Services{}
	s.section, s.field = secDownloaders, 6
	s, _ = s.update(tea.PasteMsg{Content: "abc\r\n123\n"}, svc)
	if s.editing == nil {
		t.Fatal("paste did not open the editor")
	}
	if got := s.draft.SABnzbdAPIKey; got != "abc123" {
		t.Fatalf("pasted secret = %q, want abc123", got)
	}
	pressSettings(t, &s, svc, "enter")
	for _, w := range []int{80, 100, 140} {
		view := settingsView(s, w, 20)
		if strings.Contains(view, "abc123") || !strings.Contains(view, "set · 6 chars") {
			t.Fatalf("pasted secret rendered at width %d:\n%s", w, view)
		}
	}
	// Text fields at rest take the paste as their new value.
	s.section, s.field = secSources, 0
	s, _ = s.update(tea.PasteMsg{Content: "https://abook.link/"}, svc)
	if got := s.draft.AbookURL; got != "https://abook.link/" {
		t.Fatalf("pasted URL = %q", got)
	}
	pressSettings(t, &s, svc, "enter")
	// Choice rows and the section pane ignore pastes.
	s.section, s.field = secDisplay, 0
	s, _ = s.update(tea.PasteMsg{Content: "kitty"}, svc)
	if s.editing != nil || s.draft.CoverProtocol != config.CoverAuto {
		t.Fatal("paste edited a choice row")
	}
	s.listFocus = true
	s.section, s.field = secSources, 1
	s, _ = s.update(tea.PasteMsg{Content: "user"}, svc)
	if s.editing != nil || s.draft.AbookAPIKey != "" {
		t.Fatal("paste edited from the section pane")
	}
	// Key rows capture a press instead; a paste does nothing to them.
	s.listFocus = false
	s.section, s.field = secKeys, 0
	s, _ = s.update(tea.PasteMsg{Content: "enter"}, svc)
	if s.editing != nil || s.capture != nil || s.draft.Keys.Search != config.Default().Keys.Search {
		t.Fatal("paste edited a key row")
	}
}

func TestSourcesAbooklinkAPIKeyAndNote(t *testing.T) {
	s := newSettings(config.Default())
	s.section, s.listFocus = secSources, false

	var labels []string
	for _, r := range s.rows() {
		if r.target == "abooklink" {
			labels = append(labels, r.label)
		}
	}
	if !reflect.DeepEqual(labels, []string{"URL", "API key"}) {
		t.Fatalf("abooklink rows = %v, want [URL API key]", labels)
	}

	const note = `abook.link needs a "Look up and unlock" key`
	if view := settingsView(s, 120, 24); strings.Contains(view, note) {
		t.Fatalf("note shown before URL is set:\n%s", view)
	}

	s.draft.AbookURL = "https://abook.link/book/"
	for _, w := range []int{80, 120} {
		if view := settingsView(s, w, 24); !strings.Contains(view, note) {
			t.Fatalf("missing key note at width %d:\n%s", w, view)
		}
	}
	for _, w := range []int{40, 60, 100} {
		for _, l := range s.view(w, 24, style{noColor: true}) {
			if got := cells(l); got > w {
				t.Fatalf("width %d: %d cells in %q", w, got, l)
			}
		}
	}

	// Committing a value without the abook_ prefix is refused.
	s.field = 1 // abook.link API key
	pressSettings(t, &s, Services{}, "enter", "n", "o", "p", "e", "enter")
	if s.editing == nil || s.err == "" {
		t.Fatalf("invalid API key committed: editing=%v err=%q", s.editing != nil, s.err)
	}
	if strings.Contains(s.err, "nope") {
		t.Fatalf("error echoed typed key: %q", s.err)
	}

	// Clearing and pasting a valid key commits and clears the note.
	pressSettings(t, &s, Services{}, "ctrl+u")
	s = s.paste("abook_valid_key")
	pressSettings(t, &s, Services{}, "enter")
	if s.editing != nil || s.err != "" || s.draft.AbookAPIKey != "abook_valid_key" {
		t.Fatalf("valid key failed commit: editing=%v err=%q key=%q", s.editing != nil, s.err, s.draft.AbookAPIKey)
	}
	view := settingsView(s, 120, 24)
	if strings.Contains(view, note) {
		t.Fatalf("note still shown after key was set:\n%s", view)
	}
	if strings.Contains(view, "abook_valid_key") || !strings.Contains(view, "set · 15 chars") {
		t.Fatalf("API key rendered unexpectedly:\n%s", view)
	}
}
