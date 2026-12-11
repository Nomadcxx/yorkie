package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
)

func TestOpenProtectsHistoryAndSidecars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix file modes; the profile folder's access list protects the files")
	}
	path := filepath.Join(t.TempDir(), "old-data", "yorkie.db")
	if err := os.Mkdir(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Errorf("new database%s should have mode 0600: %v, %v", suffix, info, err)
		}
		if err := os.Chmod(path+suffix, 0644); err != nil {
			t.Fatal(err)
		}
	}
	other, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Errorf("existing database%s should have mode 0600: %v, %v", suffix, info, err)
		}
	}
}

func TestSubmissionLocksShareUntilReleaseNeedsThemAll(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first, err := db.LockSubmissions(false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.LockSubmissions(false)
	if err != nil {
		t.Fatalf("a second submission should share the lock: %v", err)
	}
	if _, err := db.LockSubmissions(true); !errors.Is(err, ErrSubmissionInProgress) {
		t.Fatalf("release during submissions = %v, want ErrSubmissionInProgress", err)
	}
	first.Close()
	if _, err := db.LockSubmissions(true); !errors.Is(err, ErrSubmissionInProgress) {
		t.Fatalf("release with one submission left = %v, want ErrSubmissionInProgress", err)
	}
	second.Close()
	release, err := db.LockSubmissions(true)
	if err != nil {
		t.Fatalf("release after submissions finished: %v", err)
	}
	if _, err := db.LockSubmissions(false); !errors.Is(err, ErrSubmissionInProgress) {
		t.Fatalf("submission during release = %v, want ErrSubmissionInProgress", err)
	}
	release.Close()
}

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

// Moving a source to a new mirror rewrites its saved links and the covers it
// hosted, and leaves other sources and covers hosted elsewhere alone.
func TestMoveOrigin(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Unix(1234, 0).UTC()
	for _, e := range []catalog.Entry{
		{Identity: catalog.Identity{Source: "audiobookbay", SourceID: "hosted"}, SourceURL: "https://old.example/abss/hosted/", CoverURL: "https://old.example/images/hosted.jpg"},
		{Identity: catalog.Identity{Source: "audiobookbay", SourceID: "external"}, SourceURL: "https://old.example/abss/external/", CoverURL: "https://covers.example/external.jpg"},
		{Identity: catalog.Identity{Source: "abooklink", SourceID: "other"}, SourceURL: "https://old.example/topic/other", CoverURL: "https://old.example/other.jpg"},
	} {
		e.Kind, e.Title = catalog.KindTorrent, e.SourceID
		if err := db.UpsertSummary(ctx, e, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.MoveOrigin(ctx, "audiobookbay", "http://10.0.0.5:8080/"); err != nil {
		t.Fatal(err)
	}
	if err := db.MoveOrigin(ctx, "audiobookbay", "http://10.0.0.5:8080/"); err != nil {
		t.Fatalf("second move: %v", err)
	}
	want := map[string][2]string{
		"hosted":   {"http://10.0.0.5:8080/abss/hosted/", "http://10.0.0.5:8080/images/hosted.jpg"},
		"external": {"http://10.0.0.5:8080/abss/external/", "https://covers.example/external.jpg"},
	}
	for id, urls := range want {
		e, err := db.Entry(ctx, catalog.Identity{Source: "audiobookbay", SourceID: id})
		if err != nil || e.SourceURL != urls[0] || e.CoverURL != urls[1] {
			t.Errorf("%s = %q, %q, %v; want %q, %q", id, e.SourceURL, e.CoverURL, err, urls[0], urls[1])
		}
	}
	other, err := db.Entry(ctx, catalog.Identity{Source: "abooklink", SourceID: "other"})
	if err != nil || other.SourceURL != "https://old.example/topic/other" || other.CoverURL != "https://old.example/other.jpg" {
		t.Errorf("another source moved: %+v, %v", other, err)
	}
	if err := db.MoveOrigin(ctx, "audiobookbay", "not a url"); err == nil {
		t.Error("accepted an origin without a scheme and host")
	}
}

func TestMigrationClearsAbooklinkHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "yorkie.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for i, schema := range []string{initialSchema, statusSchema, listingsSchema} {
		if _, err := raw.ExecContext(ctx, schema); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.ExecContext(ctx, "PRAGMA user_version = "+string(rune('1'+i))); err != nil {
			t.Fatal(err)
		}
	}
	for _, src := range []struct {
		name, kind, backend string
	}{
		{"abooklink", "nzb", "sabnzbd"},
		{"audiobookbay", "torrent", "qbittorrent"},
	} {
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO entries (source, source_id, kind, title, categories_json, first_seen_at, last_seen_at) VALUES (?, '1', ?, 'Book', '["history"]', 100, 100)`,
			src.name, src.kind); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO downloads (source, source_id, backend, category, reserved_at, backend_scope) VALUES (?, '1', ?, 'audio', 100, 'scope')`,
			src.name, src.backend); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO listings (category, source, source_id) VALUES ('history', ?, '1')`, src.name); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO source_status (source, checked_at, error) VALUES (?, 100, '')`, src.name); err != nil {
			t.Fatal(err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, table := range []string{"entries", "downloads", "listings", "source_status"} {
		var abook, bay int
		if err := db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE source = 'abooklink'").Scan(&abook); err != nil {
			t.Fatal(err)
		}
		if err := db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE source = 'audiobookbay'").Scan(&bay); err != nil {
			t.Fatal(err)
		}
		if abook != 0 || bay != 1 {
			t.Errorf("%s: abooklink=%d audiobookbay=%d, want 0 and 1", table, abook, bay)
		}
	}
}
