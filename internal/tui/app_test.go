package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/config"
)

func TestShellNavigation(t *testing.T) {
	m := NewApp(&config.Config{Exists: true, CoverProtocol: config.CoverNone}, true)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	view := updated.View().Content
	if !strings.Contains(view, "yorkie") || strings.ContainsRune(view, '\x1b') {
		t.Fatal("narrow no-color home view is missing its plain wordmark")
	}
	updated, _ = updated.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF4}))
	if !strings.Contains(updated.View().Content, "AudioBookBay   not configured") {
		t.Fatal("F4 did not open source configuration")
	}
	updated, _ = updated.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF1}))
	if !strings.Contains(updated.View().Content, "yorkie") {
		t.Fatal("F1 did not return to the home screen")
	}
}
