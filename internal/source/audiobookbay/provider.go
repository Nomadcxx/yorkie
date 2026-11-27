// Package audiobookbay reads AudioBookBay listings and fetches torrents with
// an optional member login.
package audiobookbay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/PuerkitoBio/goquery"
)

const (
	name      = "audiobookbay"
	pageLimit = 2 << 20
	pages     = 3
	// requestGap spaces requests: AudioBookBay drops an address that reads
	// pages back to back, as a browse of every category used to.
	requestGap = 2 * time.Second
)

var errSignIn = errors.New("AudioBookBay did not accept the configured login")

type Provider struct {
	http           *httpx.Client
	base           *url.URL
	user, password string
	gate           chan struct{} // one request sequence at a time
}

func New(endpoint, username, password string) (*Provider, error) {
	client, err := httpx.New(endpoint, nil)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(endpoint)
	if err != nil {
		return nil, errors.New("invalid AudioBookBay endpoint")
	}
	base.Path, base.RawQuery = "/", ""
	client.Pace(requestGap)
	return &Provider{http: client, base: base, user: username, password: password, gate: make(chan struct{}, 1)}, nil
}

func (p *Provider) Name() string { return name }

// Pace changes the minimum gap between requests, which New sets to two seconds.
func (p *Provider) Pace(gap time.Duration) { p.http.Pace(gap) }

func (p *Provider) Search(ctx context.Context, query string) ([]catalog.Entry, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 200 {
		return nil, errors.New("search must contain 1 to 200 bytes")
	}
	return p.pages(ctx, func(page int) string {
		values := url.Values{"s": {query}}
		if page == 1 {
			return "/?" + values.Encode()
		}
		return fmt.Sprintf("/page/%d/?%s", page, values.Encode())
	}, "")
}

// types are the AudioBookBay type slugs each category reads.
var types = map[catalog.Category][]string{
	catalog.History: {"history"}, catalog.Lecture: {"lecture"}, catalog.SciFi: {"sci-fi"},
	catalog.PostApocalyptic: {"postapocalyptic"}, catalog.Political: {"political"}, catalog.Science: {"science"},
	catalog.Philosophy: {"philosophy"}, catalog.GeneralFiction: {"general-fiction"},
	catalog.ActionAdventure: {"action", "adventure"},
}

// Latest reads each of the category's types and merges them, keeping the
// first copy of an entry listed under several.
func (p *Provider) Latest(ctx context.Context, category catalog.Category) ([]catalog.Entry, error) {
	slugs, ok := types[category]
	if !ok {
		return nil, errors.New("unsupported AudioBookBay category")
	}
	var entries []catalog.Entry
	seen := make(map[string]bool)
	for _, slug := range slugs {
		found, err := p.pages(ctx, func(page int) string {
			if page == 1 {
				return "/audio-books/type/" + slug + "/"
			}
			return fmt.Sprintf("/audio-books/type/%s/page/%d/", slug, page)
		}, category)
		for _, entry := range found {
			if !seen[entry.SourceID] {
				seen[entry.SourceID] = true
				entries = append(entries, entry)
			}
		}
		if err != nil {
			return entries, err
		}
	}
	return entries, nil
}

