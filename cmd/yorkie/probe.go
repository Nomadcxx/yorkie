package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Nomadcxx/yorkie/internal/arrimport"
	"github.com/Nomadcxx/yorkie/internal/audiobookshelf"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/downloader/qbittorrent"
	"github.com/Nomadcxx/yorkie/internal/downloader/sabnzbd"
	"github.com/Nomadcxx/yorkie/internal/nzbsearch"
	"github.com/Nomadcxx/yorkie/internal/source/abooklink"
	"github.com/Nomadcxx/yorkie/internal/source/audiobookbay"
	"github.com/Nomadcxx/yorkie/internal/source/newznab"
	"github.com/Nomadcxx/yorkie/internal/store"
	"github.com/Nomadcxx/yorkie/internal/tui"
)

// probeTimeout bounds one connectivity check: a service that is configured
// but unreachable should say so in human time, not hold the settings screen.
const probeTimeout = 15 * time.Second

// importTimeout bounds one fetch of a service's offers, which reads two
// endpoints and may meet a cold server on a LAN.
const importTimeout = 20 * time.Second

// probe runs a single service's own health check without building the rest of
// the runtime. Targets are "abooklink", "nzbking", "easynews", "audiobookbay",
// "qbittorrent", "sabnzbd", "audiobookshelf" and "indexer:<name>".
//
// Errors come back unchanged — the settings screen reads
// newznab.MissingCategoryError to offer the categories the indexer lists —
// and every client reports through fixed text, so an error body that echoes
// credentials never reaches the screen.
func probe(ctx context.Context, cfg *config.Config, target string) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	switch {
	case target == "abooklink":
		if strings.TrimSpace(cfg.AbookURL) == "" {
			return fmt.Errorf("Abooklink is not configured")
		}
		if strings.TrimSpace(cfg.AbookAPIKey) == "" {
			return fmt.Errorf("Abooklink needs an API key")
		}
		src, err := abooklink.New(cfg.AbookURL, cfg.AbookAPIKey, nil)
		if err != nil {
			return err
		}
		search, unlock, err := src.Capabilities(ctx)
		if err != nil {
			return errors.New(catalog.SourceFailure(err))
		}
		if !search {
			return errors.New("abook.link key cannot search the catalogue")
		}
		if !unlock {
			return errors.New(`abook.link key can search but cannot unlock; make a "Look up and unlock" key`)
		}
		return nil
	case target == "nzbking":
		if !cfg.NZBKingEnabled() {
			return errors.New("NZBKing is not configured")
		}
		king, err := nzbsearch.NewNZBKing(nzbKingURL, cfg.NZBKingUsername, cfg.NZBKingPassword)
		if err != nil {
			return err
		}
		return king.Check(ctx)
	case target == "easynews":
		if !cfg.EasyNewsEnabled() {
			return errors.New("EasyNews is not configured")
		}
		easy, err := nzbsearch.NewEasyNews(easyNewsURL, cfg.EasyNewsUsername, cfg.EasyNewsPassword)
		if err != nil {
			return err
		}
		return easy.Check(ctx)
	case target == "audiobookbay":
		if strings.TrimSpace(cfg.BayURL) == "" {
			return fmt.Errorf("AudioBookBay is not configured")
		}
		src, err := audiobookbay.New(cfg.BayURL, cfg.BayUsername, cfg.BayPassword)
		if err != nil {
			return err
		}
		_, err = src.Search(ctx, "history")
		return err
	case target == "qbittorrent":
		if strings.TrimSpace(cfg.QBittorrentURL) == "" {
			return fmt.Errorf("qBittorrent is not configured")
		}
		client, err := qbittorrent.New(cfg.QBittorrentURL, cfg.QBittorrentUsername, cfg.QBittorrentPassword, cfg.QBittorrentCategory)
		if err != nil {
			return err
		}
		return client.Check(ctx)
	case target == "sabnzbd":
		if strings.TrimSpace(cfg.SABnzbdURL) == "" {
			return fmt.Errorf("SABnzbd is not configured")
		}
		client, err := sabnzbd.New(cfg.SABnzbdURL, cfg.SABnzbdAPIKey, cfg.SABnzbdUsername, cfg.SABnzbdPassword, cfg.SABnzbdCategory)
		if err != nil {
			return err
		}
		return client.Check(ctx)
	case target == "audiobookshelf":
		if strings.TrimSpace(cfg.AudiobookshelfURL) == "" {
			return fmt.Errorf("Audiobookshelf is not configured")
		}
		client, err := audiobookshelf.New(cfg.AudiobookshelfURL, cfg.AudiobookshelfAPIKey, cfg.AudiobookshelfLibraryID)
		if err != nil {
			return err
		}
		return client.Check(ctx)
	case strings.HasPrefix(target, "indexer:"):
		name := strings.TrimPrefix(target, "indexer:")
		for _, ix := range cfg.Indexers {
			if ix.Name != name {
				continue
			}
			if strings.TrimSpace(ix.URL) == "" {
				return fmt.Errorf("%s is not configured", indexerLabel(ix))
			}
			provider, err := newznab.New(ix.Name, ix.URL, ix.APIKey, ix.Categories)
			if err != nil {
				return err
			}
			return provider.Check(ctx)
		}
		return fmt.Errorf("unknown service %q", target)
	default:
		return fmt.Errorf("unknown service %q", target)
	}
}

