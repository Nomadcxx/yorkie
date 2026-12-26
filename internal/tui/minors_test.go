package tui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/queue"
	"github.com/charmbracelet/x/ansi/kitty"
)

// update applies msg without running the returned command, so tests can see
// the state before any background work answers.
func (h *harness) update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	h.model, cmd = h.model.Update(msg)
	return cmd
}

// M2: a new search starts empty; a refresh keeps rows and selection.
func TestNewSearchClearsOldRowsButRefreshKeepsThem(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"), entry("b", "Second"))
	h.browse(catalog.History, "down")
	h.update(keyMsg("r"))
	if r := h.app().results; len(r.entries) != 2 || r.selected != "audiobookbay:b" {
		t.Fatalf("refresh dropped rows or selection: %d rows, selected %q", len(r.entries), r.selected)
	}
	h.press("/", "x")
	h.update(keyMsg("enter"))
	if r := h.app().results; len(r.entries) != 0 || r.cursor != 0 || r.selected != "" || r.offset != 0 || r.scroll != 0 {
		t.Fatalf("new search kept old state: %d rows, cursor %d, selected %q", len(r.entries), r.cursor, r.selected)
	}
}

type countingCovers struct {
	calls   atomic.Int32
	block   chan struct{}
	err     error
	release sync.Once
}

func (c *countingCovers) Get(ctx context.Context, _ string) (image.Image, error) {
	c.calls.Add(1)
	if c.block != nil {
		select {
		case <-c.block:
		case <-ctx.Done():
		}
	}
	if c.err != nil {
		return nil, c.err
	}
	return image.NewRGBA(image.Rect(0, 0, 10, 10)), nil
}

func newCoverHarness(t *testing.T, covers Covers, entries ...catalog.Entry) *harness {
	h := newKittyHarness(t, entries...)
	h.model = h.app().WithServices(context.Background(), Services{
		Catalog: h.catalog, Dispatcher: h.dispatch, Queue: h.queue, Covers: covers, Kitty: true,
		Controls: map[string]queue.Controller{}, Open: func(string) error { return nil },
	})
	return h
}

// M3: one fetch per cover while it is in flight, and no retry of a failure.
func TestCoverFetchedOncePerKey(t *testing.T) {
	slow := &countingCovers{block: make(chan struct{})}
	t.Cleanup(func() { close(slow.block) })
	h := newCoverHarness(t, slow, withCover("a", "First"))
	h.browse(catalog.History)
	for range 3 {
		h.send(coverDueMsg{key: "audiobookbay:a"})
	}
	if got := slow.calls.Load(); got != 1 {
		t.Fatalf("in-flight cover fetched %d times", got)
	}

	failing := &countingCovers{err: errors.New("offline")}
	h = newCoverHarness(t, failing, withCover("a", "First"), withCover("b", "Second"))
	h.browse(catalog.History)
	h.send(coverDueMsg{key: "audiobookbay:a"})
	h.press("down", "up")
	h.send(coverDueMsg{key: "audiobookbay:a"})
	if got := failing.calls.Load(); got != 1 {
		t.Fatalf("failed cover fetched %d times", got)
	}
}

// M7: the prompt names the confirmed entry, and y on an entry that left the
// list submits nothing and says so.
func TestConfirmationFollowsTheConfirmedEntry(t *testing.T) {
	h := newHarness(t, 200, entry("a", "First"), entry("b", "Second"))
	h.browse(catalog.History, "d")
	req := h.app().results.request
	h.send(discoveryMsg{request: req, discovery: catalog.Discovery{Entries: []catalog.Entry{entry("b", "Second")}}})
	if !strings.Contains(h.view(), `Download "First"`) {
		t.Fatalf("prompt no longer names the confirmed entry:\n%s", lastLine(h.view()))
	}
	h.press("y")
	if len(h.dispatch.calls) != 0 {
		t.Fatalf("submitted %v after the confirmed entry left the list", h.dispatch.calls)
	}
	if !strings.Contains(lastLine(h.view()), "not submitted") {
		t.Fatalf("no toast for the dropped confirmation: %q", lastLine(h.view()))
	}
}

func lastLine(view string) string {
	lines := strings.Split(view, "\n")
	return lines[len(lines)-1]
}

