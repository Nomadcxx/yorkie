package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/config"
)

// typed splits text into one key press per character.
func typed(text string) []string { return strings.Split(text, "") }

// The section list and the form sit side by side on an ordinary 80-column
// terminal, F5 starts on the list, and the arrows move between the two.
func TestSettingsNavigationByArrows(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	h := newHarness(t, 80)
	h.press("f5")
	if view := h.view(); !strings.Contains(view, "Downloaders") || !strings.Contains(view, "EasyNews") {
		t.Fatalf("80 columns do not show both panes:\n%s", view)
	}
	h.send(settingsKey("down"))
	h.send(settingsKey("down"))
	h.send(settingsKey("right"))
	if s := h.app().settings; s.section != secDownloaders || s.listFocus {
		t.Fatalf("right: section %d, list focus %v", s.section, s.listFocus)
	}
	h.press("down")
	h.send(settingsKey("left"))
	if s := h.app().settings; !s.listFocus || s.section != secDownloaders {
		t.Fatalf("left: section %d, list focus %v", s.section, s.listFocus)
	}
	// Esc steps out one level at a time: form, list, Home.
	h.press("enter", "esc")
	if a := h.app(); a.screen != screenSettings || !a.settings.listFocus {
		t.Fatalf("esc in the form: screen %d, list focus %v", a.screen, a.settings.listFocus)
	}
	h.press("esc")
	if a := h.app(); a.screen != screenHome {
		t.Fatalf("esc on the list: screen %d, want Home", a.screen)
	}
}

// Every hint line fits 80 columns, and the form always names the way back.
func TestSettingsHintsFit(t *testing.T) {
	for sec := range settingsSections {
		for _, list := range []bool{true, false} {
			s := newSettings(config.Default())
			s.section, s.listFocus = sec, list
			if got := s.hints(); cells(got) > 80 || (!list && !strings.Contains(got, "← sections")) {
				t.Errorf("section %d list %v: %d cells in %q", sec, list, cells(got), got)
			}
		}
	}
}

// The editor's cursor moves, so the middle of a value can be corrected.
func TestEditInTheMiddle(t *testing.T) {
	s := newSettings(config.Default())
	s.draft.QBittorrentURL = "http://lcalhost:8080"
	s.section = secDownloaders
	pressSettings(t, &s, Services{}, "enter")
	s.editing.at = len("http://l")
	pressSettings(t, &s, Services{}, "o", "right", "left", "enter")
	if got := s.draft.QBittorrentURL; got != "http://localhost:8080" {
		t.Fatalf("inserted: %q", got)
	}
	pressSettings(t, &s, Services{}, "enter", "left", "backspace", "enter")
	if got := s.draft.QBittorrentURL; got != "http://localhost:800" {
		t.Fatalf("backspace before the last character: %q", got)
	}
	// The cursor stays on screen wherever it is in a long value.
	s.draft.QBittorrentURL = "http://a/" + strings.Repeat("x", 200)
	pressSettings(t, &s, Services{}, "enter")
	for _, at := range []int{0, 60, 209} {
		s.editing.at = at
		for _, w := range []int{40, 80} {
			view := settingsView(s, w, 20)
			if !strings.Contains(view, "█") {
				t.Fatalf("cursor %d lost at width %d:\n%s", at, w, view)
			}
		}
	}
}

// Tab keeps a value and opens the next field, so a login is one pass.
func TestTabFillsTheForm(t *testing.T) {
	s := newSettings(config.Default())
	s.section, s.field = secSources, 4 // EasyNews username
	keys := append([]string{"enter"}, typed("me")...)
	keys = append(append(keys, "tab"), typed("pw")...)
	pressSettings(t, &s, Services{}, append(keys, "enter")...)
	if s.draft.EasyNewsUsername != "me" || s.draft.EasyNewsPassword != "pw" || s.editing != nil {
		t.Fatalf("login %q / %q, editing %v", s.draft.EasyNewsUsername, s.draft.EasyNewsPassword, s.editing != nil)
	}
}

// A bad address is refused when it is entered, with the reason under it, and
// a paste at rest replaces the old value rather than joining it.
func TestAddressCheckedOnEntry(t *testing.T) {
	s := newSettings(config.Default())
	s.draft.SABnzbdURL = "http://old:1"
	s.section, s.field = secDownloaders, 5
	s = s.paste("localhost:8080 ")
	pressSettings(t, &s, Services{}, "enter")
	if s.editing == nil || !strings.Contains(settingsView(s, 100, 24), "Needs a full address") {
		t.Fatalf("a bad address was accepted:\n%s", settingsView(s, 100, 24))
	}
	pressSettings(t, &s, Services{}, "esc")
	if s.draft.SABnzbdURL != "http://old:1" {
		t.Fatalf("esc left %q", s.draft.SABnzbdURL)
	}
	s = s.paste(" http://new:2 ")
	pressSettings(t, &s, Services{}, "enter")
	if s.draft.SABnzbdURL != "http://new:2" {
		t.Fatalf("pasted over: %q", s.draft.SABnzbdURL)
	}
}

