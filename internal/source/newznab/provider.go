// Package newznab searches a Usenet indexer's audiobook category through the
// Newznab API. Indexers have no Yorkie categories, so they join searches only.
package newznab

import (
	"context"
	"encoding/xml"
	"errors"
	"html"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
)

const (
	// audiobooks is the Newznab category for audiobooks.
	audiobooks = 3030
	feedLimit  = 4 << 20
	// An NZB may be far larger than a feed, so only its download gets longer.
	feedTimeout     = 15 * time.Second
	downloadTimeout = 60 * time.Second
)

var (
	validGUID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	formats   = regexp.MustCompile(`(?i)\b(m4b|mp3|flac|m4a|aac|opus)\b`)
)

type Provider struct {
	name       string
	http       *httpx.Client
	key        string
	categories []int
}

// New reads the indexer whose API lives at endpoint + "/api". It searches the
// given categories, or just audiobooks when none are configured.
func New(name, endpoint, apiKey string, categories []int) (*Provider, error) {
	if apiKey == "" {
		return nil, errors.New(name + " requires an API key")
	}
	client, err := httpx.New(endpoint, nil)
	if err != nil {
		return nil, err
	}
	client.SetTimeout(downloadTimeout)
	if len(categories) == 0 {
		categories = []int{audiobooks}
	}
	return &Provider{name: name, http: client, key: apiKey, categories: categories}, nil
}

func (p *Provider) Name() string { return p.name }

type feed struct {
	XMLName xml.Name
	// Code is set when the root is a Newznab <error>.
	Code  int    `xml:"code,attr"`
	Items []item `xml:"channel>item"`
}

type item struct {
	Title     string `xml:"title"`
	GUID      string `xml:"guid"`
	Comments  string `xml:"comments"`
	PubDate   string `xml:"pubDate"`
	Enclosure struct {
		Length int64 `xml:"length,attr"`
	} `xml:"enclosure"`
	Attrs []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	} `xml:"http://www.newznab.com/DTD/2010/feeds/attributes/ attr"`
}

func (it item) attr(name string) string {
	for _, a := range it.Attrs {
		if a.Name == name {
			return a.Value
		}
	}
	return ""
}

