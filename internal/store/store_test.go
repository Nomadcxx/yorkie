package store

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
)

func TestEntryAndSubmissionSurviveRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "yorkie.db")
	now := time.Unix(1234, 0).UTC()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	other, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	id := catalog.Identity{Source: "audiobookbay", SourceID: "book"}
	entry := catalog.Entry{Identity: id, Kind: catalog.KindTorrent, Title: "Summary", Categories: []catalog.Category{catalog.History}}
	if err := db.UpsertSummary(ctx, entry, now); err != nil {
		t.Fatal(err)
	}
	first, err := db.Entry(ctx, id)
	if err != nil || !first.IsNew() || !first.FirstSeenAt.Equal(now) {
		t.Fatalf("initial state = %+v, %v", first, err)
	}
	entry.Title = "Full title"
	entry.Narrator = "Narrator"
	entry.Description = "Description"
	openedAt := now.Add(time.Minute)
	if err := db.OpenEntry(ctx, entry, openedAt); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var both sync.WaitGroup
	for _, connection := range []*DB{db, other} {
		both.Go(func() {
			<-start
			results <- connection.Reserve(ctx, id, "qbittorrent", "AUDIOBOOK", "remote-hash", "test-scope", now)
		})
	}
	close(start)
	both.Wait()
	close(results)
	successes := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrAlreadyReserved):
		default:
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful reservations = %d", successes)
	}
	pending, err := db.Submission(ctx, id)
	if err != nil || pending.RemoteID != "" || pending.ExpectedRemoteID != "remote-hash" {
		t.Fatalf("pending submission = %+v, %v", pending, err)
	}

	submittedAt := now.Add(2 * time.Minute)
	if err := other.Acknowledge(ctx, id, "wrong-hash", submittedAt); err == nil {
		t.Fatal("acknowledgement accepted a different remote ID")
	}
	if err := other.Acknowledge(ctx, id, "remote-hash", submittedAt); err != nil {
		t.Fatal(err)
	}
	if err := db.Release(ctx, id); err == nil {
		t.Fatal("an acknowledged reservation was released")
	}
	if err := db.UpsertSummary(ctx, catalog.Entry{Identity: id, Kind: catalog.KindTorrent, Title: "New summary", Categories: []catalog.Category{catalog.Science}}, submittedAt); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.Entry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.IsNew() || !got.FirstSeenAt.Equal(now) || !got.LastSeenAt.Equal(submittedAt) || !got.SeenAt.Equal(openedAt) ||
		got.DownloadedAt == nil || !got.DownloadedAt.Equal(submittedAt) ||
		got.Description != "Description" || got.Narrator != "Narrator" || len(got.Categories) != 2 {
		t.Fatalf("refresh or restart changed durable entry data: %+v", got)
	}
	submission, err := db.Submission(ctx, id)
	if err != nil || submission.RemoteID != "remote-hash" || submission.Category != "AUDIOBOOK" {
		t.Fatalf("persisted submission = %+v, %v", submission, err)
	}
}

func TestQueueSnapshotRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err := db.QueueSnapshot(ctx, "qbittorrent http://q/ AUDIOBOOK"); err == nil {
		t.Fatal("missing snapshot did not report an error")
	}
	at := time.UnixMilli(1700000000123).UTC()
	for _, data := range []string{`[{"id":"a"}]`, `[{"id":"b"}]`} {
		if err := db.SaveQueueSnapshot(ctx, "qbittorrent http://q/ AUDIOBOOK", at, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	got, data, err := db.QueueSnapshot(ctx, "qbittorrent http://q/ AUDIOBOOK")
	if err != nil || !got.Equal(at) || string(data) != `[{"id":"b"}]` {
		t.Fatalf("snapshot = %v %q %v", got, data, err)
	}
}

// M9: a clock stepped backwards must not freeze the saved snapshot.
func TestQueueSnapshotSavesAfterClockStepsBack(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	later, earlier := time.UnixMilli(1700000100000).UTC(), time.UnixMilli(1700000000000).UTC()
	if err := db.SaveQueueSnapshot(ctx, "s", later, []byte(`[{"id":"old"}]`)); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveQueueSnapshot(ctx, "s", earlier, []byte(`[{"id":"new"}]`)); err != nil {
		t.Fatal(err)
	}
	if got, data, _ := db.QueueSnapshot(ctx, "s"); string(data) != `[{"id":"new"}]` || !got.Equal(earlier) {
		t.Fatalf("snapshot = %v %q, want the latest save", got, data)
	}
}
