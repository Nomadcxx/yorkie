package downloader_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/store"
)

type resolver struct{}

func (resolver) Name() string { return "bay" }
func (resolver) Artifact(context.Context, catalog.Entry) (artifact.Artifact, error) {
	return artifact.Artifact{Kind: catalog.KindTorrent, Filename: "example.torrent", Bytes: []byte("verified by resolver"), InfoHash: "known-hash"}, nil
}

type client struct {
	calls int
	found bool
}

func (c *client) Add(context.Context, artifact.Artifact) (string, error) {
	c.calls++
	return "", errors.New("lost response")
}
func (c *client) Lookup(context.Context, string) (bool, error) { return c.found, nil }

func TestAmbiguousUploadReconcilesWithoutReplay(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	entry := catalog.Entry{Identity: catalog.Identity{Source: "bay", SourceID: "1"}, Kind: catalog.KindTorrent, Title: "Example"}
	if err := db.UpsertSummary(ctx, entry, time.Now()); err != nil {
		t.Fatal(err)
	}
	backend := &client{}
	target := downloader.Target{Name: "qbittorrent", Category: "AUDIOBOOK", Scope: "local", Client: backend}
	service := downloader.NewDispatcher(db, target, downloader.Target{}, resolver{})
	if _, err := service.Submit(ctx, entry.Identity); !errors.Is(err, downloader.ErrPending) {
		t.Fatalf("submit = %v", err)
	}
	target.Scope = "other-profile"
	backend.found = true
	other := downloader.NewDispatcher(db, target, downloader.Target{}, resolver{})
	if _, err := other.Submit(ctx, entry.Identity); !errors.Is(err, downloader.ErrPending) {
		t.Fatalf("different profile reconciled: %v", err)
	}
	got, err := service.Submit(ctx, entry.Identity)
	if err != nil || got.RemoteID != "known-hash" || backend.calls != 1 {
		t.Fatalf("reconciled %+v, %v, uploads %d", got, err, backend.calls)
	}
	stored, err := db.Entry(ctx, entry.Identity)
	if err != nil || stored.DownloadedAt == nil {
		t.Fatalf("entry state = %+v, %v", stored, err)
	}
}

type nzbResolver struct {
	fail bool
	err  error
}

func (r *nzbResolver) Name() string { return "abooklink" }
func (r *nzbResolver) Artifact(context.Context, catalog.Entry) (artifact.Artifact, error) {
	if r.fail {
		return artifact.Artifact{}, r.err
	}
	return artifact.Artifact{Kind: catalog.KindNZB, Filename: "Glass Meridian.nzb", Bytes: []byte("<nzb/>"), Password: "pw"}, nil
}

type nzbClient struct {
	calls int
}

func (c *nzbClient) Add(context.Context, artifact.Artifact) (string, error) {
	c.calls++
	return "SABnzbd_nzo_1", nil
}

func TestOrdinaryResolutionFailureReleasesTheReservation(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	entry := catalog.Entry{
		Identity: catalog.Identity{Source: "abooklink", SourceID: "108042"},
		Kind:     catalog.KindNZB,
		Title:    "Glass Meridian",
	}
	if err := db.UpsertSummary(ctx, entry, time.Now()); err != nil {
		t.Fatal(err)
	}

	const retryMsg = "abook.link may have recorded the thanks; confirming again is safe"
	res := &nzbResolver{fail: true, err: &catalog.PublicError{Text: retryMsg}}
	sab := &nzbClient{}
	nzb := downloader.Target{Name: "sabnzbd", Category: "audio", Scope: "local", Client: sab}
	service := downloader.NewDispatcher(db, downloader.Target{}, nzb, res)

	_, err = service.Submit(ctx, entry.Identity)
	if err == nil || errors.Is(err, downloader.ErrPending) || err.Error() != retryMsg {
		t.Fatalf("first submit err = %v, want %q", err, retryMsg)
	}
	if sab.calls != 0 {
		t.Fatalf("sabnzbd Add calls = %d, want 0", sab.calls)
	}
	pending, err := db.PendingDownloads(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("PendingDownloads = %+v, %v, want empty", pending, err)
	}

	res.fail = false
	got, err := service.Submit(ctx, entry.Identity)
	if err != nil || got.Backend != "sabnzbd" || got.RemoteID != "SABnzbd_nzo_1" || got.Category != "audio" || sab.calls != 1 {
		t.Fatalf("second submit = %+v, %v, calls %d", got, err, sab.calls)
	}
	stored, err := db.Entry(ctx, entry.Identity)
	if err != nil || stored.DownloadedAt == nil {
		t.Fatalf("entry state = %+v, %v", stored, err)
	}
}
