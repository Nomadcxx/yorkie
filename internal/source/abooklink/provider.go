// Package abooklink reads an authenticated SMF audiobook forum.
package abooklink

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
)

const name = "abooklink"

var boards = map[catalog.Category]string{
	catalog.History: "34", catalog.Lecture: "27", catalog.SciFi: "7",
	catalog.PostApocalyptic: "42", catalog.Political: "33", catalog.Science: "29",
	catalog.Philosophy: "36", catalog.GeneralFiction: "13", catalog.ActionAdventure: "43",
}

type Provider struct {
	http          *httpx.Client
	index         *url.URL
	user          string
	password      string
	finder        NZBFinder
	gate          chan struct{}
	authenticated bool // accessed only while holding gate
}

func New(endpoint, username, password string, finder NZBFinder) (*Provider, error) {
	if username == "" || password == "" {
		return nil, errors.New("abook.link requires a username and password")
	}
	client, err := httpx.New(endpoint, nil)
	if err != nil {
		return nil, err
	}
	index, err := url.Parse(endpoint)
	if err != nil {
		return nil, errors.New("invalid abook.link endpoint")
	}
	if index.Path == "" || index.Path == "/" {
		switch strings.ToLower(index.Hostname()) {
		case "abook.link", "www.abook.link":
			index = index.JoinPath("book")
		}
	}
	if path.Base(index.Path) != "index.php" {
		index = index.JoinPath("index.php")
	}
	return &Provider{http: client, index: index, user: username, password: password, finder: finder, gate: make(chan struct{}, 1)}, nil
}

func (p *Provider) Name() string { return name }

func (p *Provider) Search(ctx context.Context, query string) ([]catalog.Entry, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 512 {
		return nil, errors.New("search must contain 1 to 512 bytes")
	}
	if err := p.acquire(ctx); err != nil {
		return nil, err
	}
	defer p.release()

	return p.search(ctx, query)
}

func (p *Provider) Latest(ctx context.Context, category catalog.Category) ([]catalog.Entry, error) {
	board, ok := boards[category]
	if !ok {
		return nil, errors.New("unsupported abook.link category")
	}
	if err := p.acquire(ctx); err != nil {
		return nil, err
	}
	defer p.release()

	var entries []catalog.Entry
	seen := make(map[string]bool)
	start := 0
	for range 3 {
		u := p.link("board=" + board + "." + strconv.Itoa(start))
		doc, err := p.readPage(ctx, u)
		if err != nil {
			return entries, err
		}
		page, err := p.listing(doc, u, category)
		if err != nil {
			return entries, err
		}
		for _, entry := range page {
			if !seen[entry.SourceID] {
				seen[entry.SourceID] = true
				entries = append(entries, entry)
			}
		}
		next := p.nextBoardPage(doc, u, board, start)
		if next <= start {
			break
		}
		start = next
	}
	return entries, nil
}

func (p *Provider) Details(ctx context.Context, entry catalog.Entry) (catalog.Entry, error) {
	u, err := p.entryURL(entry)
	if err != nil {
		return catalog.Entry{}, err
	}
	if err := p.acquire(ctx); err != nil {
		return catalog.Entry{}, err
	}
	defer p.release()

	doc, err := p.readPage(ctx, u)
	if err != nil {
		return catalog.Entry{}, err
	}
	return p.details(doc, u, entry)
}

func (p *Provider) entryURL(entry catalog.Entry) (*url.URL, error) {
	if entry.Source != name || !validID(entry.SourceID) {
		return nil, errors.New("invalid abook.link topic ID")
	}
	return p.link("topic=" + entry.SourceID + ".0"), nil
}

func (p *Provider) link(query string) *url.URL {
	u := *p.index
	u.RawQuery = query
	return &u
}

func (p *Provider) acquire(ctx context.Context) error {
	select {
	case p.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Provider) release() { <-p.gate }
