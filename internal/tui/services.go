package tui

import (
	"context"
	"errors"
	"image"
	"net/url"
	"os/exec"
	"runtime"

	"github.com/Nomadcxx/yorkie/internal/arrimport"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

// Catalog is the discovery service the TUI shares with the CLI.
type Catalog interface {
	Discover(context.Context, string, []catalog.Category, func(catalog.Discovery)) (catalog.Discovery, error)
	Open(context.Context, catalog.Identity) (catalog.Entry, error)
	Listed(context.Context, catalog.Category) ([]catalog.Entry, error)
	Statuses(context.Context) (map[string]catalog.SourceStatus, error)
}

type Dispatcher interface {
	Submit(context.Context, catalog.Identity) (downloader.Receipt, error)
	Status(context.Context, catalog.Identity) (downloader.Previous, error)
	Resubmit(context.Context, catalog.Identity) (downloader.Receipt, error)
}

type Queue interface {
	Refresh(context.Context) queue.Snapshot
}

type Covers interface {
	Get(context.Context, string) (image.Image, error)
}

// SourceInfo is a configured source as the TUI shows it: the label users
// know, a short tag for the list column, and a colour.
type SourceInfo struct {
	Name   string
	Label  string
	Short  string
	Colour config.Colour
}

// Services are the TUI's collaborators. Nil members disable their features.
type Services struct {
	Catalog    Catalog
	Dispatcher Dispatcher
	Queue      Queue
	Controls   map[string]queue.Controller
	Covers     Covers
	// Sources describes every configured source, in display order.
	Sources []SourceInfo
	// Kitty enables inline covers through Kitty Unicode placeholders.
	Kitty bool
	// Open shows a URL in an external viewer.
	Open func(string) error
	// Probe runs one service's connectivity check and returns its error
	// unchanged, so the settings screen can read the category list an
	// indexer reports. Targets: "abooklink", "nzbking", "easynews", "audiobookbay", "qbittorrent",
	// "sabnzbd", "audiobookshelf", "indexer:<name>".
	Probe func(ctx context.Context, cfg *config.Config, target string) error
	// Save writes an edited config to disk. When the configuration was
	// discovered in a .env file, it goes to the default config.toml
	// location instead: yorkie never rewrites an environment file.
	Save func(*config.Config) error
	// Import reads one *arr service's importable offers. Prowlarr answers
	// with indexers only; Sonarr and Radarr answer with both lists. The
	// errors come from the arrimport client and never carry the key.
	Import func(ctx context.Context, kind, baseURL, apiKey string) ([]arrimport.IndexerOffer, []arrimport.ClientOffer, error)
	// Rebuild re-creates the runtime from an edited config, reusing the
	// open database, and returns services wired with the same seams.
	Rebuild func(ctx context.Context, cfg *config.Config) (Services, error)
}

// opener is the desktop command, with any leading arguments, that shows a
// URL on the given OS.
func opener(goos string) []string {
	switch goos {
	case "darwin":
		return []string{"open"}
	case "windows":
		return []string{"rundll32", "url.dll,FileProtocolHandler"}
	}
	return []string{"xdg-open"}
}

// OpenURL hands an HTTP(S) URL to the desktop's default handler.
func OpenURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("not a web address")
	}
	command := opener(runtime.GOOS)
	if err := exec.Command(command[0], append(command[1:], u.String())...).Run(); err != nil {
		return errors.New(command[0] + " could not open the address")
	}
	return nil
}
