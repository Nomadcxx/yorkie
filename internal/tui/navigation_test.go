package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
)

// Task 8: the keys the app matches and shows come from the configuration,
// and the upper-case cover alias follows the bound key instead of a hard-coded C.
func TestReboundKeys(t *testing.T) {
	keys := config.Default().Keys
	keys.Download, keys.Quit, keys.OpenCover = "x", "Q", "v"
	e := entry("a", "First")
	e.CoverURL = "https://example.invalid/cover.jpg"
	h := newHarnessKeys(t, 120, keys, e)
	var opened []string
	app := h.app()
	app.svc.Open = func(url string) error {
		opened = append(opened, url)
		return nil
	}
	h.model = app
	h.browse(catalog.History)
	if view := h.view(); !strings.Contains(view, "x download") || !strings.Contains(view, "v cover") {
		t.Fatalf("the hint line lacks the bound keys:\n%s", view)
	}
	h.press("d")
	if h.app().results.confirm != nil {
		t.Fatal("d opened the download prompt after download was rebound")
	}
	h.press("x")
	if h.app().results.confirm == nil {
		t.Fatal("x did not open the download prompt")
	}
	h.press("y")
	if len(h.dispatch.calls) != 1 {
		t.Fatalf("y did not confirm the prompt: submits %v", h.dispatch.calls)
	}
	h.press("V")
	if len(opened) != 1 || opened[0] != e.CoverURL {
		t.Fatalf("V did not open the cover with open_cover bound to v: %v", opened)
	}
	if cmd := h.update(keyMsg("Q")); !isQuit(cmd) {
		t.Fatal("Q did not quit")
	}
}

// A3: keys pressed while discovery streams follow the selected identity. When
// the undated abook.link snapshot lands first, dated AudioBookBay rows that
// arrive later sort above the selection without moving it.
func TestSelectionFollowsIdentityWhenDatedRowsArriveLater(t *testing.T) {
	h := newHarness(t, 120)
	h.catalog.entries = nil
	h.browse(catalog.History)
	req := h.app().results.request
	var abook, all []catalog.Entry
	for i := range 60 {
		e := entry(fmt.Sprint("t", i), fmt.Sprint("Topic ", i))
		e.Source = "abooklink"
		abook = append(abook, e)
	}
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Entries: abook}})
	for range 25 {
		h.press("down")
	}
	posted := time.Now()
	for i := range 27 {
		e := entry(fmt.Sprint("b", i), fmt.Sprint("Bay ", i))
		e.PublishedAt = &posted
		all = append(all, e)
	}
	all = append(all, abook...)
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Entries: all}, done: true})
	h.press("up")
	if got := h.app().results.selected; got != "abooklink:t24" {
		t.Fatalf("selected = %q, want the abook.link row above the one chosen before the insert", got)
	}
}

// A3: F1–F4 leave a screen with a pending prompt; the prompt is cancelled,
// never confirmed.
func TestFunctionKeysCancelPromptsAndSwitchScreens(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.browse(catalog.History, "d", "f3")
	if a := h.app(); a.results.confirm != nil || a.screen != screenDownloads {
		t.Fatalf("download prompt %v, screen %d; want cancelled and Downloads", a.results.confirm, a.screen)
	}
	h.send(queueMsg{snapshot: snapshot()})
	h.press("s", "p", "f4")
	if a := h.app(); a.downloads.confirm != "" || a.screen != screenSources {
		t.Fatalf("control prompt %q, screen %d; want cancelled and Sources", a.downloads.confirm, a.screen)
	}
	h.press("f2", "y", "f3", "y")
	if len(h.dispatch.calls) != 0 || len(h.control.actions) != 0 {
		t.Fatalf("a cancelled prompt acted: submits %v, controls %v", h.dispatch.calls, h.control.actions)
	}
}

// q while a prompt is open answers it (no), it does not quit.
func TestQWithPromptOpenCancelsWithoutQuitting(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.browse(catalog.History, "d")
	next, cmd := h.model.Update(keyMsg("q"))
	if cmd != nil || next.(App).results.confirm != nil {
		t.Fatalf("q with a prompt open: cmd %v, confirm %v", cmd, next.(App).results.confirm)
	}
}

