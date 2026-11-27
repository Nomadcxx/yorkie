package tui

import (
	"context"
	"errors"
	"image"
	"net/url"
	"os/exec"
	"runtime"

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
}

// opener names the desktop command that shows a URL on the given OS.
func opener(goos string) string {
	if goos == "darwin" {
		return "open"
	}
	return "xdg-open"
}

// OpenURL hands an HTTP(S) URL to the desktop's default handler.
func OpenURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("not a web address")
	}
	command := opener(runtime.GOOS)
	if err := exec.Command(command, u.String()).Run(); err != nil {
		return errors.New(command + " could not open the address")
	}
	return nil
}
