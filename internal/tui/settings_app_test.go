package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Nomadcxx/yorkie/internal/config"
)

// pumpApp drives the app with one message and feeds back what its command
// returns, so tests never sleep.
func pumpApp(t *testing.T, a App, msg tea.Msg) App {
	t.Helper()
	next, cmd := a.Update(msg)
	app, ok := next.(App)
	if !ok {
		t.Fatal("Update returned a different model")
	}
	for _, m := range collect(cmd) {
		app = pumpApp(t, app, m)
	}
	return app
}

// pressApp sends key presses to a bare App through Update.
func pressApp(t *testing.T, a App, keys ...string) App {
	t.Helper()
	for _, k := range keys {
		a = pumpApp(t, a, settingsKey(k))
	}
	return a
}

// With no saved config file the app opens on Settings and says what to do.
func TestFirstRunOpensSettings(t *testing.T) {
	fresh := NewApp(&config.Config{CoverProtocol: config.CoverNone}, true)
	if fresh.screen != screenSettings {
		t.Fatalf("first run starts on screen %d, want Settings", fresh.screen)
	}
	wide := pumpApp(t, fresh, tea.WindowSizeMsg{Width: 120, Height: 24})
	view := wide.View().Content
	if !strings.Contains(view, "Welcome to Yorkie. Set up at least one source and one downloader, then save with Ctrl+S.") {
		t.Fatalf("no first-run welcome:\n%s", view)
	}
	if !strings.Contains(view, "[F5 Settings]") {
		t.Fatalf("the Settings tab is not marked active:\n%s", view)
	}
	loaded := NewApp(&config.Config{Exists: true, CoverProtocol: config.CoverNone}, true)
	if loaded.screen != screenHome {
		t.Fatalf("an existing config starts on screen %d, want Home", loaded.screen)
	}
}

// F5 shows Settings; its draft survives switching away and back, at rest Tab
// cycles screens, and from the section pane Tab returns to the form.
func TestF5ShowsSettingsAndKeepsDraft(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f5")
	if a := h.app(); a.screen != screenSettings {
		t.Fatalf("f5: screen %d, want Settings", a.screen)
	}
	if !strings.Contains(h.view(), "[F5 Settings]") {
		t.Fatalf("f5 does not mark the tab:\n%s", h.view())
	}
	h.press("enter", "z", "enter")
	if !h.app().settings.dirty() {
		t.Fatal("editing a field did not make the draft dirty")
	}
	h.press("f2", "f5")
	a := h.app()
	if a.screen != screenSettings {
		t.Fatalf("f5 back: screen %d, want Settings", a.screen)
	}
	if got := a.settings.draft.AbookURL; got != "z" {
		t.Fatalf("the draft did not survive the tab switch: %q, want z", got)
	}
	if !a.settings.dirty() {
		t.Fatal("the draft is clean after returning")
	}
	h.press("tab")
	if b := h.app(); b.screen != screenHome {
		t.Fatalf("tab at rest on Settings: screen %d, want Home", b.screen)
	}
	h.press("f5")
	if b := h.app(); !b.settings.dirty() || b.settings.draft.AbookURL != "z" {
		t.Fatal("the draft did not survive the tab cycle")
	}
	b := h.app()
	b.settings.listFocus = true
	h.model = b
	h.press("tab")
	if b := h.app(); b.screen != screenSettings || b.settings.listFocus {
		t.Fatalf("tab from the section pane: screen %d, list focus %v", b.screen, b.settings.listFocus)
	}
}

