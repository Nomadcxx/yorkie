// Package bookinfo looks a catalog entry up in public book catalogs (Audible,
// Google Books, Open Library) for the cover, author, narrator and description
// its source lacks. It follows the lookup in Chatterfy's audiobook_metadata.py
// and adds a title check, so a near miss never lends an entry the wrong cover.
package bookinfo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/PuerkitoBio/goquery"
)

const (
	AudibleURL     = "https://api.audible.com/"
	GoogleBooksURL = "https://www.googleapis.com/"
	OpenLibraryURL = "https://openlibrary.org/"

	responseLimit = 2 << 20
	maxQueryWords = 10
)

var ErrNoMatch = errors.New("no catalog match")

type candidate struct {
	title, description, cover string
	authors, narrators        []string
}

// Finder asks Audible, then Google Books, then Open Library, stopping at the
// first that has a matching book with a cover.
type Finder struct {
	audible, google, library *httpx.Client
}

func New(audibleURL, googleURL, libraryURL string) (*Finder, error) {
	var f Finder
	for _, c := range []struct {
		client **httpx.Client
		url    string
	}{{&f.audible, audibleURL}, {&f.google, googleURL}, {&f.library, libraryURL}} {
		client, err := httpx.New(c.url, nil)
		if err != nil {
			return nil, err
		}
		*c.client = client
	}
	return &f, nil
}

// Enrich returns e with its empty cover, author, narrator and description set
// from the best match. A provider that fails is skipped.
func (f *Finder) Enrich(ctx context.Context, e catalog.Entry) (catalog.Entry, error) {
	q := query(e.Title + " " + e.Author)
	if q == "" {
		return e, ErrNoMatch
	}
	have := words(strings.Join([]string{e.Title, e.Author, e.Narrator}, " "))
	for _, search := range []func(context.Context, string) ([]candidate, error){f.searchAudible, f.searchGoogle, f.searchLibrary} {
		found, err := search(ctx, q)
		if ctx.Err() != nil {
			return e, ctx.Err()
		}
		if err != nil {
			continue
		}
		if c, ok := best(found, have); ok {
			fill(&e.CoverURL, c.cover)
			fill(&e.Author, strings.Join(c.authors, ", "))
			fill(&e.Narrator, strings.Join(c.narrators, ", "))
			fill(&e.Description, c.description)
			return e, nil
		}
	}
	return e, ErrNoMatch
}

func fill(field *string, value string) {
	if *field == "" {
		*field = catalog.CleanText(value, 4000)
	}
}

// best is the candidate with a cover whose title words all appear in the
// entry. One whose author's surname appears in the entry ranks first, then the
// longest title; a one-word title needs the author. Ranking the author first
// stops a book titled with the author's name winning on length.
func best(found []candidate, have map[string]bool) (candidate, bool) {
	var pick candidate
	top := 0
	for _, c := range found {
		if c.cover == "" {
			continue
		}
		title, _, _ := strings.Cut(c.title, ":")
		want := words(title)
		if len(want) == 0 || !allIn(want, have) {
			continue
		}
		author := slices.ContainsFunc(c.authors, func(name string) bool {
			parts := strings.Fields(name)
			return len(parts) > 0 && have[normal(parts[len(parts)-1])]
		})
		if len(want) == 1 && !author {
			continue
		}
		score := len(want)
		if author {
			score += 1000
		}
		if score > top {
			pick, top = c, score
		}
	}
	return pick, top > 0
}

func allIn(want, have map[string]bool) bool {
	for w := range want {
		if !have[w] {
			return false
		}
	}
	return true
}

var (
	bracketed  = regexp.MustCompile(`\([^)]*\)|\[[^\]]*\]|\{[^}]*\}`)
	possessive = regexp.MustCompile(`(?i)['’]s\b`)
	// noise is release-name clutter that only confuses a catalog search.
	noise = map[string]bool{
		"mp3": true, "m4b": true, "m4a": true, "flac": true, "aac": true, "opus": true, "kbps": true, "nmr": true,
		"unabridged": true, "abridged": true, "audiobook": true, "retail": true, "bk": true, "vol": true, "epub": true,
	}
	stop = map[string]bool{"the": true, "a": true, "an": true, "of": true, "and": true}
)

func normal(s string) string {
	return strings.ToLower(possessive.ReplaceAllString(s, ""))
}

