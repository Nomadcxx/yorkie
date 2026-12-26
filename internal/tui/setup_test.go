package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Nomadcxx/yorkie/internal/config"
)

// sendSetup presses keys on the setup screen, running the commands the
// presses return back through the model.
func sendSetup(t *testing.T, m setupModel, keys ...string) setupModel {
	t.Helper()
	for _, k := range keys {
		next, cmd := m.Update(settingsKey(k))
		m = next.(setupModel)
		for _, msg := range collect(cmd) {
			next, _ = m.Update(msg)
			m = next.(setupModel)
		}
	}
	return m
}

// The setup screen is the settings form with a one-line title above the
// panes and the settings hint line below. It starts on a machine with no
// configuration at all, so the first-run note is up, and nothing renders
// around it: no tabs, no other screens.
func TestSetupFirstView(t *testing.T) {
	cfg := config.Default()
	if cfg.Exists {
		t.Fatal("the default config reports an existing file")
	}
	m := NewSetup(cfg, true, Services{}).(setupModel)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	view := next.View().Content
	for _, want := range []string{"Yorkie setup", firstRunWelcome, "ctrl+s save"} {
		if !strings.Contains(view, want) {
			t.Errorf("no %q in the first view:\n%s", want, view)
		}
	}
	if strings.Contains(view, "F5 Settings") {
		t.Errorf("setup renders the tab bar:\n%s", view)
	}
}

// q quits: at once on a clean draft, after a discard question on a dirty
// one. The exit status is 1 only when a first run ends without a save;
// Ctrl+C always leaves at once, following the same rule.
func TestSetupQuitCodes(t *testing.T) {
	quiet := Services{Save: func(*config.Config) error { return nil }}
	onDisk := config.Default()
	onDisk.Exists = true

	m := NewSetup(config.Default(), true, quiet).(setupModel)
	if _, cmd := m.Update(settingsKey("q")); !isQuit(cmd) {
		t.Fatal("q on a clean first run did not quit")
	}
	if m.ExitCode() != 1 {
		t.Errorf("quit unsaved on a first run exits %d, want 1", m.ExitCode())
	}

	m = NewSetup(onDisk, true, quiet).(setupModel)
	if _, cmd := m.Update(settingsKey("q")); !isQuit(cmd) {
		t.Fatal("q with an existing config did not quit")
	}
	if m.ExitCode() != 0 {
		t.Errorf("quit unsaved with an existing config exits %d, want 0", m.ExitCode())
	}

	// A save makes a first run end in success, and the welcome gives way.
	saved := sendSetup(t, NewSetup(config.Default(), true, quiet).(setupModel), "ctrl+s")
	if _, cmd := saved.Update(settingsKey("q")); !isQuit(cmd) {
		t.Fatal("q after a save did not quit")
	}
	if saved.ExitCode() != 0 {
		t.Errorf("quit after a save exits %d, want 0", saved.ExitCode())
	}
	if strings.Contains(saved.View().Content, firstRunWelcome) {
		t.Errorf("the welcome survived the first save:\n%s", saved.View().Content)
	}

	// A dirty draft asks first; n cancels the question and keeps the draft.
	dirty := sendSetup(t, NewSetup(config.Default(), true, quiet).(setupModel), "enter", "down", "down", "enter", "z", "enter")
	next, cmd := dirty.Update(settingsKey("q"))
	if cmd != nil {
		t.Fatal("q on a dirty draft quit without asking")
	}
	dirty = next.(setupModel)
	if !strings.Contains(dirty.View().Content, "Discard unsaved settings? y/n") {
		t.Fatalf("no discard prompt:\n%s", dirty.View().Content)
	}
	next, cmd = dirty.Update(settingsKey("n"))
	dirty = next.(setupModel)
	if cmd != nil {
		t.Fatal("n answered the prompt with a quit")
	}
	if !dirty.settings.dirty() {
		t.Fatal("n discarded the draft")
	}
	next, _ = dirty.Update(settingsKey("q"))
	dirty = next.(setupModel)
	_, cmd = dirty.Update(settingsKey("y"))
	if !isQuit(cmd) {
		t.Fatal("y after the prompt did not quit")
	}
	if dirty.ExitCode() != 1 {
		t.Errorf("a discarded first run exits %d, want 1", dirty.ExitCode())
	}

	// A save earlier in the session still counts after a later discard.
	edited := sendSetup(t, saved, "enter", "down", "down", "enter", "z", "enter")
	if edited.ExitCode() != 0 {
		t.Errorf("a discarded edit after a save exits %d, want 0", edited.ExitCode())
	}

	// Ctrl+C quits even mid-edit, unsaved first run notwithstanding.
	editing := sendSetup(t, NewSetup(config.Default(), true, quiet).(setupModel), "enter")
	_, cmd = editing.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if !isQuit(cmd) {
		t.Fatal("ctrl+c while editing did not quit")
	}
	if editing.ExitCode() != 1 {
		t.Errorf("ctrl+c unsaved on a first run exits %d, want 1", editing.ExitCode())
	}
}
