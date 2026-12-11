package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	terminal "github.com/charmbracelet/x/ansi"
)

func TestCoverShortcutReportsDesktopHandlerFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the failing xdg-open stand-in is a shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\nexit 3\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	e := entry("a", "First Book")
	e.CoverURL = "https://example.invalid/cover.jpg"
	h := newHarness(t, 120, e)
	app := h.app()
	app.svc.Open = OpenURL
	h.model = app
	h.browse(catalog.History, "C")
	if !strings.Contains(h.view(), "xdg-open could not open the address") {
		t.Fatal("the desktop handler failure was not shown after pressing C")
	}
}

func TestCategoryKeyStreamsResults(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First Book"), entry("b", "Second Book"))
	h.browse(catalog.History)
	if h.app().screen != screenResults {
		t.Fatalf("screen = %d", h.app().screen)
	}
	view := h.view()
	if !strings.Contains(view, "First Book") || !strings.Contains(view, "Second Book") {
		t.Fatalf("results missing:\n%s", view)
	}
}

func TestSelectionSurvivesNewResultInsert(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"), entry("b", "Second"))
	h.browse(catalog.History, "down")
	if got := h.app().results.selected; got != "audiobookbay:b" {
		t.Fatalf("selected = %q", got)
	}
	req := h.app().results.request
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Entries: []catalog.Entry{entry("c", "Inserted"), entry("a", "First"), entry("b", "Second")}}})
	if got := h.app().results.selected; got != "audiobookbay:b" {
		t.Fatalf("selection moved to %q after insert", got)
	}
}

func TestLateDiscoveryIsIgnored(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.browse(catalog.History)
	stale := h.app().results.request - 1
	h.send(discoveryMsg{request: stale, discovery: catalog.Discovery{Entries: []catalog.Entry{entry("z", "Stale")}}, done: true})
	if strings.Contains(h.view(), "Stale") {
		t.Fatal("superseded discovery replaced the current results")
	}
}

func TestSourceFailureKeepsRows(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.catalog.sources = map[string]catalog.SourceStatus{"abooklink": {Error: "service rejected authorization"}}
	h.browse(catalog.History)
	view := h.view()
	if !strings.Contains(view, "First") || !strings.Contains(view, "abook.link") {
		t.Fatalf("source failure hid rows or was not shown:\n%s", view)
	}
}

func TestEnterOpensDetailsOnceAndMarksSeen(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.browse(catalog.History, "enter")
	if len(h.catalog.opened) != 1 {
		t.Fatalf("opened = %d", len(h.catalog.opened))
	}
	if !strings.Contains(h.view(), "Full description of First") {
		t.Fatalf("details not shown:\n%s", h.view())
	}
	if h.app().results.entries[0].SeenAt == nil {
		t.Fatal("opened entry not marked seen")
	}
	h.press("esc", "enter")
	if len(h.catalog.opened) != 1 {
		t.Fatalf("details were fetched again: %d", len(h.catalog.opened))
	}
}

func TestNarrowLayoutUsesSeparateDetailScreen(t *testing.T) {
	h := newHarness(t, 60, entry("a", "First"))
	h.browse(catalog.History)
	if strings.Contains(h.view(), "Full description") {
		t.Fatal("narrow list showed details")
	}
	h.press("enter")
	view := h.view()
	if !strings.Contains(view, "Full description of First") || strings.Contains(view, "› First") {
		t.Fatalf("narrow detail screen should replace the list:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if len([]rune(line)) > 60 {
			t.Fatalf("line exceeds width: %q", line)
		}
	}
}

func TestDownloadRequiresConfirmation(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.browse(catalog.History, "d")
	if len(h.dispatch.calls) != 0 {
		t.Fatal("d submitted without confirmation")
	}
	if !strings.Contains(h.view(), "Download") {
		t.Fatalf("no confirmation prompt:\n%s", h.view())
	}
	h.press("n")
	if len(h.dispatch.calls) != 0 || h.app().results.confirm != nil {
		t.Fatal("n did not cancel")
	}
	h.press("d", "y")
	if len(h.dispatch.calls) != 1 || h.dispatch.calls[0].SourceID != "a" {
		t.Fatalf("calls = %+v", h.dispatch.calls)
	}
	if !strings.Contains(h.view(), "Sent to qBittorrent") {
		t.Fatalf("no submission toast:\n%s", h.view())
	}
	if h.app().screen != screenResults {
		t.Fatal("download left the results screen")
	}
}

