package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/queue"
	"github.com/Nomadcxx/yorkie/internal/store"
)

const hash = "e06f599bcb9d8ba1573db3d7030025680bef00f4"

type fakeSource struct{}

func (fakeSource) Name() string { return "bay" }
func (fakeSource) Search(context.Context, string) ([]catalog.Entry, error) {
	return []catalog.Entry{{Identity: catalog.Identity{Source: "bay", SourceID: "book"}, Kind: catalog.KindTorrent, Title: "Book", Format: "M4B"}}, nil
}
func (s fakeSource) Latest(ctx context.Context, _ catalog.Category) ([]catalog.Entry, error) {
	return s.Search(ctx, "")
}
func (fakeSource) Details(_ context.Context, e catalog.Entry) (catalog.Entry, error) {
	e.Description = "A described book."
	return e, nil
}
func (fakeSource) Artifact(context.Context, catalog.Entry) (artifact.Artifact, error) {
	return artifact.Artifact{Kind: catalog.KindTorrent, Filename: "book.torrent", Bytes: []byte("d4:infoe"), InfoHash: hash}, nil
}

type fakeBackend struct{ paused []string }

func (*fakeBackend) Add(context.Context, artifact.Artifact) (string, error) { return hash, nil }
func (*fakeBackend) Items(context.Context) ([]queue.Item, error) {
	return []queue.Item{{ID: hash, Title: "Book", State: queue.Downloading, FinalPath: "/secret/path"}}, nil
}
func (b *fakeBackend) Pause(_ context.Context, id string) error {
	b.paused = append(b.paused, id)
	return nil
}
func (*fakeBackend) Resume(context.Context, string) error { return nil }