// q on a dirty Settings asks before discarding; on a clean one it quits.
func TestQuitOnDirtySettings(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	a := NewApp(cfg, true).WithServices(context.Background(), Services{})
	a = pressApp(t, a, "f5", "enter", "z", "enter")
	next, cmd := a.Update(settingsKey("q"))
	if cmd != nil {
		t.Fatal("q on a dirty draft quit without asking")
	}
	a = next.(App)
	if !strings.Contains(a.View().Content, "Discard unsaved settings? y/n") {
		t.Fatalf("no discard prompt:\n%s", a.View().Content)
	}
	if a.screen != screenSettings {
		t.Fatal("the discard prompt left the screen")
	}
	a = pressApp(t, a, "n")
	if strings.Contains(a.View().Content, "Discard unsaved settings") {
		t.Fatalf("n left the prompt up:\n%s", a.View().Content)
	}
	if !a.settings.dirty() {
		t.Fatal("n discarded the draft")
	}
	a = pressApp(t, a, "q")
	_, cmd = a.Update(settingsKey("y"))
	if cmd == nil {
		t.Fatal("y after the prompt did not quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("y after the prompt did not quit")
	}
	b := NewApp(cfg, true).WithServices(context.Background(), Services{})
	b = pressApp(t, b, "f5")
	_, cmd = b.Update(settingsKey("q"))
	if cmd == nil {
		t.Fatal("q on a clean draft did not quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q on a clean draft did not quit")
	}
}

// A save hands the config to Rebuild, adopts the result and says so.
func TestSaveRebuildsServices(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	var savedCfg *config.Config
	rebuilt := Services{Sources: []SourceInfo{{Name: "audiobookbay", Label: "Bay Two"}}}
	svc := Services{Covers: noCovers{}, Open: func(string) error { return nil }}
	svc.Save = func(c *config.Config) error { savedCfg = c; return nil }
	svc.Rebuild = func(context.Context, *config.Config) (Services, error) { return rebuilt, nil }
	a := NewApp(cfg, true).WithServices(context.Background(), svc)
	a = pressApp(t, a, "f5", "ctrl+s")
	if savedCfg == nil {
		t.Fatal("ctrl+s did not save a clean draft")
	}
	if a.config != savedCfg {
		t.Fatal("the app kept the old config after a save")
	}
	if got := a.displayName("audiobookbay"); got != "Bay Two" {
		t.Fatalf("the rebuilt sources are not in use: %q", got)
	}
	if a.svc.Covers == nil || a.svc.Open == nil || a.svc.Save == nil || a.svc.Rebuild == nil {
		t.Fatal("a rebuild that omits the service seams dropped them")
	}
	if a.settings.dirty() {
		t.Fatal("the model stayed dirty after a save")
	}
	if !strings.Contains(a.View().Content, "Settings saved") {
		t.Fatalf("no saved toast:\n%s", a.View().Content)
	}
}

// A failed Rebuild leaves services, config and palette as they were.
func TestRebuildFailureKeepsOldServices(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	old := Services{
		Sources: []SourceInfo{{Name: "audiobookbay", Label: "Original"}},
		Open:    func(string) error { return nil },
	}
	old.Save = func(*config.Config) error { return nil }
	old.Rebuild = func(context.Context, *config.Config) (Services, error) {
		return Services{}, errors.New("downloader unreachable")
	}
	a := NewApp(cfg, true).WithServices(context.Background(), old)
	before := a.config
	a = pressApp(t, a, "f5", "ctrl+s")
	if a.config != before {
		t.Fatal("a failed rebuild changed the config")
	}
	if got := a.displayName("audiobookbay"); got != "Original" {
		t.Fatalf("a failed rebuild replaced the sources: %q", got)
	}
	if !strings.Contains(a.View().Content, "downloader unreachable") {
		t.Fatalf("the rebuild error was not shown:\n%s", a.View().Content)
	}
}

// The Theme section previews draft colours in boxes that always fit.
func TestThemePreviewUsesDraft(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	s := newSettings(cfg)
	s.section, s.field = secTheme, 0
	s.draft.Theme.List = [2]config.Colour{"#ff00aa", "#00ff11"}
	s.draft.Theme.Details = [2]config.Colour{"#010203", "#040506"}
	st := style{p: themePalette(cfg, nil)}
	view := strings.Join(s.view(120, 24, st), "\n")
	if !strings.Contains(view, "Dune — Frank Herbert") || !strings.Contains(view, "Hyperion — Dan Simmons") {
		t.Fatalf("no sample list rows:\n%s", view)
	}
	// The unfocused border hues of both preview boxes come from the draft.
	if !strings.Contains(view, "38;2;0;255;17") || !strings.Contains(view, "38;2;4;5;6") {
		t.Fatalf("the preview does not use the draft colours:\n%s", view)
	}
	// An invalid draft colour falls back to the palette in use.
	s.draft.Theme.List[0] = "oops"
	view = strings.Join(s.view(120, 24, st), "\n")
	if strings.Contains(view, "38;2;255;0;170") {
		t.Fatal("an invalid draft colour reached the preview")
	}
	if !strings.Contains(view, "Dune — Frank Herbert") {
		t.Fatalf("the preview disappeared with an invalid colour:\n%s", view)
	}
	// There is no room for it on a very narrow screen.
	if lines := s.themePreview(30, st); lines != nil {
		t.Fatalf("a preview of %d lines at width 30", len(lines))
	}
	// And even at 80×22 the whole screen still fits.
	lines := s.view(80, 22, st)
	if len(lines) > 22 {
		t.Fatalf("%d lines at 80x22", len(lines))
	}
	for _, l := range lines {
		if got := cells(l); got > 80 {
			t.Fatalf("%d cells at 80x22 in %q", got, l)
		}
	}
	if !strings.Contains(strings.Join(lines, "\n"), "Dune — Frank Herbert") {
		t.Fatal("no preview at 80x22")
	}
}

// Enter on a key row arms press-to-capture; fixed and taken keys are
// rejected with a message, esc cancels, and the rebind lands in the draft.
func TestKeyCaptureRejectsFixedKey(t *testing.T) {
	s := newSettings(config.Default())
	svc := Services{}
	s.section, s.field = secKeys, 0 // Search
	pressSettings(t, &s, svc, "enter")
	if s.editing != nil {
		t.Fatal("enter opened an editor on a key row")
	}
	if s.capture == nil {
		t.Fatal("enter did not arm key capture")
	}
	if view := settingsView(s, 100, 20); !strings.Contains(view, "press a key") {
		t.Fatalf("no capture prompt in the view:\n%s", view)
	}
	pressSettings(t, &s, svc, "tab")
	if s.err != "tab can't be rebound" {
		t.Fatalf("fixed key message = %q", s.err)
	}
	if s.capture == nil {
		t.Fatal("a rejection cancelled the capture")
	}
	if got := s.draft.Keys.Search; got != config.Default().Keys.Search {
		t.Fatalf("a rejected press changed the binding to %q", got)
	}
	pressSettings(t, &s, svc, "d")
	if s.err != "d is taken by Download" {
		t.Fatalf("taken key message = %q", s.err)
	}
	pressSettings(t, &s, svc, "C")
	if s.err != "C is taken by Open cover" {
		t.Fatalf("cover alias message = %q", s.err)
	}
	pressSettings(t, &s, svc, "esc")
	if s.capture != nil {
		t.Fatal("esc did not cancel the capture")
	}
	if s.err != "" {
		t.Fatalf("esc left %q on screen", s.err)
	}
	pressSettings(t, &s, svc, "enter", "z")
	if got := s.draft.Keys.Search; got != "z" {
		t.Fatalf("rebound key = %q, want z", got)
	}
	if s.capture != nil || !s.dirty() {
		t.Fatalf("after the rebind: capture %v, dirty %v", s.capture != nil, s.dirty())
	}
	if s.err != "" {
		t.Fatalf("a successful rebind left %q on screen", s.err)
	}
}

// Paste never edits a key row, whether the capture is armed or not.
func TestPasteIgnoresKeyRows(t *testing.T) {
	s := newSettings(config.Default())
	svc := Services{}
	def := config.Default().Keys.Search
	s.section, s.field = secKeys, 0
	s, _ = s.update(tea.PasteMsg{Content: "enter"}, svc)
	if s.editing != nil || s.capture != nil || s.dirty() || s.draft.Keys.Search != def {
		t.Fatal("paste edited a key row")
	}
	pressSettings(t, &s, svc, "enter")
	s, _ = s.update(tea.PasteMsg{Content: "x"}, svc)
	if s.capture == nil || s.editing != nil || s.draft.Keys.Search != def {
		t.Fatal("paste fired while a key capture was armed")
	}
}
