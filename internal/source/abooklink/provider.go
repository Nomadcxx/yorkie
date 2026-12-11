// Package abooklink reads the abook.link Flarum developer API.
package abooklink

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
)

const name = "abooklink"

var boards = map[catalog.Category]string{
	catalog.History:         "history-34",
	catalog.Lecture:         "the-great-courses-education-27",
	catalog.SciFi:           "science-fiction-7",
	catalog.PostApocalyptic: "steampunk-dystopian-post-apocalyptic-42",
	catalog.Political:       "current-affairs-politics-33",
	catalog.Science:         "nature-science-29",
	catalog.Philosophy:      "philosophy-36",
	catalog.GeneralFiction:  "general-fiction-13",
	catalog.ActionAdventure: "action-adventure-43",
}

var boardCategories = func() map[string]catalog.Category {
	m := make(map[string]catalog.Category, len(boards))
	for cat, slug := range boards {
		m[slug] = cat
	}
	return m
}()

type Provider struct {
	http   *httpx.Client
	origin *url.URL
	apiKey string
	finder NZBFinder
	gate   chan struct{}
}

// New connects to an abook.link host's developer API (/api/abook/v1/). Any path
// on endpoint is ignored so older URLs such as https://abook.link/book/ work.
func New(endpoint, apiKey string, finder NZBFinder) (*Provider, error) {
	if !strings.HasPrefix(apiKey, "abook_") || len(apiKey) <= len("abook_") {
		return nil, errors.New("abook.link API key must start with abook_")
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(endpoint, "#") {
		return nil, errors.New("invalid abook.link endpoint")
	}
	origin := &url.URL{Scheme: u.Scheme, Host: u.Host}
	client, err := httpx.New(origin.String()+"/api/abook/v1/", nil)
	if err != nil {
		return nil, err
	}
	// Stay comfortably below the API's 60 requests per minute limit.
	client.Pace(1100 * time.Millisecond)
	return &Provider{
		http:   client,
		origin: origin,
		apiKey: apiKey,
		finder: finder,
		gate:   make(chan struct{}, 1),
	}, nil
}

func (p *Provider) Name() string { return name }

// Capabilities checks which scopes the configured key holds on abook.link.
func (p *Provider) Capabilities(ctx context.Context) (search, unlock bool, err error) {
	if err := p.acquire(ctx); err != nil {
		return false, false, err
	}
	defer p.release()

	var resp capabilitiesResponse
	if err := p.getJSON(ctx, "capabilities", &resp); err != nil {
		return false, false, err
	}
	return slices.Contains(resp.Scopes, "catalogue:read"), slices.Contains(resp.Scopes, "releases:unlock"), nil
}

func (p *Provider) Search(ctx context.Context, query string) ([]catalog.Entry, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 512 {
		return nil, errors.New("search must contain 1 to 512 bytes")
	}
	if err := p.acquire(ctx); err != nil {
		return nil, err
	}
	defer p.release()

	params := url.Values{
		"limit": {"50"},
		"q":     {trimRunes(query, 120)},
	}
	var resp booksResponse
	if err := p.getJSON(ctx, "books?"+params.Encode(), &resp); err != nil {
		return nil, err
	}
	return p.mapItems(resp.Items, ""), nil
}

func (p *Provider) Latest(ctx context.Context, category catalog.Category) ([]catalog.Entry, error) {
	slug, ok := boards[category]
	if !ok {
		return nil, errors.New("unsupported abook.link category")
	}
	if err := p.acquire(ctx); err != nil {
		return nil, err
	}
	defer p.release()

	var entries []catalog.Entry
	seen := make(map[string]bool)
	seenCursors := make(map[string]bool)
	before := ""
	for range 3 {
		params := url.Values{
			"board": {slug},
			"limit": {"50"},
		}
		if before != "" {
			params.Set("before", before)
		}
		var resp booksResponse
		if err := p.getJSON(ctx, "books?"+params.Encode(), &resp); err != nil {
			return entries, err
		}
		for _, entry := range p.mapItems(resp.Items, category) {
			if !seen[entry.SourceID] {
				seen[entry.SourceID] = true
				entries = append(entries, entry)
			}
		}
		next := strings.TrimSpace(deref(resp.NextBefore))
		if next == "" || next == before || seenCursors[next] {
			break
		}
		seenCursors[next] = true
		before = next
	}
	return entries, nil
}

func (p *Provider) Details(ctx context.Context, entry catalog.Entry) (catalog.Entry, error) {
	if entry.Source != name || !validID(entry.SourceID) {
		return catalog.Entry{}, errors.New("invalid abook.link discussion ID")
	}
	if err := p.acquire(ctx); err != nil {
		return catalog.Entry{}, err
	}
	defer p.release()

	var resp bookResponse
	if err := p.getJSON(ctx, "books/"+entry.SourceID, &resp); err != nil {
		return catalog.Entry{}, err
	}
	item := resp.Item
	if item.ID == "" {
		item.ID = entry.SourceID
	}
	if !validID(item.ID) {
		return catalog.Entry{}, &catalog.PublicError{Text: "abook.link returned an unexpected reply"}
	}
	entry.Kind = catalog.KindNZB
	entry.SourceURL = p.safeSourceURL(item.URL, entry.SourceID)
	if title := catalog.CleanText(item.Subject, 300); title != "" {
		entry.Title = title
	}
	if author := catalog.CleanText(deref(item.Book.Author), 200); author != "" {
		entry.Author = author
	}
	if item.Board != nil {
		if cat, ok := boardCategories[item.Board.Slug]; ok && !slices.Contains(entry.Categories, cat) {
			entry.Categories = append(entry.Categories, cat)
		}
	}
	if t := parseTime(item.CreatedAt); t != nil {
		entry.PublishedAt = t
	}
	var detail apiDetails
	if item.Details != nil {
		detail = *item.Details
	}
	narrator := catalog.CleanText(deref(detail.Narrator), 200)
	if narrator == "" {
		narrator = catalog.CleanText(deref(item.Book.Narrator), 200)
	}
	if narrator != "" {
		entry.Narrator = narrator
	}
	format := catalog.CleanText(strings.ToUpper(deref(detail.Format)), 50)
	if format == "" {
		format = catalog.CleanText(strings.ToUpper(deref(item.Book.Format)), 50)
	}
	if format != "" {
		entry.Format = format
	}
	if detail.SizeBytes != nil && *detail.SizeBytes > 0 {
		entry.SizeBytes = *detail.SizeBytes
	}
	if desc := catalog.CleanText(deref(detail.Description), 8000); desc != "" {
		entry.Description = desc
	}
	entry.CoverURL = safeCoverURL(deref(detail.CoverURL))
	return entry, nil
}

func (p *Provider) mapItems(items []apiItem, fallbackCategory catalog.Category) []catalog.Entry {
	entries := make([]catalog.Entry, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if !validID(item.ID) || seen[item.ID] {
			continue
		}
		title := catalog.CleanText(item.Subject, 300)
		if title == "" {
			continue
		}
		seen[item.ID] = true
		entry := catalog.Entry{
			Identity:    catalog.Identity{Source: name, SourceID: item.ID},
			Kind:        catalog.KindNZB,
			Title:       title,
			Author:      catalog.CleanText(deref(item.Book.Author), 200),
			Narrator:    catalog.CleanText(deref(item.Book.Narrator), 200),
			Format:      catalog.CleanText(strings.ToUpper(deref(item.Book.Format)), 50),
			SourceURL:   p.safeSourceURL(item.URL, item.ID),
			PublishedAt: parseTime(item.CreatedAt),
		}
		var cat catalog.Category
		if item.Board != nil {
			cat = boardCategories[item.Board.Slug]
		}
		if cat == "" {
			cat = fallbackCategory
		}
		if cat != "" {
			entry.Categories = []catalog.Category{cat}
		}
		entries = append(entries, entry)
	}
	return entries
}

func (p *Provider) safeSourceURL(raw, id string) string {
	fallback := p.origin.String() + "/d/" + id
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != p.origin.Scheme || !strings.EqualFold(u.Host, p.origin.Host) || u.User != nil || u.Opaque != "" {
		return fallback
	}
	u.Fragment, u.RawFragment = "", ""
	return u.String()
}

func parseTime(raw *string) *time.Time {
	s := strings.TrimSpace(deref(raw))
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func trimRunes(s string, max int) string {
	var count int
	for i := range s {
		if count == max {
			return strings.TrimSpace(s[:i])
		}
		count++
	}
	return s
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

// Check verifies the configured developer key can both search and unlock.
func (p *Provider) Check(ctx context.Context) error {
	search, unlock, err := p.Capabilities(ctx)
	if err != nil {
		return err
	}
	if !search {
		return &catalog.PublicError{Text: "abook.link key cannot search the catalogue"}
	}
	if !unlock {
		return &catalog.PublicError{Text: `abook.link key can search but cannot unlock; make a "Look up and unlock" key`}
	}
	return nil
}
