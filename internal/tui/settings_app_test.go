package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/queue"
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

// F5 shows Settings; its draft survives pane toggles and leaving with an
// F-key, and Tab/Shift+Tab move between the two panes like Results.
func TestF5ShowsSettingsAndKeepsDraft(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f5")
	if a := h.app(); a.screen != screenSettings {
		t.Fatalf("f5: screen %d, want Settings", a.screen)
	}
	if !strings.Contains(h.view(), "[F5 Settings]") {
		t.Fatalf("f5 does not mark the tab:\n%s", h.view())
	}
	h.press("enter", "enter", "z", "f2", "f5")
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
	b := h.app()
	if b.screen != screenSettings || !b.settings.listFocus {
		t.Fatalf("tab on Settings: screen %d, list focus %v", b.screen, b.settings.listFocus)
	}
	if !b.settings.dirty() || b.settings.draft.AbookURL != "z" {
		t.Fatal("the pane toggle lost the draft")
	}
	b.settings.listFocus = true
	h.model = b
	h.send(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}))
	if b := h.app(); b.screen != screenSettings || b.settings.listFocus {
		t.Fatalf("shift+tab on Settings: screen %d, list focus %v", b.screen, b.settings.listFocus)
	}
}

// The Keys section is reachable by keyboard alone: Tab to the section pane,
// down to Keys, Tab back to the form, Enter arms the capture.
func TestSectionPaneByKeyboard(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f5")
	if !h.app().settings.listFocus {
		t.Fatal("f5 did not start on the section pane")
	}
	for i := 0; i <= secKeys; i++ {
		h.press("down")
	}
	if got := h.app().settings.section; got != secKeys {
		t.Fatalf("section %d, want Keys", got)
	}
	h.press("tab", "enter")
	if s := h.app().settings; s.editing != nil || s.capture == nil {
		t.Fatalf("enter in the form pane: editing %v, capture %v", s.editing != nil, s.capture != nil)
	}
}

// F1–F5 always leave Settings: an open editor keeps its buffer in the
// draft, an armed capture disarms and a save prompt is cancelled, not
// answered.
func TestFKeysLeaveSettings(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f5", "enter", "enter", "z", "f2")
	if a := h.app(); a.screen != screenResults {
		t.Fatalf("f2 while editing: screen %d, want Results", a.screen)
	}
	h.press("f5")
	if a := h.app(); a.settings.editing != nil || a.settings.draft.AbookURL != "z" || !a.settings.dirty() {
		t.Fatalf("leaving an editor: editing %v, draft %q", a.settings.editing != nil, a.settings.draft.AbookURL)
	}
	b := h.app()
	b.settings.section, b.settings.field = secKeys, 0
	h.model = b
	h.press("enter")
	if h.app().settings.capture == nil {
		t.Fatal("enter did not arm the capture")
	}
	h.press("f1")
	if a := h.app(); a.screen != screenHome || a.settings.capture != nil {
		t.Fatalf("f1 while capturing: screen %d, capture %v", a.screen, a.settings.capture != nil)
	}
	h.press("f5")
	if h.app().settings.capture != nil {
		t.Fatal("the capture stayed armed after leaving")
	}
	c := h.app()
	c.settings.confirming = confirmSave
	h.model = c
	h.press("f3")
	if a := h.app(); a.screen != screenDownloads {
		t.Fatalf("f3 with the save prompt: screen %d, want Downloads", a.screen)
	}
	h.press("f5")
	if s := h.app().settings; s.confirming != confirmNone || s.editing != nil || s.capture != nil {
		t.Fatal("the save prompt or an editor survived leaving Settings")
	}
	// An untouched secret editor closes like Enter: the stored value stays
	// and the draft does not turn dirty. A typed one keeps the new value.
	secretCfg := config.Default()
	secretCfg.Exists = true
	secretCfg.SABnzbdAPIKey = "abcdef123456"
	d := pressApp(t, NewApp(secretCfg, true).WithServices(context.Background(), Services{}), "f5")
	d.settings.section, d.settings.listFocus = secDownloaders, false
	found := false
	for i, r := range d.settings.rows() {
		if r.f != nil && r.f.kind == fieldSecret && r.f.value(d.settings.draft, i) == "abcdef123456" {
			d.settings.field, found = i, true
			break
		}
	}
	if !found {
		t.Fatal("the Downloaders section has no secret row holding the API key")
	}
	d = pressApp(t, d, "enter")
	if e := d.settings.editing; e == nil || !e.fresh {
		t.Fatal("enter did not open a fresh secret editor")
	}
	d = pressApp(t, d, "f2")
	if d.settings.editing != nil {
		t.Fatal("f2 left the secret editor open")
	}
	if d.settings.draft.SABnzbdAPIKey != "abcdef123456" {
		t.Fatal("f2 with an untouched secret editor erased the stored secret")
	}
	if d.settings.dirty() {
		t.Fatal("closing an untouched secret editor marked Settings dirty")
	}
	d = pressApp(t, d, "f5", "enter", "z")
	if d.settings.draft.SABnzbdAPIKey != "z" {
		t.Fatal("typing into the secret editor did not reach the draft")
	}
	d = pressApp(t, d, "f2")
	if d.settings.draft.SABnzbdAPIKey != "z" || !d.settings.dirty() {
		t.Fatal("f2 discarded the typed secret")
	}
}