func TestDuplicateSubmissionIsBlockedWhileResolving(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.browse(catalog.History)
	m := h.app()
	m.results.submitting = map[string]bool{"audiobookbay:a": true}
	h.model = m
	h.press("d")
	if h.app().results.confirm != nil {
		t.Fatal("confirmation opened for an entry already being submitted")
	}
}

func TestAbookConfirmationWarnsAboutThanks(t *testing.T) {
	e := entry("1", "Forum Book")
	e.Source, e.Kind = "abooklink", catalog.KindNZB
	h := newHarness(t, 120, e)
	h.browse(catalog.History, "d")
	if !strings.Contains(h.view(), "thank") {
		t.Fatalf("abook.link confirmation lacks the thanks warning:\n%s", h.view())
	}
}

func TestSearchInputRunsQuery(t *testing.T) {
	h := newHarness(t, 120, entry("a", "Found"))
	h.press("d", "u", "n", "e", "enter")
	if h.catalog.discovers != 1 || h.app().results.title != `Search "dune"` {
		t.Fatalf("discovers=%d title=%q", h.catalog.discovers, h.app().results.title)
	}
	if len(h.dispatch.calls) != 0 {
		t.Fatal("typing d in the search box triggered a download")
	}
}

// panes cuts a wide Results line into the list and details panels.
func panes(h *harness, line string) (string, string) {
	lw := h.app().listWidth()
	return terminal.Cut(line, 0, lw), terminal.Cut(line, lw+1, cells(line))
}

// Wide Results draws two titled panels; Tab moves focus between them, shown
// by the double border under NO_COLOR.
func TestWideResultsPanelsAndTabFocus(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.catalog.sources = map[string]catalog.SourceStatus{"abooklink": {Error: "HTTP request failed"}}
	h.browse(catalog.History)
	tops := func() (string, string) { return panes(h, strings.Split(h.view(), "\n")[1]) }
	left, right := tops()
	if !strings.HasPrefix(left, "╔") || !strings.Contains(left, "Latest History · 1 entries") {
		t.Fatalf("list panel top: %q", left)
	}
	if !strings.HasPrefix(right, "╭") || !strings.Contains(right, "AudioBookBay") {
		t.Fatalf("details panel top: %q", right)
	}
	lines := strings.Split(h.view(), "\n")
	header, _ := panes(h, lines[2])
	rule, _ := panes(h, lines[3])
	warning, _ := panes(h, lines[4])
	row, _ := panes(h, lines[5])
	for _, want := range []string{"Title", "Source", "Size"} {
		if !strings.Contains(header, want) {
			t.Errorf("column header lacks %s: %q", want, header)
		}
	}
	if !strings.HasPrefix(rule, "║ ─") {
		t.Errorf("no rule under the column header: %q", rule)
	}
	if !strings.Contains(warning, "abook.link unavailable") {
		t.Errorf("source warning not under the header: %q", warning)
	}
	if !strings.HasPrefix(row, "║ › ") || !strings.Contains(row, "First") {
		t.Errorf("row lacks its padding cell: %q", row)
	}

	h.press("tab")
	left, right = tops()
	if a := h.app(); a.screen != screenResults || !a.results.detail {
		t.Fatalf("tab left Results or kept list focus: screen %d", a.screen)
	}
	if !strings.HasPrefix(left, "╭") || !strings.HasPrefix(right, "╔") {
		t.Fatalf("focus not moved to details: %q | %q", left, right)
	}
	h.send(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}))
	if left, _ = tops(); h.app().results.detail || !strings.HasPrefix(left, "╔") {
		t.Fatalf("shift+tab did not return focus to the list: %q", left)
	}
}

// The selected row is highlighted across the panel, padding included.
func TestSelectedRowHighlightSpansPanel(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	a := h.app()
	a.noColor = false
	h.model = a
	h.browse(catalog.History)
	sel := "\x1b[" + h.app().pal.selected + "m"
	for _, line := range strings.Split(h.view(), "\n") {
		if start := strings.Index(line, sel); start >= 0 && strings.Contains(line, "First") {
			if !strings.HasPrefix(line[start:], sel+" › ") {
				t.Fatalf("selected row highlight does not start at the padding: %q", line)
			}
			end := start + strings.Index(line[start:], "\x1b[0m")
			if got, want := cells(terminal.Strip(line[start:end])), h.app().listWidth()-2; got != want {
				t.Fatalf("highlight is %d cells, panel inside is %d", got, want)
			}
			return
		}
	}
	t.Fatalf("no row for First:\n%s", h.view())
}

