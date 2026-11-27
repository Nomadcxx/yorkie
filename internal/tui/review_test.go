package tui

import (
	"context"
	"image"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

type bigCovers struct{}

func (bigCovers) Get(context.Context, string) (image.Image, error) {
	return image.NewRGBA(image.Rect(0, 0, 2000, 1000)), nil
}

func newKittyHarness(t *testing.T, entries ...catalog.Entry) *harness {
	h := &harness{t: t, catalog: &fakeCatalog{entries: entries, sources: map[string]catalog.SourceStatus{}}, dispatch: &fakeDispatcher{}, queue: &fakeQueue{}, control: &fakeControl{}}
	h.model = NewApp(&config.Config{Exists: true, CoverProtocol: config.CoverKitty}, false).WithServices(context.Background(), Services{
		Catalog: h.catalog, Dispatcher: h.dispatch, Queue: h.queue, Covers: bigCovers{}, Kitty: true,
		Controls: map[string]queue.Controller{}, Open: func(string) error { return nil },
	})
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	return h
}

func withCover(id, title string) catalog.Entry {
	e := entry(id, title)
	e.CoverURL = "https://img.example/" + id + ".jpg"
	return e
}

// I1: a pause confirmed for one job must not act on whichever row replaced it.
func TestControlConfirmationTargetsTheShownJob(t *testing.T) {
	h := newHarness(t, 120)
	h.press("f3")
	h.send(queueMsg{snapshot: snapshot()})
	h.press("s") // active filter: Active Book, Paused Book
	h.press("p") // pause Active Book
	finished := snapshot()
	finished.Items[1].State, finished.Items[1].Complete = queue.Completed, true
	h.send(queueMsg{snapshot: finished})
	h.press("y")
	if len(h.control.actions) != 0 {
		t.Fatalf("confirmation acted on another job: %v", h.control.actions)
	}
}

// I2: a newline in an untrusted title must not add a terminal line.
func TestNewlineTitleStaysOnOneLine(t *testing.T) {
	h := newHarness(t, 120, entry("a", "Real\n  • Fake Entry"), entry("b", "Second"))
	h.browse(catalog.History)
	if lines := strings.Split(h.view(), "\n"); len(lines) != 30 {
		t.Fatalf("frame has %d lines, want 30", len(lines))
	}
	h.press("d", "y")
	if strings.Count(h.view(), "\n") != 29 {
		t.Fatal("toast broke the frame")
	}
}

// I4: a late cover must not replace the selected entry's cover.
func TestStaleCoverIsIgnored(t *testing.T) {
	h := newKittyHarness(t, withCover("a", "First"), withCover("b", "Second"))
	h.browse(catalog.History)
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	h.press("down")
	h.send(coverMsg{key: "audiobookbay:b", img: img})
	if !h.app().coverReady() {
		t.Fatal("current cover was not transmitted")
	}
	h.send(coverMsg{key: "audiobookbay:a", img: img})
	if h.app().results.cover.key != "audiobookbay:b" || !h.app().coverReady() {
		t.Fatalf("stale cover replaced the current one: %q", h.app().results.cover.key)
	}
}

// I5: covers are shrunk off the event loop, before they reach Update.
func TestCoverIsShrunkInTheFetch(t *testing.T) {
	h := newKittyHarness(t, withCover("a", "First"))
	h.browse(catalog.History)
	// Run the command directly: shrinking is slow under -race and collect
	// would drop it as a timer.
	app := h.app()
	msg, ok := app.fetchCover("audiobookbay:a")().(coverMsg)
	if !ok || msg.img == nil {
		t.Fatalf("fetch produced %#v", msg)
	}
	if b := msg.img.Bounds(); b.Dx() > 480 || b.Dy() > 480 {
		t.Fatalf("fetched cover is %v, want ≤480px", b)
	}
}

// I6: scrolling and list offsets are clamped in the model, not the view.
func TestDetailScrollIsClamped(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"))
	h.browse(catalog.History, "enter")
	for range 40 {
		h.press("j")
	}
	if got := h.app().results.scroll; got != 0 {
		t.Fatalf("scroll = %d past a one-line description", got)
	}
}

func TestListOffsetPersists(t *testing.T) {
	var entries []catalog.Entry
	for i := range 60 {
		entries = append(entries, entry(string(rune('A'+i)), "Book"))
	}
	h := newHarness(t, 120, entries...)
	h.browse(catalog.History)
	for range 40 {
		h.press("down")
	}
	offset := h.app().results.offset
	if offset == 0 {
		t.Fatal("offset was not kept in the model")
	}
	h.press("up")
	if h.app().results.offset != offset {
		t.Fatalf("moving up within the view scrolled the list: %d → %d", offset, h.app().results.offset)
	}
}