func tokens(s string) []string {
	s = possessive.ReplaceAllString(bracketed.ReplaceAllString(s, " "), "")
	s = strings.NewReplacer("'", "", "’", "").Replace(s)
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// query is s as catalog search words: no bracketed text, format tags, numbers
// or repeats.
func query(s string) string {
	var out []string
	for _, t := range tokens(s) {
		lower := strings.ToLower(t)
		if noise[lower] || strings.IndexFunc(t, unicode.IsLetter) < 0 || strings.HasSuffix(lower, "kbps") ||
			slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, t) }) {
			continue
		}
		if out = append(out, t); len(out) == maxQueryWords {
			break
		}
	}
	return strings.Join(out, " ")
}

// words is the set of significant lower-case words in s.
func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, t := range tokens(s) {
		if t = strings.ToLower(t); !stop[t] {
			out[t] = true
		}
	}
	return out
}

func (f *Finder) getJSON(ctx context.Context, client *httpx.Client, reference string, into any) error {
	req, err := client.Request(ctx, http.MethodGet, reference, nil)
	if err != nil {
		return err
	}
	body, err := client.Read(req, responseLimit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, into); err != nil {
		return errors.New("catalog returned malformed JSON")
	}
	return nil
}

func (f *Finder) searchAudible(ctx context.Context, q string) ([]candidate, error) {
	var data struct {
		Products []struct {
			Title     string                  `json:"title"`
			Summary   string                  `json:"merchandising_summary"`
			Authors   []struct{ Name string } `json:"authors"`
			Narrators []struct{ Name string } `json:"narrators"`
			Images    map[string]string       `json:"product_images"`
		} `json:"products"`
	}
	values := url.Values{"keywords": {q}, "num_results": {"5"}, "products_sort_by": {"Relevance"},
		"response_groups": {"media,product_attrs,product_desc,contributors"}}
	if err := f.getJSON(ctx, f.audible, "1.0/catalog/products?"+values.Encode(), &data); err != nil {
		return nil, err
	}
	var out []candidate
	for _, p := range data.Products {
		c := candidate{title: p.Title, description: plain(p.Summary), cover: secure(p.Images["500"])}
		for _, a := range p.Authors {
			c.authors = append(c.authors, a.Name)
		}
		for _, n := range p.Narrators {
			c.narrators = append(c.narrators, n.Name)
		}
		out = append(out, c)
	}
	return out, nil
}

func (f *Finder) searchGoogle(ctx context.Context, q string) ([]candidate, error) {
	var data struct {
		Items []struct {
			Info struct {
				Title       string            `json:"title"`
				Authors     []string          `json:"authors"`
				Description string            `json:"description"`
				Images      map[string]string `json:"imageLinks"`
			} `json:"volumeInfo"`
		} `json:"items"`
	}
	if err := f.getJSON(ctx, f.google, "books/v1/volumes?"+url.Values{"q": {q}, "maxResults": {"5"}}.Encode(), &data); err != nil {
		return nil, err
	}
	var out []candidate
	for _, item := range data.Items {
		c := candidate{title: item.Info.Title, authors: item.Info.Authors, description: plain(item.Info.Description)}
		for _, size := range []string{"extraLarge", "large", "medium", "thumbnail"} {
			if link := secure(item.Info.Images[size]); link != "" {
				c.cover = link
				break
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func (f *Finder) searchLibrary(ctx context.Context, q string) ([]candidate, error) {
	var data struct {
		Docs []struct {
			Title   string   `json:"title"`
			Authors []string `json:"author_name"`
			Cover   int      `json:"cover_i"`
		} `json:"docs"`
	}
	values := url.Values{"q": {q}, "limit": {"5"}, "fields": {"title,author_name,cover_i"}}
	if err := f.getJSON(ctx, f.library, "search.json?"+values.Encode(), &data); err != nil {
		return nil, err
	}
	var out []candidate
	for _, d := range data.Docs {
		c := candidate{title: d.Title, authors: d.Authors}
		if d.Cover > 0 {
			c.cover = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", d.Cover)
		}
		out = append(out, c)
	}
	return out, nil
}

// secure is link over HTTPS, or "" when it is not a web address.
func secure(link string) string {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	u.Scheme = "https"
	return u.String()
}

// plain is HTML reduced to its text on one line.
func plain(s string) string {
	if !strings.Contains(s, "<") {
		return strings.Join(strings.Fields(s), " ")
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(s))
	if err != nil {
		return ""
	}
	return strings.Join(strings.Fields(doc.Text()), " ")
}
