package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

func abookEntry(id, title string) catalog.Entry {
	e := entry(id, title)
	e.Source, e.Kind = "abooklink", catalog.KindNZB
	return e
}

func footer(view string, n int) string {
	lines := strings.Split(view, "\n")
	return strings.Join(lines[len(lines)-n:], "\n")
}

const longTitle = "E. B. Sledge - With the Old Breed: At Peleliu and Okinawa, the Complete and Unabridged Edition (2010)"

// H1: the target, the thanks warning and the confirming key stay visible
// however long the title and however narrow the terminal.
func TestPromptKeepsSafetyTextAtAnyWidth(t *testing.T) {
	for _, width := range []int{40, 57, 60, 80, 120} {
		h := newHarness(t, width, abookEntry("t", longTitle), entry("b", longTitle))
		h.send(tea.WindowSizeMsg{Width: width, Height: 24})
		h.browse(catalog.History, "d")
		bottom := footer(h.view(), 3)
		for _, want := range []string{"to SABnzbd (audio)?", "thanks the topic on abook.link", "y download"} {
			if !strings.Contains(bottom, want) {
				t.Errorf("%d cols: prompt lacks %q:\n%s", width, want, bottom)
			}
		}
		if lines := strings.Split(h.view(), "\n"); len(lines) != 24 {
			t.Errorf("%d cols: frame has %d lines", width, len(lines))
		}
		h.press("n", "down", "d")
		if bottom := footer(h.view(), 3); !strings.Contains(bottom, "to qBittorrent (AUDIOBOOK)?") || !strings.Contains(bottom, "y download") || strings.Contains(bottom, "thanks") {
			t.Errorf("%d cols: torrent prompt wrong:\n%s", width, bottom)
		}
		h.press("n")
	}
	h := newHarness(t, 60)
	h.press("f3")
	h.send(queueMsg{snapshot: snapshot()})
	h.press("s", "p")
	if bottom := footer(h.view(), 3); !strings.Contains(bottom, `Pause "Active Book" on qBittorrent?`) || !strings.Contains(bottom, "y pause") {
		t.Errorf("control prompt wrong:\n%s", bottom)
	}
}

// H2: Home fits a short terminal: every category shows.
func TestHomeFitsShortTerminals(t *testing.T) {
	h := newHarness(t, 60)
	h.send(tea.WindowSizeMsg{Width: 60, Height: 15})
	view := h.view()
	for _, want := range []string{"yorkie", "[ ] SciFi", "[ ] Post-apocalyptic", "[ Browse ]"} {
		if !strings.Contains(view, want) {
			t.Errorf("60x15 home lacks %q:\n%s", want, view)
		}
	}
}

// H3: a wide failed row says failed in text.
func TestWideFailedRowSaysFailed(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	h.send(queueMsg{snapshot: queue.Snapshot{Items: []queue.Item{{Backend: "sabnzbd", ID: "x", Title: "Broken Book", State: queue.Failed, Error: "Unpacking failed, see logfile"}}}})
	if !strings.Contains(h.view(), "Broken Book") || !strings.Contains(h.view(), "failed · Unpacking") {
		t.Fatalf("wide failed row lacks the state word:\n%s", h.view())
	}
}

// M-a: display names in prose; Sources fits a short terminal.
func TestDisplayNamesAndCompactSources(t *testing.T) {
	h := newHarness(t, 60)
	h.catalog.sources = map[string]catalog.SourceStatus{"abooklink": {}, "audiobookbay": {Error: "HTTP 403"}}
	h.press("f1")
	if view := h.view(); !strings.Contains(view, "abook.link") || !strings.Contains(view, "AudioBookBay") || strings.Contains(view, "audiobookbay") {
		t.Errorf("home uses internal source names:\n%s", view)
	}
	h.press("f3")
	h.send(queueMsg{snapshot: queue.Snapshot{BackendError: map[string]string{"qbittorrent": "HTTP 403"}, LibraryError: "HTTP 525"}})
	h.send(tea.WindowSizeMsg{Width: 60, Height: 15})
	h.press("f4")
	view := strings.SplitN(h.view(), "\n", 2)[1] // below the tab bar
	for _, want := range []string{"Sources", "AudioBookBay", "Downloaders", "qBittorrent", "SABnzbd", "Audiobookshelf"} {
		if !strings.Contains(view, want) {
			t.Errorf("60x15 sources lacks %q:\n%s", want, view)
		}
	}
}

// M-b: hints drop whole entries to fit and name the keys that work.
func TestHintsFitWholeAndNameWorkingKeys(t *testing.T) {
	e := withCover("a", "First")
	h := newHarness(t, 60, e)
	h.browse(catalog.History)
	known := []string{"↑↓ move", "enter details", "d download", "/ search", "r refresh", "o source", "c cover", "esc home"}
	hint := footer(h.view(), 1)
	for _, part := range strings.Split(hint, "  ") {
		if !slices.Contains(known, part) {
			t.Errorf("hint segment %q is cut or unknown in %q", part, hint)
		}
	}
	h.send(tea.WindowSizeMsg{Width: 200, Height: 30})
	if hint := footer(h.view(), 1); !strings.Contains(hint, "c cover") {
		t.Errorf("wide results hint lacks c cover: %q", hint)
	}
	h.press("f3")
	if hint := footer(h.view(), 1); !strings.Contains(hint, "esc home") {
		t.Errorf("downloads hint lacks esc home: %q", hint)
	}
	h.press("f4")
	if hint := footer(h.view(), 1); !strings.Contains(hint, "esc home") {
		t.Errorf("sources hint lacks esc home: %q", hint)
	}
}