// Text over the limit is refused whole, not silently cut short.
func TestLongPasteRefused(t *testing.T) {
	s := newSettings(config.Default())
	s.section, s.field = secDownloaders, 6
	s = s.paste(strings.Repeat("k", editMax+1))
	if s.draft.SABnzbdAPIKey != "" || !strings.Contains(s.err, "Too long") {
		t.Fatalf("kept %d characters, err %q", len(s.draft.SABnzbdAPIKey), s.err)
	}
}

// A refused save goes to the field that needs work and says so in the
// screen's own words.
func TestInvalidSaveGoesToField(t *testing.T) {
	for name, c := range map[string]struct {
		change         func(*config.Config)
		section, field int
		want           string
	}{
		"half a login":   {func(c *config.Config) { c.EasyNewsUsername = "me" }, secSources, 5, "EasyNews requires both"},
		"missing key":    {func(c *config.Config) { c.SABnzbdURL = "http://a" }, secDownloaders, 6, "SABnzbd URL and SABnzbd API key must be set together"},
		"missing URL":    {func(c *config.Config) { c.AudiobookshelfAPIKey = "k" }, secLibrary, 0, "must be set together"},
		"path root pair": {func(c *config.Config) { c.SABnzbdPathRoot = "/a" }, secLibrary, 3, "Audiobookshelf Path root"},
		"indexer key": {func(c *config.Config) {
			c.Indexers = []config.Indexer{{Name: "geek", Label: "Geek", URL: "http://a"}}
		}, secIndexers, 4, "Geek url and api_key must be set together"},
	} {
		s := newSettings(config.Default())
		s.listFocus = true
		c.change(s.draft)
		pressSettings(t, &s, Services{}, "ctrl+s")
		if s.section != c.section || s.field != c.field || s.listFocus || !strings.Contains(s.err, c.want) {
			t.Errorf("%s: section %d field %d list %v err %q", name, s.section, s.field, s.listFocus, s.err)
		}
	}
}

// Unsaved changes are named and marked, and ctrl+r takes them all back.
func TestUnsavedChangesShownAndUndone(t *testing.T) {
	s := newSettings(config.Default())
	s.section, s.field = secDownloaders, 3
	pressSettings(t, &s, Services{}, "enter", "x", "enter")
	view := settingsView(s, 100, 24)
	if !strings.Contains(view, "Unsaved changes in Downloaders") || !strings.Contains(view, "▸•Category") || !strings.Contains(view, "▸•Downloaders") {
		t.Fatalf("the change is not marked:\n%s", view)
	}
	pressSettings(t, &s, Services{}, "ctrl+r", "n")
	if !s.dirty() {
		t.Fatal("n undid the change")
	}
	pressSettings(t, &s, Services{}, "ctrl+r", "y")
	if s.dirty() || strings.Contains(settingsView(s, 100, 24), "Unsaved") {
		t.Fatal("y kept the change")
	}
}

// Ctrl+S works from inside an editor, and t on the prompt tests what changed
// and saves only when it all passes.
func TestSaveFromEditorAndTestFirst(t *testing.T) {
	var saves int
	var probeErr error
	svc := Services{
		Save:  func(*config.Config) error { saves++; return nil },
		Probe: func(context.Context, *config.Config, string) error { return probeErr },
	}
	s := newSettings(config.Default())
	s.section = secDownloaders
	pressSettings(t, &s, svc, append(append([]string{"enter"}, typed("http://a")...), "ctrl+s")...)
	if s.confirming != confirmSave || s.editing != nil {
		t.Fatalf("ctrl+s in an editor: confirming %d", s.confirming)
	}
	probeErr = errors.New("refused")
	pressSettings(t, &s, svc, "t")
	if saves != 0 || s.confirming != confirmSave || !strings.Contains(s.confirmText, "failed: qBittorrent") {
		t.Fatalf("a failed test: %d saves, prompt %q", saves, s.confirmText)
	}
	probeErr = nil
	pressSettings(t, &s, svc, "t")
	if saves != 1 || s.dirty() || s.confirming != confirmNone {
		t.Fatalf("passing tests: %d saves, dirty %v", saves, s.dirty())
	}
}

// Every field says what it wants.
func TestEveryFieldHasHelp(t *testing.T) {
	fields := append([]settingsField(nil), indexerFields...)
	for _, sec := range settingsSections {
		fields = append(fields, sec.fields...)
	}
	for _, f := range fields {
		if f.help == "" {
			t.Errorf("%s %q has no help", f.target, f.label)
		}
	}
}