// A3: Esc goes Home from Downloads, as it does from Sources and Results.
func TestEscReturnsHomeFromEveryScreen(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	for _, screen := range []string{"f2", "f3", "f4", "f5"} {
		h.press(screen, "esc")
		if got := h.app().screen; got != screenHome {
			t.Errorf("esc from %s: screen %d, want Home", screen, got)
		}
	}
}

// A partial snapshot that lacks the selected entry must not move the
// selection to whichever row takes its place: on a refresh the other source
// may answer first.
func TestSelectionSurvivesPartialSnapshotWithoutIt(t *testing.T) {
	bay := []catalog.Entry{entry("b0", "Bay 0"), entry("b1", "Bay 1"), entry("b2", "Bay 2")}
	var abook []catalog.Entry
	for i := range 3 {
		e := entry(fmt.Sprint("t", i), fmt.Sprint("Topic ", i))
		e.Source = "abooklink"
		abook = append(abook, e)
	}
	h := newHarness(t, 120, append(bay, abook...)...)
	h.browse(catalog.History, "down", "down")
	h.update(keyMsg("r"))
	req := h.app().results.request
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Entries: abook}})
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Entries: append(bay, abook...)}, done: true})
	if got := h.app().results.selected; got != "audiobookbay:b2" {
		t.Fatalf("selected = %q after refresh, want audiobookbay:b2", got)
	}
}

// Review I1: acting on the cursor row during a partial snapshot makes that
// row the selection, so the final snapshot cannot move details or the
// cursor away from the entry a prompt names.
func TestActingOnCursorRowAdoptsIt(t *testing.T) {
	bay := []catalog.Entry{entry("b0", "Bay 0"), entry("b1", "Bay 1"), entry("b2", "Bay 2")}
	var abook []catalog.Entry
	for i := range 3 {
		e := entry(fmt.Sprint("t", i), fmt.Sprint("Topic ", i))
		e.Source = "abooklink"
		abook = append(abook, e)
	}
	h := newHarness(t, 80, append(bay, abook...)...)
	h.browse(catalog.History, "down", "down")
	h.update(keyMsg("r"))
	req := h.app().results.request
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Entries: abook}})
	h.press("enter", "d")
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Entries: append(bay, abook...)}, done: true})
	r := h.app().results
	shown, _ := r.current()
	if r.confirm == nil || shown.Key() != "abooklink:t2" || r.confirm.Key() != shown.Key() {
		t.Fatalf("details show %q while the prompt names %v", shown.Key(), r.confirm)
	}
}

// Home's checkboxes tick with space, the arrows follow the grid, and Enter
// browses only the ticked categories or says what is missing.
func TestHomeControls(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.press("enter")
	if h.catalog.discovers != 0 || !strings.Contains(h.app().toast, "Tick a category") {
		t.Fatalf("empty Enter: discovers %d, toast %q", h.catalog.discovers, h.app().toast)
	}
	h.press("down", "right", "right", " ", "down", " ", " ", "left", " ")
	if got := h.app().home.tickedCategories(); !slices.Equal(got, []catalog.Category{catalog.Lecture, catalog.Science}) {
		t.Fatalf("ticked %v, want Lecture and Science", got)
	}
	if view := h.view(); !strings.Contains(view, "[✓] Lecture") || !strings.Contains(view, "[ ] Post-apocalyptic") {
		t.Fatalf("checkboxes not drawn:\n%s", view)
	}
	h.press("down", "down", "right", "enter") // past the third row to Browse
	if r := h.app().results; h.catalog.discovers != 1 || r.title != "Latest Lecture, Science" || r.query != "" {
		t.Fatalf("Browse: discovers %d, title %q", h.catalog.discovers, r.title)
	}
	h.press("f1", "left", "enter")
	if !strings.Contains(h.app().toast, "Type what to search") {
		t.Fatalf("Search button with no text: toast %q", h.app().toast)
	}
	h.press("/", "q", "enter")
	if a := h.app(); a.results.title != `Search "q"` || a.screen != screenResults {
		t.Fatalf("q in the search box: screen %d, title %q", a.screen, a.results.title)
	}
}

// Home offers every category, each with a display name.
func TestHomeOffersEveryCategory(t *testing.T) {
	h := newHarness(t, 120)
	view := h.view()
	for _, category := range catalog.Categories {
		name := categoryNames[category]
		if name == "" || !slices.Contains(homeCategories[:], category) || !strings.Contains(view, "[ ] "+name) {
			t.Errorf("Home lacks %s (%q)", category, name)
		}
	}
}
