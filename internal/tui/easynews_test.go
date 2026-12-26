package tui

import (
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/config"
)

func TestSettingsShowsEasyNews(t *testing.T) {
	s := newSettings(config.Default())
	s.section, s.listFocus = secSources, false
	s.draft.EasyNewsUsername, s.draft.EasyNewsPassword = "easy-user", "easy-pass"
	var labels []string
	for _, r := range s.rows() {
		labels = append(labels, r.label)
	}
	if got := strings.Join(labels[:6], ","); got != "URL,API key,Username,Password,Username,Password" {
		t.Fatalf("rows %s", got)
	}
	s.field = 4 // the username row, for its help
	view := settingsView(s, 100, 24)
	if !strings.Contains(view, "finds abook.link posts the free indexes miss") || !strings.Contains(view, "EasyNews") || !strings.Contains(view, "9 chars") || strings.Contains(view, "easy-pass") {
		t.Fatalf("view:\n%s", view)
	}
	// A short screen says that fields are hidden, until the last one shows.
	s.field = 0
	if view := settingsView(s, 80, 20); !strings.Contains(view, "↓ ") || !strings.Contains(view, " more") {
		t.Fatalf("no sign of the hidden fields:\n%s", view)
	}
	s.field = len(s.rows()) - 1
	if view := settingsView(s, 80, 20); strings.Contains(view, " more") {
		t.Fatalf("still says more at the end:\n%s", view)
	}
	for _, name := range []string{"nzbking", "easynews"} {
		if err := lockedNameField().check(name); err == nil {
			t.Errorf("a new indexer took the reserved name %s", name)
		}
	}
}