type blockingQueue struct {
	calls atomic.Int32
	block chan struct{}
}

func (q *blockingQueue) Refresh(ctx context.Context) queue.Snapshot {
	q.calls.Add(1)
	select {
	case <-q.block:
	case <-ctx.Done():
	}
	return queue.Snapshot{}
}

// M8: the first poll started by Init counts as running.
func TestInitPollIsNotDuplicated(t *testing.T) {
	q := &blockingQueue{block: make(chan struct{})}
	t.Cleanup(func() { close(q.block) })
	app := NewApp(&config.Config{Exists: true, CoverProtocol: config.CoverNone}, true).WithServices(context.Background(), Services{Queue: q})
	h := &harness{t: t, model: app}
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	h.run(app.Init())
	h.press("f3")
	if got := q.calls.Load(); got != 1 {
		t.Fatalf("Refresh called %d times, want 1", got)
	}
}

// M10: a snapshot that could not be saved says so on Downloads.
func TestStoreErrorIsShown(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	s := snapshot()
	s.StoreError = "could not save the queue snapshot"
	h.send(queueMsg{snapshot: s})
	if !strings.Contains(h.view(), "could not save the queue snapshot") {
		t.Fatalf("store error missing:\n%s", h.view())
	}
}

type heldDispatcher struct{ block chan struct{} }

func (d heldDispatcher) Submit(ctx context.Context, _ catalog.Identity) (downloader.Receipt, error) {
	<-d.block
	return downloader.Receipt{}, ctx.Err()
}

func (heldDispatcher) Status(context.Context, catalog.Identity) (downloader.Previous, error) {
	return downloader.Previous{}, nil
}

func (d heldDispatcher) Resubmit(ctx context.Context, id catalog.Identity) (downloader.Receipt, error) {
	return d.Submit(ctx, id)
}

// M11: q asks before quitting while a submission is in flight; Ctrl+C does not.
func TestQuitAsksDuringSubmission(t *testing.T) {
	held := heldDispatcher{block: make(chan struct{})}
	t.Cleanup(func() { close(held.block) })
	h := newHarness(t, 200, entry("a", "First"))
	h.model = h.app().WithServices(context.Background(), Services{Catalog: h.catalog, Dispatcher: held, Queue: h.queue})
	h.browse(catalog.History, "d", "y")
	if cmd := h.update(keyMsg("q")); isQuit(cmd) {
		t.Fatal("q quit while a submission was in flight")
	}
	if !strings.Contains(lastLine(h.view()), "Quit anyway? y quit") {
		t.Fatalf("no quit prompt: %q", lastLine(h.view()))
	}
	if cmd := h.update(keyMsg("n")); isQuit(cmd) {
		t.Fatal("n quit")
	}
	h.update(keyMsg("q"))
	if cmd := h.update(keyMsg("y")); !isQuit(cmd) {
		t.Fatal("y did not quit")
	}
	if cmd := h.update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl})); !isQuit(cmd) {
		t.Fatal("ctrl+c did not quit at once")
	}
}

func isQuit(cmd tea.Cmd) bool {
	for _, msg := range collect(cmd) {
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
	}
	return false
}

// M13: the whole cover path: schedule, fetch, transmit once, draw placeholders.
func TestCoverRenderPath(t *testing.T) {
	var calls []string
	stub := transmit
	transmit = func(img image.Image, id, cols, rows int) (string, error) {
		calls = append(calls, fmt.Sprint(id, cols, rows))
		return "<kitty>", nil
	}
	t.Cleanup(func() { transmit = stub })
	h := newCoverHarness(t, &countingCovers{}, withCover("a", "First"))
	h.browse(catalog.History)
	h.send(coverDueMsg{key: "audiobookbay:a"})
	if len(calls) != 1 || calls[0] != "42 20 10" {
		t.Fatalf("transmit calls = %q, want one for image 42 at 20x10", calls)
	}
	if !strings.ContainsRune(h.view(), kitty.Placeholder) {
		t.Fatal("view lacks the placeholder cells")
	}
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	if len(calls) != 1 {
		t.Fatalf("an unchanged box was transmitted again: %q", calls)
	}
}
