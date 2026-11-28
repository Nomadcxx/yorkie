package tui

import (
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/config"
)

// A secret the process environment overrides says where its value comes
// from, shows neither value, and refuses every edit.
func TestEnvOverriddenSecretRowIsReadOnly(t *testing.T) {
	cfg := config.Default()
	cfg.SABnzbdURL = "http://localhost:9999"
	cfg.SABnzbdAPIKey = "env-secret-abc"
	cfg.EnvOverrides = map[string]config.EnvOverride{
		"downloaders.sabnzbd.api_key": {Var: "SABNZBD_API_KEY", FileValue: "file-key-xyz"},
	}
	s := newSettings(cfg)
	s.section, s.open, s.listFocus = secDownloaders, -1, false
	s.field = 6 // SABnzbd API key
	for _, w := range []int{50, 80, 100, 140} {
		view := settingsView(s, w, 20)
		if !strings.Contains(view, "from $SABNZBD_API_KEY") {
			t.Fatalf("width %d: the row does not say where its value comes from:\n%s", w, view)
		}
		if strings.Contains(view, "env-secret-abc") || strings.Contains(view, "file-key-xyz") {
			t.Fatalf("width %d: an overridden value leaked into the view:\n%s", w, view)
		}
	}
	// Enter, typing and ctrl+u all leave the environment's value alone.
	pressSettings(t, &s, Services{}, "enter", "z", "enter", "ctrl+u")
	if s.editing != nil {
		t.Fatal("an editor opened on an environment-owned field")
	}
	if s.draft.SABnzbdAPIKey != "env-secret-abc" {
		t.Fatalf("the environment value changed to %q", s.draft.SABnzbdAPIKey)
	}
	// A paste into the row is refused too.
	if next := s.paste("pasted-secret"); next.editing != nil || next.draft.SABnzbdAPIKey != "env-secret-abc" {
		t.Fatal("paste reached an environment-owned field")
	}
}

// Text rows, the covers choice and indexer rows lock the same way, and an
// ordinary row next to them stays editable.
func TestEnvOverriddenRowsRefuseEveryEdit(t *testing.T) {
	cfg := config.Default()
	cfg.SABnzbdURL = "http://env-host.invalid"
	cfg.CoverProtocol = config.CoverNone
	cfg.Indexers = []config.Indexer{{Name: "althub", Label: "altHUB",
		URL: "https://api.althub.co.za", APIKey: "env-alt-key", Categories: []int{3030}}}
	cfg.EnvOverrides = map[string]config.EnvOverride{
		"downloaders.sabnzbd.url": {Var: "SABNZBD_URL", FileValue: "http://localhost:9999"},
		"display.covers":          {Var: "YORKIE_COVER_PROTOCOL", FileValue: "auto"},
		"indexers.althub.api_key": {Var: "ALTHUB_API_KEY", FileValue: "file-alt-key"},
	}
	s := newSettings(cfg)
	s.open, s.listFocus = -1, false

	s.section, s.field = secDownloaders, 5 // SABnzbd URL
	view := settingsView(s, 100, 20)
	if !strings.Contains(view, "from $SABNZBD_URL") || strings.Contains(view, "env-host") {
		t.Fatalf("the URL row does not show its environment source:\n%s", view)
	}
	pressSettings(t, &s, Services{}, "enter", "z", "enter")
	if s.draft.SABnzbdURL != "http://env-host.invalid" || s.editing != nil {
		t.Fatal("the environment-owned URL row accepted an edit")
	}
	// The row below it is not locked and still edits.
	pressSettings(t, &s, Services{}, "down", "enter", "9", "enter")
	if s.draft.SABnzbdAPIKey != "9" {
		t.Fatalf("an ordinary row stopped accepting edits: %q", s.draft.SABnzbdAPIKey)
	}

	s.section, s.field = secDisplay, 0 // Covers
	view = settingsView(s, 100, 20)
	if !strings.Contains(view, "from $YORKIE_COVER_PROTOCOL") {
		t.Fatalf("the covers row does not show its environment source:\n%s", view)
	}
	pressSettings(t, &s, Services{}, "right", "enter", "left")
	if s.draft.CoverProtocol != config.CoverNone {
		t.Fatalf("the covers choice moved to %q", s.draft.CoverProtocol)
	}

	s.section, s.open, s.field = secIndexers, 0, 4 // althub API key
	view = settingsView(s, 100, 20)
	if !strings.Contains(view, "from $ALTHUB_API_KEY") || strings.Contains(view, "env-alt-key") {
		t.Fatalf("the indexer row does not show its environment source:\n%s", view)
	}
	pressSettings(t, &s, Services{}, "enter", "z", "enter")
	if s.draft.Indexers[0].APIKey != "env-alt-key" || s.editing != nil {
		t.Fatal("the environment-owned indexer key accepted an edit")
	}
}