func TestCommands(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	backend := &fakeBackend{}
	svc := Services{
		DB:         db,
		Catalog:    catalog.NewService(db, fakeSource{}),
		Dispatcher: downloader.NewDispatcher(db, downloader.Target{Name: "qbittorrent", Category: "AUDIOBOOK", Scope: "test", Client: backend}, downloader.Target{}, fakeSource{}),
		Queue:      queue.New(nil, "", queue.Backend{Name: "qbittorrent", Reader: backend}),
		Controls:   map[string]queue.Controller{"qbittorrent": backend},
		Checks:     []Check{{Name: "sabnzbd", Run: func(context.Context) error { return errors.New("service rejected authorization") }}},
		Config:     "SABNZBD_API_KEY=[set]",
	}
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := Run(ctx, args, svc, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	for _, args := range [][]string{{}, {"bogus"}, {"search"}, {"latest", "romance"}, {"queue", "extra"}, {"download", "bay:book"}} {
		if code, _, _ := run(args...); code != 2 {
			t.Fatalf("%v exit = %d, want usage error", args, code)
		}
	}
	if pending, _ := db.PendingDownloads(ctx); len(pending) != 0 {
		t.Fatal("an unconfirmed download reserved a submission")
	}

	code, out, _ := run("search", "--json", "book")
	var found catalog.Discovery
	if code != 0 || json.Unmarshal([]byte(out), &found) != nil || len(found.Entries) != 1 || found.Entries[0].Key() != "bay:book" {
		t.Fatalf("search = %d %q", code, out)
	}
	if code, out, _ := run("latest", "scifi"); code != 0 || !strings.Contains(out, "new") || !strings.Contains(out, "bay:book") {
		t.Fatalf("latest = %d %q", code, out)
	}
	code, out, _ = run("details", "--json", "bay:book")
	var entry catalog.Entry
	if code != 0 || json.Unmarshal([]byte(out), &entry) != nil || entry.Description != "A described book." || entry.SeenAt == nil {
		t.Fatalf("details = %d %q", code, out)
	}
	code, out, _ = run("download", "--yes", "--json", "bay:book")
	var receipt downloader.Receipt
	if code != 0 || json.Unmarshal([]byte(out), &receipt) != nil || receipt.RemoteID != hash || receipt.Category != "AUDIOBOOK" {
		t.Fatalf("download = %d %q", code, out)
	}
	if code, out, _ := run("search", "book"); code != 0 || !strings.HasPrefix(out, "downloaded") {
		t.Fatalf("downloaded marker missing: %q", out)
	}

	code, out, _ = run("queue", "--json")
	var snapshot queue.Snapshot
	if code != 0 || json.Unmarshal([]byte(out), &snapshot) != nil || len(snapshot.Items) != 1 || strings.Contains(out, "secret") {
		t.Fatalf("queue = %d %q", code, out)
	}
	if code, _, _ := run("pause", "qbittorrent:"+hash); code != 0 || len(backend.paused) != 1 || backend.paused[0] != hash {
		t.Fatalf("pause = %d, paused %v", code, backend.paused)
	}
	if code, _, _ := run("pause", "sabnzbd:x"); code != 1 {
		t.Fatal("paused through an unconfigured backend")
	}

	other := catalog.Identity{Source: "bay", SourceID: "other"}
	if err := db.UpsertSummary(ctx, catalog.Entry{Identity: other, Kind: catalog.KindTorrent, Title: "Other"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.Reserve(ctx, other, "sabnzbd", "audio", "", "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	code, out, _ = run("doctor", "--json")
	var report struct {
		Checks  []checkResult           `json:"checks"`
		Pending []store.PendingDownload `json:"unresolved_submissions"`
	}
	if code != 1 || json.Unmarshal([]byte(out), &report) != nil || report.Checks[0].OK || len(report.Pending) != 1 || report.Pending[0].Key() != "bay:other" {
		t.Fatalf("doctor = %d %q", code, out)
	}
	if code, _, _ := run("release", "bay:other"); code != 2 {
		t.Fatal("released without confirmation")
	}
	if code, _, _ := run("release", "--yes", "bay:other"); code != 0 {
		t.Fatal("could not release an unresolved submission")
	}
	if code, _, _ := run("release", "--yes", "bay:book"); code != 1 {
		t.Fatal("released an acknowledged submission")
	}
}

// hostileSource returns scraped fields with line breaks and terminal escapes.
type hostileSource struct{ fakeSource }

const hostile = "Evil\x1b]52;c;ZXZpbA==\x07\nbay:fake  Fake entry\x1b[2J"

func (hostileSource) Search(context.Context, string) ([]catalog.Entry, error) {
	return []catalog.Entry{{Identity: catalog.Identity{Source: "bay", SourceID: "book"}, Kind: catalog.KindTorrent, Title: hostile, Format: "M4B\x1b[31m"}}, nil
}
func (s hostileSource) Latest(ctx context.Context, _ catalog.Category) ([]catalog.Entry, error) {
	return s.Search(ctx, "")
}
func (hostileSource) Details(_ context.Context, e catalog.Entry) (catalog.Entry, error) {
	e.Author, e.Description = hostile, "Line one\x1b]8;;http://evil\x07\nLine two"
	return e, nil
}

// Human output of discovered entries stays one line per entry and carries
// no terminal control sequences, from the Discover call site onwards.
func TestHumanOutputNeutralisesScrapedText(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := Services{DB: db, Catalog: catalog.NewService(db, hostileSource{})}
	for _, args := range [][]string{{"search", "book"}, {"latest", "history"}, {"details", "bay:book"}} {
		var stdout, stderr bytes.Buffer
		if code := Run(ctx, args, svc, &stdout, &stderr); code != 0 {
			t.Fatalf("%v exit %d: %s", args, code, stderr.String())
		}
		out := stdout.String()
		if strings.ContainsRune(out, '\x1b') || strings.ContainsRune(out, '\x07') {
			t.Errorf("%v printed a control sequence: %q", args, out)
		}
		if args[0] != "details" && strings.Count(out, "\n") != 1 {
			t.Errorf("%v printed %d lines for one entry: %q", args, strings.Count(out, "\n"), out)
		}
	}
}
