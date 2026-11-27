package main

import (
	"context"

	"github.com/Nomadcxx/yorkie/internal/audiobookshelf"
	"github.com/Nomadcxx/yorkie/internal/bookinfo"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/cli"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/downloader/qbittorrent"
	"github.com/Nomadcxx/yorkie/internal/downloader/sabnzbd"
	"github.com/Nomadcxx/yorkie/internal/nzbsearch"
	"github.com/Nomadcxx/yorkie/internal/queue"
	"github.com/Nomadcxx/yorkie/internal/source/abooklink"
	"github.com/Nomadcxx/yorkie/internal/source/audiobookbay"
	"github.com/Nomadcxx/yorkie/internal/source/newznab"
	"github.com/Nomadcxx/yorkie/internal/store"
)

// source is what every provider offers: discovery plus artifact resolution.
type source interface {
	catalog.Source
	downloader.Resolver
}

// services builds the shared services for the TUI and CLI. The caller closes DB.
func services(ctx context.Context, cfg *config.Config) (cli.Services, error) {
	svc := cli.Services{Config: cfg.Redacted(), Controls: map[string]queue.Controller{}}
	db, err := store.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return svc, err
	}
	svc.DB = db

	var sources []source
	if cfg.BayURL != "" {
		bay, err := audiobookbay.New(cfg.BayURL, cfg.BayUsername, cfg.BayPassword)
		if err != nil {
			return svc, err
		}
		sources = append(sources, bay)
	}
	if cfg.AbookURL != "" {
		finder, err := nzbsearch.New(nzbsearch.NZBKingURL, nzbsearch.NZBIndexURL)
		if err != nil {
			return svc, err
		}
		abook, err := abooklink.New(cfg.AbookURL, cfg.AbookUsername, cfg.AbookPassword, finder)
		if err != nil {
			return svc, err
		}
		sources = append(sources, abook)
	}
	for _, indexer := range []struct{ name, url, key string }{
		{"althub", cfg.AltHUBURL, cfg.AltHUBAPIKey}, {"nzbgeek", cfg.NZBgeekURL, cfg.NZBgeekAPIKey}, {"dognzb", cfg.DOGnzbURL, cfg.DOGnzbAPIKey},
	} {
		if indexer.url == "" {
			continue
		}
		provider, err := newznab.New(indexer.name, indexer.url, indexer.key)
		if err != nil {
			return svc, err
		}
		sources = append(sources, provider)
	}
	discovery := make([]catalog.Source, len(sources))
	resolvers := make([]downloader.Resolver, len(sources))
	for i, s := range sources {
		discovery[i], resolvers[i] = s, s
		svc.Checks = append(svc.Checks, cli.Check{Name: s.Name(), Run: func(ctx context.Context) error {
			_, err := s.Search(ctx, "history")
			return err
		}})
	}
	svc.Catalog = catalog.NewService(db, discovery...)
	lookup, err := bookinfo.New(bookinfo.AudibleURL, bookinfo.GoogleBooksURL, bookinfo.OpenLibraryURL)
	if err != nil {
		return svc, err
	}
	svc.Catalog.UseEnricher(lookup)

	var abs *audiobookshelf.Client
	if cfg.AudiobookshelfURL != "" {
		if abs, err = audiobookshelf.New(cfg.AudiobookshelfURL, cfg.AudiobookshelfAPIKey, cfg.AudiobookshelfLibraryID); err != nil {
			return svc, err
		}
		svc.Checks = append(svc.Checks, cli.Check{Name: "audiobookshelf", Run: abs.Check})
	}
	var torrent, nzb downloader.Target
	var backends []queue.Backend
	if cfg.QBittorrentURL != "" {
		client, err := qbittorrent.New(cfg.QBittorrentURL, cfg.QBittorrentUsername, cfg.QBittorrentPassword, cfg.QBittorrentCategory)
		if err != nil {
			return svc, err
		}
		torrent = downloader.Target{Name: "qbittorrent", Category: cfg.QBittorrentCategory, Scope: cfg.QBittorrentURL, Client: client}
		backends = append(backends, queue.Backend{Name: "qbittorrent", Scope: cfg.QBittorrentURL + " " + cfg.QBittorrentCategory, PathRoot: cfg.QBittorrentPathRoot, Reader: client})
		svc.Controls["qbittorrent"] = client
		svc.Checks = append(svc.Checks, cli.Check{Name: "qbittorrent", Run: client.Check})
	}
	if cfg.SABnzbdURL != "" {
		client, err := sabnzbd.New(cfg.SABnzbdURL, cfg.SABnzbdAPIKey, cfg.SABnzbdUsername, cfg.SABnzbdPassword, cfg.SABnzbdCategory)
		if err != nil {
			return svc, err
		}
		nzb = downloader.Target{Name: "sabnzbd", Category: cfg.SABnzbdCategory, Scope: cfg.SABnzbdURL, Client: client}
		backends = append(backends, queue.Backend{Name: "sabnzbd", Scope: cfg.SABnzbdURL + " " + cfg.SABnzbdCategory, PathRoot: cfg.SABnzbdPathRoot, Reader: client})
		svc.Controls["sabnzbd"] = client
		svc.Checks = append(svc.Checks, cli.Check{Name: "sabnzbd", Run: client.Check})
	}
	svc.Dispatcher = downloader.NewDispatcher(db, torrent, nzb, resolvers...)
	svc.Queue = queue.New(abs, cfg.AudiobookshelfPathRoot, backends...)
	svc.Queue.UseStore(db)
	return svc, nil
}