// Searching from Results puts Home's search box above both panels.
func TestResultsSearchBoxAbovePanels(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.browse(catalog.History, "/", "d", "u", "n", "e")
	lines := strings.Split(h.view(), "\n")
	if !strings.HasPrefix(lines[1], "╔") || !strings.Contains(lines[2], "dune█") {
		t.Fatalf("no search box above the panels:\n%s", h.view())
	}
	if left, right := panes(h, lines[4]); !strings.HasPrefix(left, "╭") || !strings.Contains(left, "Latest History") || !strings.Contains(right, "AudioBookBay") {
		t.Fatalf("panels missing or focused below the search box:\n%s", h.view())
	}
	if hint := footer(h.view(), 1); !strings.Contains(hint, "esc cancel") {
		t.Fatalf("editing hint: %q", hint)
	}
}

// colourHarness is a wide Results harness that renders colour.
func colourHarness(t *testing.T, entries ...catalog.Entry) *harness {
	h := newHarness(t, 120, entries...)
	a := h.app()
	a.noColor = false
	h.model = a
	return h
}

// The list and details panels keep their own hues; focus brightens one.
func TestPanelHuesFollowFocus(t *testing.T) {
	h := colourHarness(t, entry("a", "First"))
	h.browse(catalog.History)
	tops := func() (string, string) {
		top := strings.Split(h.view(), "\n")[1]
		cut := strings.Index(top, "╮\x1b[0m") + len("╮\x1b[0m")
		return top[:cut], top[cut:]
	}
	starts := func(s, sgr string) bool { return strings.HasPrefix(strings.TrimLeft(s, " "), "\x1b["+sgr+"m") }
	pal := h.app().pal
	left, right := tops()
	if !starts(left, pal.list.on) || !starts(right, pal.details.off) {
		t.Fatalf("list focused: %q | %q", left, right)
	}
	h.press("tab")
	if left, right = tops(); !starts(left, pal.list.off) || !starts(right, pal.details.on) {
		t.Fatalf("details focused: %q | %q", left, right)
	}
	if pal.list.on == pal.details.on || pal.list.off == pal.details.off {
		t.Fatal("the panels share a hue")
	}
}

// Rows colour each source label so AudioBookBay and abook.link stand apart.
func TestSourceLabelsAreColoured(t *testing.T) {
	bay, forum := entry("a", "Bay Book"), entry("1", "Forum Book")
	forum.Source = "abooklink"
	h := colourHarness(t, bay, forum)
	h.browse(catalog.History, "down", "down")
	view := h.view()
	pal := h.app().pal
	for label, sgr := range map[string]string{"ABB": pal.sources["audiobookbay"], "abook": pal.sources["abooklink"]} {
		if !strings.Contains(view, "\x1b["+sgr+"m"+label) {
			t.Errorf("%s label is not coloured %q", label, sgr)
		}
	}
}

// Indexer rows carry their own label and colour, and Sources lists both
// indexers.
func TestIndexerSources(t *testing.T) {
	alt, geek, dog := entry("g1", "Alt Book"), entry("g2", "Geek Book"), entry("g3", "Dog Book")
	alt.Source, geek.Source, dog.Source = "althub", "nzbgeek", "dognzb"
	h := colourHarness(t, alt, geek, dog)
	h.press("a", "enter")
	view := h.view()
	pal := h.app().pal
	for label, source := range map[string]string{"altHUB": "althub", "geek": "nzbgeek", "dog": "dognzb"} {
		if sgr := pal.sources[source]; sgr == "" || !strings.Contains(view, "\x1b["+sgr+"m"+label) {
			t.Errorf("%s rows lack the %s label in its colour", source, label)
		}
	}
	a := h.app()
	a.config.Indexers = []config.Indexer{
		{Name: "althub", Label: "altHUB", URL: "https://api.althub.co.za", Categories: []int{3030}, Colour: "185"},
		{Name: "nzbgeek", Label: "NZBgeek", Categories: []int{3030}, Colour: "211"},
		{Name: "dognzb", Label: "DOGnzb", Categories: []int{3030}, Colour: "149"},
	}
	h.model = a
	h.press("f4")
	if view := h.view(); !strings.Contains(view, "altHUB") || !strings.Contains(view, "NZBgeek") || !strings.Contains(view, "DOGnzb") || !strings.Contains(view, "Indexers") {
		t.Fatalf("Sources lacks the indexers:\n%s", view)
	}
}
