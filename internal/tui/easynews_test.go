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
	if got := strings.Join(labels[:4], ","); got != "URL,API key,Username,Password" {
		t.Fatalf("rows %s", got)
	}
	s.field = 2 // the username row, for its help
	view := settingsView(s, 100, 24)
	if !strings.Contains(view, "finds abook.link posts too old for the free indexes") || !strings.Contains(view, "EasyNews") || !strings.Contains(view, "9 chars") || strings.Contains(view, "easy-pass") {
		t.Fatalf("view:\n%s", view)
	}
	if err := lockedNameField().check("easynews"); err == nil {
		t.Error("a new indexer took the reserved name")
	}
}