func (p *Provider) Search(ctx context.Context, text string) ([]catalog.Entry, error) {
	body, err := p.get(ctx, url.Values{"t": {"search"}, "cat": {categoryList(p.categories)}, "q": {text}, "limit": {"100"}}, feedLimit)
	if err != nil {
		return nil, err
	}
	var f feed
	if err := xml.Unmarshal(body, &f); err != nil {
		return nil, errors.New("indexer returned malformed XML")
	}
	if err := failure(f); err != nil {
		return nil, err
	}
	var entries []catalog.Entry
	for _, it := range f.Items {
		if e, ok := p.entry(it); ok {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func (p *Provider) entry(it item) (catalog.Entry, bool) {
	guid := it.attr("guid")
	if guid == "" {
		guid = guidFrom(it.GUID)
	}
	title := catalog.CleanText(readable(it.Title), 300)
	if !validGUID.MatchString(guid) || title == "" {
		return catalog.Entry{}, false
	}
	e := catalog.Entry{
		Identity: catalog.Identity{Source: p.name, SourceID: guid}, Kind: catalog.KindNZB,
		Title: title, SourceURL: p.detailsURL(it), SizeBytes: it.Enclosure.Length,
	}
	if size, err := strconv.ParseInt(it.attr("size"), 10, 64); err == nil && size > 0 {
		e.SizeBytes = size
	}
	if m := formats.FindString(title); m != "" {
		e.Format = strings.ToUpper(m)
	}
	for _, layout := range []string{time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, strings.TrimSpace(it.PubDate)); err == nil {
			t = t.UTC()
			e.PublishedAt = &t
			break
		}
	}
	return e, true
}

// readable decodes an entity some indexers escape twice and, for a release
// name with no spaces, reads dots and underscores as spaces, keeping a dot
// between digits.
func readable(title string) string {
	title = strings.TrimSpace(html.UnescapeString(title))
	if strings.Contains(title, " ") {
		return title
	}
	r := []rune(title)
	for i, c := range r {
		digits := i > 0 && i < len(r)-1 && unicode.IsDigit(r[i-1]) && unicode.IsDigit(r[i+1])
		if c == '_' || (c == '.' && !digits) {
			r[i] = ' '
		}
	}
	return strings.Join(strings.Fields(string(r)), " ")
}

// guidFrom takes the GUID from a details link: its guid parameter or last path
// segment.
func guidFrom(link string) string {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return ""
	}
	if guid := u.Query().Get("guid"); guid != "" {
		return guid
	}
	return path.Base(u.Path)
}

// detailsURL is the item's web page, never a link that carries the API key.
func (p *Provider) detailsURL(it item) string {
	for _, raw := range []string{it.Comments, it.GUID} {
		if link := catalog.IndexerDetailsLink(raw, p.key); link != "" {
			return link
		}
	}
	return ""
}

func (p *Provider) Latest(context.Context, catalog.Category) ([]catalog.Entry, error) {
	return nil, catalog.ErrNoCategories
}

// Details has nothing to add: the indexer's details are its search fields.
// The catalog's metadata lookup fills in the rest.
func (p *Provider) Details(_ context.Context, entry catalog.Entry) (catalog.Entry, error) {
	return entry, nil
}

// MissingCategoryError says the indexer does not list a configured category.
// Found holds every category it does list.
type MissingCategoryError struct {
	Found map[int]string
}

func (e *MissingCategoryError) Error() string { return "not an audiobook indexer" }

// Categories lets the settings screen offer what the indexer lists.
func (e *MissingCategoryError) Categories() map[int]string { return e.Found }

type capsDoc struct {
	Categories []struct {
		ID      int    `xml:"id,attr"`
		Name    string `xml:"name,attr"`
		Subcats []struct {
			ID   int    `xml:"id,attr"`
			Name string `xml:"name,attr"`
		} `xml:"subcat"`
	} `xml:"categories>category"`
}

// Caps lists the indexer's categories, parent categories and subcategories
// alike, keyed by ID.
func (p *Provider) Caps(ctx context.Context) (map[int]string, error) {
	body, err := p.get(ctx, url.Values{"t": {"caps"}}, feedLimit)
	if err != nil {
		return nil, err
	}
	var f feed
	if xml.Unmarshal(body, &f) == nil && f.XMLName.Local == "error" {
		if err := failure(f); err != nil {
			return nil, err
		}
	}
	var caps capsDoc
	if err := xml.Unmarshal(body, &caps); err != nil {
		return nil, errors.New("indexer returned malformed XML")
	}
	found := make(map[int]string)
	for _, c := range caps.Categories {
		found[c.ID] = c.Name
		for _, s := range c.Subcats {
			found[s.ID] = s.Name
		}
	}
	return found, nil
}

// Check reports whether the indexer lists every configured category.
func (p *Provider) Check(ctx context.Context) error {
	caps, err := p.Caps(ctx)
	if err != nil {
		return err
	}
	for _, want := range p.categories {
		if _, ok := caps[want]; !ok {
			return &MissingCategoryError{Found: caps}
		}
	}
	return nil
}

// categoryList joins the categories the way the cat parameter wants them.
func categoryList(cats []int) string {
	parts := make([]string, len(cats))
	for i, c := range cats {
		parts[i] = strconv.Itoa(c)
	}
	return strings.Join(parts, ",")
}

// Artifact downloads the entry's NZB. It only reads, so a failure is definite.
func (p *Provider) Artifact(ctx context.Context, entry catalog.Entry) (artifact.Artifact, error) {
	if !validGUID.MatchString(entry.SourceID) {
		return artifact.Artifact{}, errors.New("invalid indexer entry")
	}
	body, err := p.get(ctx, url.Values{"t": {"get"}, "id": {entry.SourceID}}, artifact.NZBLimit)
	if err != nil {
		return artifact.Artifact{}, err
	}
	var f feed
	if xml.Unmarshal(body, &f) == nil {
		if err := failure(f); err != nil {
			return artifact.Artifact{}, err
		}
	}
	if err := artifact.ValidateNZB(body, artifact.NZBLimit); err != nil {
		return artifact.Artifact{}, err
	}
	name := artifact.JobName(entry.Title, p.name+"-"+entry.SourceID)
	return artifact.Artifact{Kind: catalog.KindNZB, Filename: name + ".nzb", Bytes: body}, nil
}

func (p *Provider) get(ctx context.Context, query url.Values, limit int64) ([]byte, error) {
	if limit == feedLimit {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, feedTimeout)
		defer cancel()
	}
	query.Set("apikey", p.key)
	req, err := p.http.Request(ctx, http.MethodGet, "api?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	return p.http.Read(req, limit)
}

// failure maps a Newznab <error> to Yorkie's errors. Its description comes
// from the indexer and is not shown.
func failure(f feed) error {
	if f.XMLName.Local != "error" {
		return nil
	}
	switch {
	case f.Code >= 100 && f.Code < 200:
		return httpx.ErrUnauthorized
	case f.Code == 429 || (f.Code >= 500 && f.Code < 600):
		return httpx.ErrRateLimited
	}
	return errors.New("indexer refused the request")
}
