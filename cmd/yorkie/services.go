package main

import (
	"context"
	"errors"
	"fmt"

	terminal "github.com/charmbracelet/x/ansi"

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
	"github.com/Nomadcxx/yorkie/internal/tui"
)

// source is what every provider offers: discovery plus artifact resolution.
type source interface {
	catalog.Source
	downloader.Resolver
}

// indexerChecker is what a Newznab provider offers on top: a health check
// that reads its category list instead of searching.
type indexerChecker interface {
	Check(context.Context) error
}

// sourceShort is the built-in list tag for a known indexer.
var sourceShort = map[string]string{"althub": "altHUB", "nzbgeek": "geek", "dognzb": "dog"}

// colourRotation cycles the colours given to indexers that have none.
var colourRotation = []config.Colour{"185", "211", "149", "117", "209", "150", "183", "223"}

// sourceInfos describes every configured source for the TUI. Built-in
// sources take their theme.sources colour or a built-in default; indexers
// take their own colour, then theme.sources, then palette colours no other
// source uses.
func sourceInfos(cfg *config.Config) []tui.SourceInfo {
	used := map[[3]uint8]bool{}
	mark := func(c config.Colour) {
		if rgb, err := c.RGB(); err == nil {
			used[rgb] = true
		}
	}
	theme := func(name string, fallback config.Colour) config.Colour {
		if c, ok := cfg.Theme.Sources[name]; ok && c != "" {
			return c
		}
		return fallback
	}
	var infos []tui.SourceInfo
	if cfg.BayURL != "" {
		c := theme("audiobookbay", "215")
		infos = append(infos, tui.SourceInfo{Name: "audiobookbay", Label: "AudioBookBay", Short: "ABB", Colour: c})
		mark(c)
	}
	if cfg.AbookEnabled() {
		c := theme("abooklink", "111")
		infos = append(infos, tui.SourceInfo{Name: "abooklink", Label: "abook.link", Short: "abook", Colour: c})
		mark(c)
	}
	for _, ix := range cfg.Indexers {
		if ix.URL == "" {
			continue
		}
		if ix.Colour != "" {
			mark(ix.Colour)
			continue
		}
		mark(theme(ix.Name, ""))
	}
	for i, ix := range cfg.Indexers {
		if ix.URL == "" {
			continue
		}
		src := tui.SourceInfo{Name: ix.Name, Label: ix.Label, Short: sourceShort[ix.Name]}
		if src.Short == "" && src.Label != "" {
			src.Short = terminal.Truncate(src.Label, 6, "")
		}
		if ix.Colour != "" {
			src.Colour = ix.Colour
		} else if c, ok := cfg.Theme.Sources[ix.Name]; ok && c != "" {
			src.Colour = c
		} else {
			src.Colour = pickColour(used, i)
			mark(src.Colour)
		}
		infos = append(infos, src)
	}
	return infos
}

// pickColour takes the colour at the indexer's position in the palette,
// moving on while that colour belongs to another source.
func pickColour(used map[[3]uint8]bool, n int) config.Colour {
	for step := range colourRotation {
		c := colourRotation[(n+step)%len(colourRotation)]
		rgb, err := c.RGB()
		if err != nil || !used[rgb] {
			return c
		}
	}
	return colourRotation[n%len(colourRotation)]
}

// These are variables so tests never reach the real services.
var (
	nzbKingURL  = nzbsearch.NZBKingURL
	easyNewsURL = nzbsearch.EasyNewsURL
)

// services opens the database and builds the shared services for the TUI and
// CLI. The caller closes DB.
func services(ctx context.Context, cfg *config.Config) (cli.Services, error) {
	db, err := store.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return cli.Services{}, err
	}
	svc, err := build(ctx, cfg, db)
	if err != nil {
		db.Close()
		return cli.Services{}, err
	}
	return svc, nil
}

// build wires the runtime against an already-open database, so the settings
// screen can rebuild everything after a save without opening a second
// connection to the same file. The database stays owned by the caller.
func build(ctx context.Context, cfg *config.Config, db *store.DB) (cli.Services, error) {
	svc := cli.Services{Config: cfg.Redacted(), DB: db, Controls: map[string]queue.Controller{}}

	var sources []source
	if cfg.BayURL != "" {
		bay, err := audiobookbay.New(cfg.BayURL, cfg.BayUsername, cfg.BayPassword)
		if err != nil {
			return svc, err
		}
		// Mirrors come and go; links saved from the last one must follow.
		if err := db.MoveOrigin(ctx, "audiobookbay", cfg.BayURL); err != nil {
			return svc, fmt.Errorf("move AudioBookBay links to %s: %w", cfg.BayURL, err)
		}
		sources = append(sources, bay)
	}
	if cfg.AbookEnabled() {
		var king *nzbsearch.NZBKing
		if cfg.NZBKingEnabled() {
			var err error
			if king, err = nzbsearch.NewNZBKing(nzbKingURL, cfg.NZBKingUsername, cfg.NZBKingPassword); err != nil {
				return svc, err
			}
			svc.Checks = append(svc.Checks, cli.Check{Name: "nzbking", Run: king.Check})
		}
		var easy *nzbsearch.EasyNews
		if cfg.EasyNewsEnabled() {
			var err error
			if easy, err = nzbsearch.NewEasyNews(easyNewsURL, cfg.EasyNewsUsername, cfg.EasyNewsPassword); err != nil {
				return svc, err
			}
			svc.Checks = append(svc.Checks, cli.Check{Name: "easynews", Run: easy.Check})
		}
		finder, err := nzbsearch.New(nzbsearch.NZBIndexURL, nzbsearch.BinsearchURL, king, easy)
		if err != nil {
			return svc, err
		}
		abook, err := abooklink.New(cfg.AbookURL, cfg.AbookAPIKey, finder)
		if err != nil {
			return svc, err
		}
		sources = append(sources, abook)
	}
	indexerKeys := make(map[string]string, len(cfg.Indexers))
	for _, ix := range cfg.Indexers {
		if ix.URL == "" {
			continue
		}
		provider, err := newznab.New(ix.Name, ix.URL, ix.APIKey, ix.Categories)
		if err != nil {
			return svc, err
		}
		sources = append(sources, provider)
		indexerKeys[ix.Name] = ix.APIKey
	}
	if err := db.CleanIndexerLinks(ctx, indexerKeys); err != nil {
		return svc, errors.New("could not clean saved indexer links")
	}
	discovery := make([]catalog.Source, len(sources))
	resolvers := make([]downloader.Resolver, len(sources))
	for i, s := range sources {
		discovery[i], resolvers[i] = s, s
		check := func(ctx context.Context) error {
			_, err := s.Search(ctx, "history")
			return err
		}
		if checker, ok := s.(indexerChecker); ok {
			check = checker.Check
		}
		svc.Checks = append(svc.Checks, cli.Check{Name: s.Name(), Run: check})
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
