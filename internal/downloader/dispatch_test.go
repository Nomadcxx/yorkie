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