// indexerLabel is how the settings screen names an indexer.
func indexerLabel(ix config.Indexer) string {
	if ix.Label != "" {
		return ix.Label
	}
	return ix.Name
}

// saveSettings builds the save seam for the settings screen. fromEnv says the
// running configuration was discovered in a .env file, so the draft goes to
// the default config.toml location: Yorkie renders TOML and must never
// rewrite the environment file it read. The draft is copied first because
// config.Save normalises in place, and the screen keeps showing the values
// the user actually edited.
func saveSettings(fromEnv bool) func(*config.Config) error {
	return func(draft *config.Config) error {
		out := copyConfig(draft)
		if fromEnv {
			p, err := config.DefaultPath()
			if err != nil {
				return err
			}
			out.Path = p
		}
		return config.Save(out)
	}
}

// copyConfig duplicates every part of a config that Save may fill in, so
// normalising the copy leaves the caller's draft untouched.
func copyConfig(c *config.Config) *config.Config {
	out := *c
	out.Indexers = make([]config.Indexer, len(c.Indexers))
	for i, ix := range c.Indexers {
		ix.Categories = slices.Clone(ix.Categories)
		out.Indexers[i] = ix
	}
	out.Theme.Sources = maps.Clone(c.Theme.Sources)
	out.EnvOverrides = maps.Clone(c.EnvOverrides)
	return &out
}

// rebuildOn wires the rebuild seam on an open database: after the settings
// screen saves a config, the runtime is rebuilt from it on the same store.DB,
// so no second connection opens and no state is lost. The returned services
// carry the same rebuild, so successive saves keep working.
func rebuildOn(db *store.DB, base tui.Services) func(context.Context, *config.Config) (tui.Services, error) {
	var rebuild func(context.Context, *config.Config) (tui.Services, error)
	rebuild = func(ctx context.Context, cfg *config.Config) (tui.Services, error) {
		svc, err := build(ctx, cfg, db)
		if err != nil {
			return tui.Services{}, err
		}
		out := base
		out.Catalog = svc.Catalog
		out.Dispatcher = svc.Dispatcher
		out.Queue = svc.Queue
		out.Controls = svc.Controls
		out.Sources = sourceInfos(cfg)
		out.Rebuild = rebuild
		return out, nil
	}
	return rebuild
}

// importServices reads one *arr service's importable offers for the settings
// screen. Prowlarr answers with indexers only; Sonarr and Radarr answer with
// both lists. The errors come from the arrimport client and never carry the
// API key.
func importServices(ctx context.Context, kind, baseURL, apiKey string) ([]arrimport.IndexerOffer, []arrimport.ClientOffer, error) {
	ctx, cancel := context.WithTimeout(ctx, importTimeout)
	defer cancel()
	client, err := arrimport.New(arrimport.Kind(kind), baseURL, apiKey)
	if err != nil {
		return nil, nil, err
	}
	indexers, err := client.Indexers(ctx)
	if err != nil {
		return nil, nil, err
	}
	if arrimport.Kind(kind) == arrimport.Prowlarr {
		return indexers, nil, nil
	}
	clients, err := client.DownloadClients(ctx)
	if err != nil {
		return nil, nil, err
	}
	return indexers, clients, nil
}
