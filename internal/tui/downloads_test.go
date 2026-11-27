package tui

import (
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/queue"
)

func ptr[T any](v T) *T { return &v }

func snapshot() queue.Snapshot {
	return queue.Snapshot{Items: []queue.Item{
		{Backend: "sabnzbd", ID: "SABnzbd_nzo_done", Title: "Done Book", State: queue.Completed, Complete: true, LibraryStatus: queue.LibraryAvailable},
		{Backend: "qbittorrent", ID: "hash1", Title: "Active Book", State: queue.Downloading, Progress: ptr(0.42), BytesTotal: ptr(int64(500 << 20)), DownloadBPS: ptr(int64(2 << 20)), ETASeconds: ptr(int64(125))},
		{Backend: "sabnzbd", ID: "SABnzbd_nzo_p", Title: "Paused Book", State: queue.Paused},
	}}
}

func TestDownloadsSortActiveFirstAndShowProgress(t *testing.T) {
	h := newHarness(t, 120)
	h.queue.snapshot = snapshot()
	h.press("f3")
	h.send(queueMsg{snapshot: h.queue.snapshot})
	rows := h.app().downloads.visible()
	if len(rows) != 3 || rows[0].Title != "Active Book" || rows[2].Title != "Done Book" {
		t.Fatalf("order = %v", titles(rows))
	}
	view := h.view()
	for _, want := range []string{"42%", "2.0 MiB/s", "2m05s", "In library"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
}

func titles(items []queue.Item) []string {
	var out []string
	for _, i := range items {
		out = append(out, i.Title)
	}
	return out
}

func TestQueueFailureKeepsLastGoodRows(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	h.send(queueMsg{snapshot: snapshot()})
	stale := snapshot()
	stale.BackendError = map[string]string{"sabnzbd": "HTTP request failed"}
	h.send(queueMsg{snapshot: stale})
	if len(h.app().downloads.visible()) != 3 {
		t.Fatal("rows were cleared")
	}
	if !strings.Contains(h.view(), "SABnzbd offline") {
		t.Fatalf("stale backend not labelled:\n%s", h.view())
	}
}

func TestSelectionStableAcrossRefresh(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	h.send(queueMsg{snapshot: snapshot()})
	h.press("down")
	if h.app().downloads.selected != "sabnzbd:SABnzbd_nzo_p" {
		t.Fatalf("selected = %q", h.app().downloads.selected)
	}
	reordered := snapshot()
	reordered.Items = append([]queue.Item{{Backend: "qbittorrent", ID: "hash0", Title: "New", State: queue.Downloading}}, reordered.Items...)
	h.send(queueMsg{snapshot: reordered})
	if h.app().downloads.selected != "sabnzbd:SABnzbd_nzo_p" {
		t.Fatalf("selection moved to %q", h.app().downloads.selected)
	}
}

func TestPauseResumeNeedConfirmationAndTargetOneItem(t *testing.T) {
	h := newHarness(t, 120)
	h.queue.snapshot = snapshot()
	h.press("f3")
	h.send(queueMsg{snapshot: snapshot()})
	h.press("p")
	if len(h.control.actions) != 0 {
		t.Fatal("pause ran without confirmation")
	}
	h.press("y")
	h.press("down", "u", "y")
	if got := strings.Join(h.control.actions, ","); got != "pause hash1,resume SABnzbd_nzo_p" {
		t.Fatalf("actions = %s", got)
	}
}

func TestControlsDisabledForCompletedAndNoDelete(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	h.send(queueMsg{snapshot: snapshot()})
	h.press("down", "down", "p", "y", "u", "y", "delete", "x", "y")
	if len(h.control.actions) != 0 {
		t.Fatalf("completed item was controlled: %v", h.control.actions)
	}
}

func TestBackendFilter(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	h.send(queueMsg{snapshot: snapshot()})
	h.press("b")
	rows := h.app().downloads.visible()
	if len(rows) != 1 || rows[0].Backend != "qbittorrent" {
		t.Fatalf("qbittorrent filter = %v", titles(rows))
	}
	h.press("b")
	if rows := h.app().downloads.visible(); len(rows) != 2 {
		t.Fatalf("sabnzbd filter = %v", titles(rows))
	}
}

func TestDownloadsFilterStaysVisibleWithLongSummary(t *testing.T) {
	h := newHarness(t, 80)
	jobs := snapshot()
	jobs.Items = append(jobs.Items,
		queue.Item{Backend: "sabnzbd", ID: "q", State: queue.Queued},
		queue.Item{Backend: "sabnzbd", ID: "f", State: queue.Failed},
		queue.Item{Backend: "qbittorrent", ID: "seed", State: queue.Seeding},
	)
	h.queue.snapshot = jobs
	h.press("f3", "s")
	if !strings.Contains(h.view(), "[all backends, active]") {
		t.Fatal("the downloads summary hid the current filter")
	}
}

func TestPollIntervalFollowsActivity(t *testing.T) {
	if got := pollInterval(snapshot()); got != activePoll {
		t.Fatalf("active interval = %v", got)
	}
	if got := pollInterval(queue.Snapshot{}); got != idlePoll {
		t.Fatalf("idle interval = %v", got)
	}
}