// The stale message guard: after a save and rebuild, results from a search
// issued with the old request id must not land in the new state.
func TestAppliedIgnoresStaleDiscovery(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	svc := Services{
		Catalog: &fakeCatalog{},
		Save:    func(*config.Config) error { return nil },
		Rebuild: func(context.Context, *config.Config) (Services, error) {
			return Services{Catalog: &fakeCatalog{}}, nil
		},
	}
	a := NewApp(cfg, true).WithServices(context.Background(), svc)
	a.results.request = 5
	a = pressApp(t, a, "f5", "ctrl+s")
	if a.results.request != 6 {
		t.Fatalf("a rebuild left the request id at %d; late messages still match", a.results.request)
	}
	a = pumpApp(t, a, discoveryMsg{request: 5, done: true,
		discovery: catalog.Discovery{Entries: []catalog.Entry{entry("old", "Ghost of the cancelled search")}}})
	if len(a.results.entries) != 0 {
		t.Fatalf("a pre-rebuild discovery message added %d entries", len(a.results.entries))
	}
}

// q on a dirty Settings asks before discarding; on a clean one it quits.
func TestQuitOnDirtySettings(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	a := NewApp(cfg, true).WithServices(context.Background(), Services{})
	a = pressApp(t, a, "f5", "enter", "enter", "z", "f2", "f5")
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

// q asks before discarding a dirty Settings draft no matter which screen the
// user walked to; n keeps the app and the draft, y quits.
func TestQuitFromOtherScreensAsksAboutDirtySettings(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	a := NewApp(cfg, true).WithServices(context.Background(), Services{})
	a = pressApp(t, a, "f5", "enter", "enter", "z", "f1", "down")
	if !a.settings.dirty() {
		t.Fatal("the Settings draft is not dirty after editing a field")
	}
	next, cmd := a.Update(settingsKey("q"))
	if cmd != nil {
		t.Fatal("q on Home quit and discarded the dirty Settings draft")
	}
	a = next.(App)
	if !strings.Contains(a.View().Content, "Discard unsaved settings? y/n") {
		t.Fatalf("no discard prompt:\n%s", a.View().Content)
	}
	if a.screen != screenHome {
		t.Fatal("the discard prompt left the Home screen")
	}
	a = pressApp(t, a, "n")
	if strings.Contains(a.View().Content, "Discard unsaved settings") {
		t.Fatalf("n left the prompt up:\n%s", a.View().Content)
	}
	if !a.settings.dirty() {
		t.Fatal("n discarded the Settings draft")
	}
	a = pressApp(t, a, "q")
	if _, cmd = a.Update(settingsKey("y")); cmd == nil {
		t.Fatal("y after the prompt did not quit")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("y after the prompt did not quit")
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

func TestDownloaderChangeDiscardsOldQueue(t *testing.T) {
	cfg := config.Default()
	cfg.QBittorrentURL = "http://old.example.invalid"
	offline := &fakeQueue{snapshot: queue.Snapshot{BackendError: map[string]string{"qbittorrent": "offline"}}}
	app := NewApp(cfg, true).WithServices(context.Background(), Services{
		Queue: &fakeQueue{snapshot: snapshot()},
		Rebuild: func(context.Context, *config.Config) (Services, error) {
			return Services{Queue: offline}, nil
		},
	})
	app.downloads.apply(snapshot())
	app, oldPoll := app.poll()
	next := *cfg
	next.QBittorrentURL = "http://new.example.invalid"
	app, cmd := app.applied(&next)
	app, _ = app.update(oldPoll())
	for _, msg := range collect(cmd) {
		app, _ = app.update(msg)
	}
	if len(app.downloads.snapshot.Items) != 0 || app.downloads.snapshot.BackendError["qbittorrent"] != "offline" {
		t.Fatalf("queue after changing endpoints: %+v", app.downloads.snapshot)
	}
}

// Rebuild sees the very shape Save writes: a draft with a cleared qBittorrent
// category must arrive normalised, not empty.
func TestSaveRebuildGetsNormalisedConfig(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	cfg.QBittorrentCategory = ""
	var rebuilt *config.Config
	svc := Services{}
	svc.Save = func(*config.Config) error { return nil }
	svc.Rebuild = func(_ context.Context, c *config.Config) (Services, error) {
		rebuilt = c
		return Services{}, nil
	}
	a := NewApp(cfg, true).WithServices(context.Background(), svc)
	a = pressApp(t, a, "f5", "ctrl+s")
	if rebuilt == nil {
		t.Fatal("the save never reached Rebuild")
	}
	if rebuilt.QBittorrentCategory != "AUDIOBOOK" {
		t.Fatalf("Rebuild got category %q, want the normalised %q", rebuilt.QBittorrentCategory, "AUDIOBOOK")
	}
	if a.config.QBittorrentCategory != "AUDIOBOOK" {
		t.Fatal("the app adopted an un-normalised config")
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
	if !strings.Contains(a.View().Content, "Saved; services not rebuilt: downloader unreachable") {
		t.Fatalf("the rebuild error was not shown with the save-first toast:\n%s", a.View().Content)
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
