package tui

import (
	"context"
	"errors"
	"image"
	"slices"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

type fakeCatalog struct {
	mu        sync.Mutex
	entries   []catalog.Entry
	sources   map[string]catalog.SourceStatus
	opened    []catalog.Identity
	discovers int
}

func (f *fakeCatalog) Discover(_ context.Context, _ string, _ []catalog.Category, emit func(catalog.Discovery)) (catalog.Discovery, error) {
	f.mu.Lock()
	f.discovers++
	d := catalog.Discovery{Entries: append([]catalog.Entry(nil), f.entries...), Sources: f.sources}
	f.mu.Unlock()
	if emit != nil {
		emit(d)
	}
	return d, nil
}

func (f *fakeCatalog) Open(_ context.Context, id catalog.Identity) (catalog.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, id)
	for i, e := range f.entries {
		if e.Identity == id {
			now := time.Now()
			e.SeenAt, e.Description = &now, "Full description of "+e.Title
			f.entries[i] = e
			return e, nil
		}
	}
	return catalog.Entry{}, errors.New("missing")
}

func (f *fakeCatalog) Listed(context.Context, catalog.Category) ([]catalog.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]catalog.Entry(nil), f.entries...), nil
}

func (f *fakeCatalog) Statuses(context.Context) (map[string]catalog.SourceStatus, error) {
	return f.sources, nil
}

type fakeDispatcher struct {
	mu       sync.Mutex
	calls    []catalog.Identity
	resent   []catalog.Identity
	previous downloader.Previous
	checkErr error
}

func (f *fakeDispatcher) Status(context.Context, catalog.Identity) (downloader.Previous, error) {
	return f.previous, f.checkErr
}

func (f *fakeDispatcher) Resubmit(_ context.Context, id catalog.Identity) (downloader.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resent = append(f.resent, id)
	return downloader.Receipt{Backend: "qbittorrent", RemoteID: "hash", Category: "AUDIOBOOK"}, nil
}

func (f *fakeDispatcher) Submit(_ context.Context, id catalog.Identity) (downloader.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id)
	return downloader.Receipt{Backend: "qbittorrent", RemoteID: "hash", Category: "AUDIOBOOK"}, nil
}

type fakeQueue struct{ snapshot queue.Snapshot }

func (f *fakeQueue) Refresh(context.Context) queue.Snapshot { return f.snapshot }

type fakeControl struct {
	mu      sync.Mutex
	actions []string
}

func (f *fakeControl) Pause(_ context.Context, id string) error  { return f.record("pause " + id) }
func (f *fakeControl) Resume(_ context.Context, id string) error { return f.record("resume " + id) }
func (f *fakeControl) record(a string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, a)
	return nil
}

type noCovers struct{}

func (noCovers) Get(context.Context, string) (image.Image, error) { return nil, errors.New("offline") }

func entry(id, title string) catalog.Entry {
	return catalog.Entry{Identity: catalog.Identity{Source: "audiobookbay", SourceID: id}, Kind: catalog.KindTorrent, Title: title, Categories: []catalog.Category{catalog.History}}
}

type harness struct {
	t        *testing.T
	model    tea.Model
	catalog  *fakeCatalog
	dispatch *fakeDispatcher
	queue    *fakeQueue
	control  *fakeControl
}

func newHarness(t *testing.T, width int, entries ...catalog.Entry) *harness {
	return newHarnessKeys(t, width, config.Keys{}, entries...)
}

// newHarnessKeys is newHarness with a custom set of rebindable keys. An
// empty Keys keeps the defaults.
func newHarnessKeys(t *testing.T, width int, keys config.Keys, entries ...catalog.Entry) *harness {
	h := &harness{t: t, catalog: &fakeCatalog{entries: entries, sources: map[string]catalog.SourceStatus{}}, dispatch: &fakeDispatcher{}, queue: &fakeQueue{}, control: &fakeControl{}}
	app := NewApp(&config.Config{Exists: true, CoverProtocol: config.CoverNone, QBittorrentCategory: "AUDIOBOOK", SABnzbdCategory: "audio", Keys: keys}, true).WithServices(context.Background(), Services{
		Catalog: h.catalog, Dispatcher: h.dispatch, Queue: h.queue, Covers: noCovers{},
		Controls: map[string]queue.Controller{"qbittorrent": h.control, "sabnzbd": h.control},
		Open:     func(string) error { return nil },
	})
	h.model = app
	h.send(tea.WindowSizeMsg{Width: width, Height: 30})
	h.run(app.Init())
	return h
}

// run executes cmd and feeds its messages back, dropping commands that do not
// finish promptly (timers) so tests never sleep.
func (h *harness) run(cmd tea.Cmd) {
	for _, msg := range collect(cmd) {
		h.send(msg)
	}
}

func collect(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if batch, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range batch {
				out = append(out, collect(c)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(100 * time.Millisecond):
		return nil
	}
}

func (h *harness) send(msg tea.Msg) {
	var cmd tea.Cmd
	h.model, cmd = h.model.Update(msg)
	h.run(cmd)
}

func (h *harness) press(keys ...string) {
	for _, k := range keys {
		h.send(keyMsg(k))
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	special := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "up": tea.KeyUp, "down": tea.KeyDown, "f1": tea.KeyF1, "f2": tea.KeyF2, "f3": tea.KeyF3, "f4": tea.KeyF4, "f5": tea.KeyF5, "tab": tea.KeyTab, "backspace": tea.KeyBackspace, "delete": tea.KeyDelete}
	if code, ok := special[k]; ok {
		return tea.KeyPressMsg(tea.Key{Code: code})
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg(tea.Key{Code: r, Text: k})
}

func (h *harness) view() string { return h.model.View().Content }

func (h *harness) app() App { return h.model.(App) }

// browse ticks category on Home through its controls, browses the ticked
// categories, then presses keys.
func (h *harness) browse(category catalog.Category, keys ...string) {
	h.press("f1")
	i := slices.Index(homeCategories[:], category)
	for range homeFocusCount {
		if h.app().home.focus == i+1 {
			break
		}
		h.press("tab")
	}
	if !h.app().home.ticked[i] {
		h.press(" ")
	}
	h.press("enter")
	h.press(keys...)
}
