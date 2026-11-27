package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

// Home's new counts follow opened entries and finished discoveries.
func TestHomeCountsFollowOpensAndDiscoveries(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"), entry("b", "Second"))
	if !strings.Contains(h.view(), "History 2") {
		t.Fatalf("home lacks the initial count:\n%s", h.view())
	}
	h.browse(catalog.History, "enter", "esc", "esc")
	if view := h.view(); !strings.Contains(view, "History 1") || strings.Contains(view, "History 2") {
		t.Fatalf("home count did not follow the opened entry:\n%s", view)
	}
	h.catalog.entries = append(h.catalog.entries, entry("c", "Third"), entry("d", "Fourth"))
	h.browse(catalog.Lecture, "esc")
	if !strings.Contains(h.view(), "History 3") {
		t.Fatalf("home count did not follow the discovery:\n%s", h.view())
	}
}

// The search box takes wide characters and paste, stays on one line and
// stops at 120 cells.
func TestSearchInputHandlesUnicodePasteAndCap(t *testing.T) {
	h := newHarness(t, 200)
	h.press("日", "本", "é")
	if !strings.Contains(h.view(), "日本é█") {
		t.Fatalf("wide input not echoed:\n%s", h.view())
	}
	h.press("backspace")
	if h.app().input != "日本" {
		t.Fatalf("backspace left %q", h.app().input)
	}
	h.send(tea.PasteMsg{Content: " The Book\nof\tNames\x1b[2J"})
	if got := h.app().input; got != "日本 The Book of Names [2J" {
		t.Fatalf("pasted input = %q", got)
	}
	for range 130 {
		h.press("a")
	}
	if got := cells(h.app().input); got > 120 {
		t.Fatalf("input is %d cells, cap is 120", got)
	}
	h.send(tea.PasteMsg{Content: strings.Repeat("x", 300)})
	if got := cells(h.app().input); got > 120 {
		t.Fatalf("paste grew input to %d cells", got)
	}
	h.press("tab")
	h.send(tea.PasteMsg{Content: "ignored"})
	if strings.Contains(h.app().input, "ignored") {
		t.Fatal("paste outside the search box changed the input")
	}
	h.press("/", "esc", "a", " ", "b")
	if got := h.app().input; got != "a b" {
		t.Fatalf("typed %q, want a space between words", got)
	}
}

// A failed discovery with no rows shows the error and the failing source.
// (Partial failures: TestSourceFailureKeepsRows.)
func TestDiscoveryErrorStates(t *testing.T) {
	h := newHarness(t, 120)
	h.browse(catalog.History)
	req := h.app().results.request
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Sources: map[string]catalog.SourceStatus{"abooklink": {Error: "HTTP request failed"}}}, done: true, err: errors.New("all catalog sources are unavailable")})
	view := h.view()
	if !strings.Contains(view, "all catalog sources are unavailable") || !strings.Contains(view, "abook.link unavailable: HTTP request failed") {
		t.Fatalf("total failure not shown:\n%s", view)
	}
}

func TestDownloadsEmptyAndOfflineStates(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	h.send(queueMsg{snapshot: queue.Snapshot{}})
	if !strings.Contains(h.view(), "No download jobs") {
		t.Fatalf("empty queue not stated:\n%s", h.view())
	}
	h.send(queueMsg{snapshot: queue.Snapshot{BackendError: map[string]string{"qbittorrent": "HTTP 403", "sabnzbd": "HTTP request failed"}}})
	view := h.view()
	for _, want := range []string{"qBittorrent offline (HTTP 403)", "SABnzbd offline (HTTP request failed)"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "last seen") {
		t.Errorf("offline backends with nothing observed claim a last-seen time:\n%s", view)
	}
}

func TestDownloadsScrollThroughManyJobs(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	var s queue.Snapshot
	for i := range 200 {
		s.Items = append(s.Items, queue.Item{Backend: "sabnzbd", ID: fmt.Sprint("SABnzbd_nzo_", i), Title: fmt.Sprintf("Job %03d", i), State: queue.Completed})
	}
	h.send(queueMsg{snapshot: s})
	for range 150 {
		h.press("down")
	}
	view := h.view()
	if !strings.Contains(view, "› SAB Job 150") || strings.Contains(view, "Job 000") {
		t.Fatalf("cursor row not in view after scrolling:\n%s", view)
	}
	offset := h.app().downloads.offset
	h.press("up")
	if h.app().downloads.offset != offset {
		t.Fatal("moving up inside the view scrolled the list")
	}
	if lines := strings.Split(view, "\n"); len(lines) != 30 {
		t.Fatalf("frame has %d lines", len(lines))
	}
}

// Wide failed rows keep the title beside the error. The queue service has
// already sanitised the error (TestRefreshSanitisesBackendText).
func TestFailedRowKeepsTitleAndError(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	h.queue.snapshot = queue.Snapshot{Items: []queue.Item{{Backend: "sabnzbd", ID: "SABnzbd_nzo_f", Title: "Broken Book", State: queue.Failed, Error: "Repair failed, not enough repair blocks (12 short)"}}}
	h.press("r")
	view := h.view()
	if !strings.Contains(view, "Broken Book") || !strings.Contains(view, "not enough repair blocks") {
		t.Fatalf("failed row lost its title or error:\n%s", view)
	}
}
