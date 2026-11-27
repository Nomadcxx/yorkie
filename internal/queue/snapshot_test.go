package queue_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/queue"
)

type memoryStore map[string][]byte

func (m memoryStore) SaveQueueSnapshot(_ context.Context, scope string, observed time.Time, data []byte) error {
	m[scope] = append([]byte(observed.UTC().Format(time.RFC3339Nano)+"\n"), data...)
	return nil
}

func (m memoryStore) QueueSnapshot(_ context.Context, scope string) (time.Time, []byte, error) {
	raw, ok := m[scope]
	if !ok {
		return time.Time{}, nil, sql.ErrNoRows
	}
	for i, b := range raw {
		if b == '\n' {
			at, err := time.Parse(time.RFC3339Nano, string(raw[:i]))
			return at, raw[i+1:], err
		}
	}
	return time.Time{}, nil, errors.New("corrupt")
}

type reader struct {
	items []queue.Item
	err   error
}

func (r reader) Items(context.Context) ([]queue.Item, error) { return r.items, r.err }

func TestSnapshotSurvivesRestartPerScope(t *testing.T) {
	ctx := context.Background()
	store := memoryStore{}
	online := queue.Backend{Name: "sabnzbd", Scope: "http://sab/ audio", Reader: reader{items: []queue.Item{{ID: "SABnzbd_nzo_1", Title: "Book", State: queue.Downloading}}}}
	first := queue.New(nil, "", online)
	first.UseStore(store)
	if got := first.Refresh(ctx); len(got.Items) != 1 || got.BackendError["sabnzbd"] != "" {
		t.Fatalf("online refresh = %+v", got)
	}

	offline := online
	offline.Reader = reader{err: errors.New("offline")}
	restarted := queue.New(nil, "", offline)
	restarted.UseStore(store)
	got := restarted.Refresh(ctx)
	if len(got.Items) != 1 || got.Items[0].Title != "Book" {
		t.Fatalf("restart lost the last-good snapshot: %+v", got)
	}
	if got.BackendError["sabnzbd"] == "" || got.Observed["sabnzbd"].IsZero() {
		t.Fatalf("restored snapshot is not marked stale with its observation time: %+v", got)
	}

	moved := offline
	moved.Scope = "http://other-sab/ audio"
	other := queue.New(nil, "", moved)
	other.UseStore(store)
	if got := other.Refresh(ctx); len(got.Items) != 0 {
		t.Fatalf("another endpoint showed this instance's queue: %+v", got.Items)
	}
}

func TestSnapshotKeepsFinalPathForLibraryChecks(t *testing.T) {
	ctx := context.Background()
	store := memoryStore{}
	backend := queue.Backend{Name: "qbittorrent", Scope: "s", Reader: reader{items: []queue.Item{{ID: "h", Title: "Done", State: queue.Seeding, Complete: true, FinalPath: "/books/Done"}}}}
	first := queue.New(nil, "", backend)
	first.UseStore(store)
	first.Refresh(ctx)
	backend.Reader = reader{err: errors.New("offline")}
	restarted := queue.New(nil, "", backend)
	restarted.UseStore(store)
	if got := restarted.Refresh(ctx); len(got.Items) != 1 || got.Items[0].FinalPath != "/books/Done" {
		t.Fatalf("restored item lost its final path: %+v", got.Items)
	}
}

// Downloader errors carry poster-controlled filenames.
func TestRefreshSanitisesBackendText(t *testing.T) {
	svc := queue.New(nil, "", queue.Backend{Name: "sabnzbd", Reader: reader{items: []queue.Item{{ID: "SABnzbd_nzo_1", Title: "Book", State: queue.Failed, Error: "bad \x1b]52;c;ZXZpbA==\x07par2\nfile", Category: "au\x1bdio"}}}})
	got := svc.Refresh(context.Background())
	if item := got.Items[0]; strings.ContainsAny(item.Error+item.Category, "\x1b\x07\n") {
		t.Fatalf("unsanitised backend text: %q %q", item.Error, item.Category)
	}
}

type countingStore struct {
	memoryStore
	writes int
}

func (c *countingStore) SaveQueueSnapshot(ctx context.Context, scope string, observed time.Time, data []byte) error {
	c.writes++
	return c.memoryStore.SaveQueueSnapshot(ctx, scope, observed, data)
}

// M9: an unchanged queue is not rewritten on every poll.
func TestUnchangedSnapshotIsNotRewritten(t *testing.T) {
	ctx := context.Background()
	store := &countingStore{memoryStore: memoryStore{}}
	r := &reader{items: []queue.Item{{ID: "h", Title: "Book", State: queue.Downloading}}}
	svc := queue.New(nil, "", queue.Backend{Name: "qbittorrent", Scope: "s", Reader: r})
	svc.UseStore(store)
	svc.Refresh(ctx)
	svc.Refresh(ctx)
	if store.writes != 1 {
		t.Fatalf("writes = %d after two identical refreshes, want 1", store.writes)
	}
	r.items = []queue.Item{{ID: "h", Title: "Book", State: queue.Paused}}
	svc.Refresh(ctx)
	if store.writes != 2 {
		t.Fatalf("writes = %d after a change, want 2", store.writes)
	}
}