// pages reads a bounded number of listing pages, stopping at the last one.
func (p *Provider) pages(ctx context.Context, reference func(int) string, category catalog.Category) ([]catalog.Entry, error) {
	if err := p.acquire(ctx); err != nil {
		return nil, err
	}
	defer p.release()
	var entries []catalog.Entry
	seen := make(map[string]bool)
	for page := 1; page <= pages; page++ {
		u, err := p.base.Parse(reference(page))
		if err != nil {
			return entries, errors.New("invalid AudioBookBay listing URL")
		}
		doc, err := p.page(ctx, u)
		if err != nil {
			if page > 1 && errors.Is(err, httpx.ErrNotFound) {
				break
			}
			return entries, err
		}
		found, err := p.listing(doc, u, category)
		if err != nil {
			return entries, err
		}
		for _, entry := range found {
			if !seen[entry.SourceID] {
				seen[entry.SourceID] = true
				entries = append(entries, entry)
			}
		}
		next := fmt.Sprintf("/page/%d/", page+1)
		if doc.Find(`.wp-pagenavi a[href*="`+next+`"]`).Length() == 0 {
			break
		}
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
	doc, err := p.page(ctx, u)
	if err != nil {
		return catalog.Entry{}, err
	}
	return p.details(doc, u, entry)
}

// Artifact re-reads the detail page, fetches its torrent, and checks it against
// the listed infohash. Fetching a torrent changes no account state.
func (p *Provider) Artifact(ctx context.Context, entry catalog.Entry) (artifact.Artifact, error) {
	u, err := p.entryURL(entry)
	if err != nil {
		return artifact.Artifact{}, err
	}
	if err := p.acquire(ctx); err != nil {
		return artifact.Artifact{}, err
	}
	defer p.release()
	doc, err := p.page(ctx, u)
	if err != nil {
		return artifact.Artifact{}, err
	}
	link, expected, err := p.torrentLink(doc, u)
	if err != nil {
		return artifact.Artifact{}, err
	}
	data, err := p.read(ctx, link, artifact.TorrentLimit)
	if err == nil && !looksLikeTorrent(data) {
		// Anonymous visitors get an HTML page that redirects to the login form.
		if p.user == "" {
			return artifact.Artifact{}, errors.New("AudioBookBay requires a login to download torrents")
		}
		if err := p.login(ctx); err != nil {
			return artifact.Artifact{}, err
		}
		data, err = p.read(ctx, link, artifact.TorrentLimit)
		if err == nil && !looksLikeTorrent(data) {
			return artifact.Artifact{}, errSignIn
		}
	}
	if err != nil {
		return artifact.Artifact{}, err
	}
	hash, err := artifact.ValidateTorrent(data, artifact.TorrentLimit)
	if err != nil {
		return artifact.Artifact{}, err
	}
	if expected != "" && hash != expected {
		return artifact.Artifact{}, errors.New("AudioBookBay torrent does not match the listed infohash")
	}
	return artifact.Artifact{Kind: catalog.KindTorrent, Filename: entry.SourceID + ".torrent", Bytes: data, InfoHash: hash}, nil
}

func looksLikeTorrent(data []byte) bool { return bytes.HasPrefix(data, []byte("d")) }

// login posts the member form. The site answers success with a redirect,
// which Send refuses after the jar has stored the session cookie.
func (p *Provider) login(ctx context.Context) error {
	form := url.Values{"username": {p.user}, "password": {p.password}}
	req, err := p.http.Request(ctx, http.MethodPost, "/member/login.php", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err := p.http.Send(req, pageLimit); err != nil && !errors.Is(err, httpx.ErrRedirect) {
		return err
	}
	return nil
}

func (p *Provider) entryURL(entry catalog.Entry) (*url.URL, error) {
	if entry.Source != name {
		return nil, errors.New("invalid AudioBookBay entry")
	}
	u, err := url.Parse(p.detailURL(entry.SourceID))
	if err != nil || p.sourceID(u) != entry.SourceID {
		return nil, errors.New("invalid AudioBookBay entry")
	}
	return u, nil
}

func (p *Provider) detailURL(id string) string {
	return p.base.Scheme + "://" + p.base.Host + "/abss/" + id + "/"
}

func (p *Provider) page(ctx context.Context, u *url.URL) (*goquery.Document, error) {
	body, err := p.read(ctx, u, pageLimit)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("AudioBookBay returned malformed HTML")
	}
	return doc, nil
}

func (p *Provider) read(ctx context.Context, u *url.URL, limit int64) ([]byte, error) {
	req, err := p.http.Request(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	return p.http.Read(req, limit)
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