// M-c: the wide list leaves the format to the preview.
func TestWideListLeavesFormatToPreview(t *testing.T) {
	e := entry("a", "First")
	e.Format = "M4B"
	h := newHarness(t, 120, e)
	h.browse(catalog.History)
	for _, line := range strings.Split(h.view(), "\n") {
		if list, _ := panes(h, line); strings.Contains(list, "First") && strings.Contains(list, "M4B") {
			t.Fatalf("wide list row repeats the format: %q", list)
		}
	}
	h.send(tea.WindowSizeMsg{Width: 80, Height: 30})
	if !strings.Contains(h.view(), "M4B") {
		t.Fatal("narrow list lost the format")
	}
}

// M-d: the details title wraps instead of ending in an ellipsis.
func TestDetailsTitleWraps(t *testing.T) {
	h := newHarness(t, 120, entry("a", longTitle))
	h.browse(catalog.History, "enter")
	var preview []string
	// Below the tab bar and the panels' top border.
	for _, line := range strings.Split(h.view(), "\n")[2:] {
		_, right := panes(h, line)
		if right = strings.Trim(right, "│║ "); right == "" {
			break // metadata ends at the first blank preview line
		}
		preview = append(preview, right)
	}
	if meta := strings.Join(preview, " "); strings.Contains(meta, "…") || !strings.Contains(meta, "(2010)") {
		t.Fatalf("details title was cut: %q", meta)
	}
}

// L1: narrow Downloads uses short library labels.
func TestNarrowLibraryLabels(t *testing.T) {
	h := newHarness(t, 80)
	h.press("f3")
	h.send(queueMsg{snapshot: queue.Snapshot{Items: []queue.Item{{Backend: "sabnzbd", ID: "x", Title: "Done", State: queue.Completed, Complete: true, LibraryStatus: queue.LibraryUnverified}}}})
	if view := h.view(); !strings.Contains(view, "unverified") || strings.Contains(view, "…") {
		t.Fatalf("narrow library label truncated:\n%s", view)
	}
}

// L2: the preview says Loading… while the first snapshot is pending.
func TestPreviewLoadingWhileSearching(t *testing.T) {
	h := newHarness(t, 120)
	h.press("tab", "tab", " ")
	h.update(keyMsg("enter"))
	if !strings.Contains(h.view(), "Loading…") || strings.Contains(h.view(), "Nothing selected") {
		t.Fatalf("preview while searching:\n%s", h.view())
	}
}

// L3: one verb pair: Download? → Sending… → Sent to.
func TestSendingWording(t *testing.T) {
	held := heldDispatcher{block: make(chan struct{})}
	t.Cleanup(func() { close(held.block) })
	h := newHarness(t, 200, entry("a", "First"))
	h.model = h.app().WithServices(h.app().ctx, Services{Catalog: h.catalog, Dispatcher: held, Queue: h.queue})
	h.browse(catalog.History, "d", "y")
	if line := h.app().grabLine(200); !strings.Contains(line, "First  Sending…") || !strings.Contains(h.view(), line) {
		t.Fatalf("grab line %q in:\n%s", line, h.view())
	}
	h.press("enter")
	if !strings.Contains(h.view(), "sending…") {
		t.Fatalf("details status lacks sending…:\n%s", h.view())
	}
}

// L5: Tab moves focus on Home, Results and Settings and cycles the other
// screens; Shift+Tab goes back. On Results Tab only cancels an open prompt.
func TestTabCyclesScreens(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.press("tab")
	if a := h.app(); a.screen != screenHome || a.home.focus != 1 {
		t.Fatalf("tab on Home: screen %d, focus %d", a.screen, a.home.focus)
	}
	h.press("f2", "tab")
	if a := h.app(); a.screen != screenResults || !a.results.detail {
		t.Fatalf("tab on Results: screen %d, details focused %v", a.screen, a.results.detail)
	}
	h.press("f3")
	for _, want := range []int{screenSources, screenSettings} {
		h.press("tab")
		if got := h.app().screen; got != want {
			t.Fatalf("tab: screen %d, want %d", got, want)
		}
	}
	// Tab on Settings moves pane focus, like Results; Shift+Tab returns.
	h.press("tab")
	if a := h.app(); a.screen != screenSettings || a.settings.listFocus {
		t.Fatalf("tab on Settings: screen %d, list focus %v", a.screen, a.settings.listFocus)
	}
	h.send(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}))
	if a := h.app(); a.screen != screenSettings || !a.settings.listFocus {
		t.Fatalf("shift+tab on Settings: screen %d, list focus %v", a.screen, a.settings.listFocus)
	}
	h.press("f4")
	h.send(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}))
	if got := h.app().screen; got != screenDownloads {
		t.Fatalf("shift+tab: screen %d, want Downloads", got)
	}
	h.browse(catalog.History, "d")
	if h.app().results.confirm == nil {
		t.Fatal("no prompt opened")
	}
	detail := h.app().results.detail
	h.press("tab", "y")
	if a := h.app(); len(h.dispatch.calls) != 0 || a.results.confirm != nil || a.screen != screenResults || a.results.detail != detail {
		t.Fatalf("tab with a prompt open: calls %v, screen %d, focus moved %v", h.dispatch.calls, a.screen, a.results.detail != detail)
	}
}
