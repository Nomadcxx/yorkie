// Package nzbsearch resolves an obfuscated Usenet subject code to an NZB
// through raw header indexers, which list every post in a group.
package nzbsearch

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/PuerkitoBio/goquery"
)

const (
	NZBKingURL   = "https://www.nzbking.com/"
	NZBIndexURL  = "https://nzbindex.com/"
	BinsearchURL = "https://binsearch.info/"
)

// ErrNoMatch means no indexer holds exactly one complete post set for the code.
var ErrNoMatch = artifact.ErrNotIndexed

var (
	kingID  = regexp.MustCompile(`^[0-9a-f]{24}$`)
	indexID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

type Finder struct {
	king, index, binsearch *httpx.Client
}

func New(kingURL, indexURL, binsearchURL string) (*Finder, error) {
	king, err := httpx.New(kingURL, nil)
	if err != nil {
		return nil, err
	}
	index, err := httpx.New(indexURL, nil)
	if err != nil {
		return nil, err
	}
	binsearch, err := httpx.New(binsearchURL, nil)
	if err != nil {
		return nil, err
	}
	return &Finder{king: king, index: index, binsearch: binsearch}, nil
}

// Find tries NZBKing, then NZBIndex, then Binsearch, and returns validated
// NZB bytes.
func (f *Finder) Find(ctx context.Context, code string) ([]byte, error) {
	if len(code) < 6 || len(code) > 128 || strings.ContainsFunc(code, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return nil, errors.New("invalid NZB search code")
	}
	var failure error
	for _, find := range []func(context.Context, string) ([]byte, error){f.nzbking, f.nzbindex, f.binsearchNZB} {
		data, err := find(ctx, code)
		if err == nil {
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if failure == nil || errors.Is(failure, ErrNoMatch) {
			failure = err
		}
	}
	return nil, failure
}

func (f *Finder) nzbking(ctx context.Context, code string) ([]byte, error) {
	body, err := read(ctx, f.king, "/search/?"+url.Values{"q": {code}}.Encode(), 2<<20)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("NZBKing returned malformed HTML")
	}
	var ids []string
	doc.Find("div.search-result").Each(func(_ int, row *goquery.Selection) {
		id, _ := row.Find(`input[name="nzb"]`).Attr("value")
		// The subject is the cell's own text. Its child links add "NZB" and "Details".
		subject := row.Find(".search-subject").Clone().Children().Remove().End().Text()
		if kingID.MatchString(id) && containsToken(subject, code) {
			ids = append(ids, id)
		}
	})
	// ponytail: one post set per release. Combining several sets would need
	// NZBKing's bulk form, which the abook.link releases seen so far never require.
	if len(ids) != 1 {
		return nil, ErrNoMatch
	}
	return download(ctx, f.king, "/nzb:"+ids[0]+"/")
}

func (f *Finder) nzbindex(ctx context.Context, code string) ([]byte, error) {
	body, err := read(ctx, f.index, "/api/search?"+url.Values{"q": {code}}.Encode(), 2<<20)
	if err != nil {
		return nil, err
	}
	var page struct {
		Data struct {
			Content []struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Complete bool   `json:"complete"`
			} `json:"content"`
		} `json:"data"`
		Error bool `json:"error"`
	}
	if json.Unmarshal(body, &page) != nil || page.Error {
		return nil, errors.New("NZBIndex returned an invalid search response")
	}
	var ids []string
	for _, result := range page.Data.Content {
		if result.Complete && indexID.MatchString(result.ID) && containsToken(result.Name, code) {
			ids = append(ids, result.ID)
		}
	}
	if len(ids) != 1 {
		return nil, ErrNoMatch
	}
	return download(ctx, f.index, "/api/download/"+ids[0]+".nzb")
}

func (f *Finder) binsearchNZB(ctx context.Context, code string) ([]byte, error) {
	body, err := read(ctx, f.binsearch, "/search?"+url.Values{"q": {code}}.Encode(), 2<<20)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("Binsearch returned malformed HTML")
	}
	var ids []string
	doc.Find("tr").Each(func(_ int, row *goquery.Selection) {
		// The checkbox names the collection; the details link carries the
		// subject; a "complete" badge marks a collection with every file.
		id, _ := row.Find(`input[type="checkbox"]`).Attr("name")
		subject := row.Find(`a[href^="/details/"]`).First().Text()
		if binsearchCollection(id) && row.Find("span.complete").Length() > 0 && containsToken(subject, code) {
			ids = append(ids, id)
		}
	})
	if len(ids) != 1 {
		return nil, ErrNoMatch
	}
	return download(ctx, f.binsearch, "/nzb?"+url.Values{ids[0]: {"on"}}.Encode())
}

// binsearchCollection reports whether id is a Binsearch collection ID: a
// UUID in base64, the way its result checkboxes are named.
func binsearchCollection(id string) bool {
	raw, err := base64.StdEncoding.DecodeString(id)
	return err == nil && indexID.Match(raw)
}

func download(ctx context.Context, client *httpx.Client, reference string) ([]byte, error) {
	data, err := read(ctx, client, reference, artifact.NZBLimit)
	if err != nil {
		return nil, err
	}
	if err := artifact.ValidateNZB(data, artifact.NZBLimit); err != nil {
		return nil, err
	}
	return data, nil
}

func read(ctx context.Context, client *httpx.Client, reference string, limit int64) ([]byte, error) {
	req, err := client.Request(ctx, http.MethodGet, reference, nil)
	if err != nil {
		return nil, err
	}
	return client.Read(req, limit)
}

// containsToken reports whether code appears in s without adjoining letters or digits.
func containsToken(s, code string) bool {
	for offset := 0; ; {
		i := strings.Index(s[offset:], code)
		if i < 0 {
			return false
		}
		start, end := offset+i, offset+i+len(code)
		if !alnumAt(s, start-1) && !alnumAt(s, end) {
			return true
		}
		offset = start + 1
	}
}

func alnumAt(s string, i int) bool {
	return i >= 0 && i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z')
}
