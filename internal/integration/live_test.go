package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/audiobookshelf"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/cover"
	"github.com/Nomadcxx/yorkie/internal/downloader/qbittorrent"
	"github.com/Nomadcxx/yorkie/internal/downloader/sabnzbd"
	"github.com/Nomadcxx/yorkie/internal/nzbsearch"
	"github.com/Nomadcxx/yorkie/internal/source/abooklink"
	"github.com/Nomadcxx/yorkie/internal/source/audiobookbay"
	"github.com/Nomadcxx/yorkie/internal/store"
)

// TestLiveReadOnly browses both real sources and checks the configured
// services without thanking, downloading or changing any queue. It runs only
// with YORKIE_LIVE=1 and reads YORKIE_ENV_FILE (default: the project .env).
func TestLiveReadOnly(t *testing.T) {
	if os.Getenv("YORKIE_LIVE") != "1" {
		t.Skip("set YORKIE_LIVE=1 to run read-only checks against the real services")
	}
	path := os.Getenv("YORKIE_ENV_FILE")
	if path == "" {
		path = filepath.Join("..", "..", ".env")
	}
	cfg, err := config.LoadEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var sources []catalog.Source
	if cfg.BayURL != "" {
		bay, err := audiobookbay.New(cfg.BayURL, cfg.BayUsername, cfg.BayPassword)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, bay)
	}
	if cfg.AbookEnabled() {
		var king *nzbsearch.NZBKing
		if cfg.NZBKingEnabled() {
			if king, err = nzbsearch.NewNZBKing(nzbsearch.NZBKingURL, cfg.NZBKingUsername, cfg.NZBKingPassword); err != nil {
				t.Fatal(err)
			}
			if err := king.Check(ctx); err != nil {
				t.Errorf("nzbking: %v", err)
			}
		}
		var easy *nzbsearch.EasyNews
		if cfg.EasyNewsEnabled() {
			if easy, err = nzbsearch.NewEasyNews(nzbsearch.EasyNewsURL, cfg.EasyNewsUsername, cfg.EasyNewsPassword); err != nil {
				t.Fatal(err)
			}
			if err := easy.Check(ctx); err != nil {
				t.Errorf("easynews: %v", err)
			}
		}
		finder, err := nzbsearch.New(nzbsearch.NZBIndexURL, nzbsearch.BinsearchURL, king, easy)
		if err != nil {
			t.Fatal(err)
		}
		abook, err := abooklink.New(cfg.AbookURL, cfg.AbookAPIKey, finder)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, abook)
	}
	if len(sources) == 0 {
		t.Fatal("no sources configured")
	}
	svc := catalog.NewService(db, sources...)
	covers := cover.NewCache(t.TempDir())

	for _, category := range catalog.Categories {
		result, err := svc.Discover(ctx, "", []catalog.Category{category}, nil)
		if err != nil {
			t.Errorf("%s: %v", category, err)
			continue
		}
		perSource := map[string]int{}
		for _, e := range result.Entries {
			perSource[e.Source]++
		}
		for _, source := range sources {
			if status := result.Sources[source.Name()]; status.Error != "" || perSource[source.Name()] == 0 {
				t.Errorf("%s %s: %d entries, error %q", source.Name(), category, perSource[source.Name()], status.Error)
			} else {
				t.Logf("%s %s: %d entries", source.Name(), category, perSource[source.Name()])
			}
		}
		if category != catalog.History {
			continue
		}
		opened := map[string]bool{}
		for _, e := range result.Entries {
			if opened[e.Source] {
				continue
			}
			opened[e.Source] = true
			detail, err := svc.Open(ctx, e.Identity)
			if err != nil || detail.Description == "" {
				t.Errorf("details %s: description=%t err=%v", e.Key(), detail.Description != "", err)
				continue
			}
			if detail.CoverURL == "" {
				t.Logf("details %s: no cover", e.Key())
			} else if img, err := covers.Get(ctx, detail.CoverURL); err != nil {
				// Some hosts serve WebP or AVIF; the TUI falls back to the URL.
				t.Logf("cover %s: %v (URL fallback)", e.Key(), err)
			} else {
				t.Logf("cover %s: %v", e.Key(), img.Bounds().Size())
			}
		}
	}

	// Backend checks are reported, not required: a blocked downloader is a
	// configuration issue for the user, not a Yorkie failure.
	checks := map[string]func(context.Context) error{}
	if cfg.QBittorrentURL != "" {
		if c, err := qbittorrent.New(cfg.QBittorrentURL, cfg.QBittorrentUsername, cfg.QBittorrentPassword, cfg.QBittorrentCategory); err == nil {
			checks["qbittorrent"] = c.Check
		}
	}
	if cfg.SABnzbdURL != "" {
		if c, err := sabnzbd.New(cfg.SABnzbdURL, cfg.SABnzbdAPIKey, cfg.SABnzbdUsername, cfg.SABnzbdPassword, cfg.SABnzbdCategory); err == nil {
			checks["sabnzbd"] = c.Check
		}
	}
	if cfg.AudiobookshelfURL != "" {
		if c, err := audiobookshelf.New(cfg.AudiobookshelfURL, cfg.AudiobookshelfAPIKey, cfg.AudiobookshelfLibraryID); err == nil {
			checks["audiobookshelf"] = c.Check
		}
	}
	for name, check := range checks {
		if err := check(ctx); err != nil {
			t.Logf("%s: BLOCKED: %v", name, err)
		} else {
			t.Logf("%s: ok", name)
		}
	}
}
