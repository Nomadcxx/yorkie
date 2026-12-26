// Package nzbsearch resolves an obfuscated Usenet subject code to an NZB
// through header indexes, which list every post in a group.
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
	"time"
	"unicode"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/grab"
	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/PuerkitoBio/goquery"
)

const (
	NZBIndexURL  = "https://nzbindex.com/"
	BinsearchURL = "https://binsearch.info/"

	// searchTimeout bounds one search; an NZB may be far larger, so its
	// download gets downloadTimeout.
	searchTimeout   = 15 * time.Second
	downloadTimeout = 60 * time.Second
)

// The outcomes an index can report. Their text reaches the user.
var (
	errNoMatch      = errors.New("no match")
	errSeveral      = errors.New("several matches")
	errUnrecognised = errors.New("page not recognised")
	errUnusable     = errors.New("unusable NZB")
)

var indexID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type Finder struct {
	king             *NZBKing
	easy             *EasyNews
	index, binsearch *httpx.Client
}

// New builds a finder. king and easy are nil without an account there.
func New(indexURL, binsearchURL string, king *NZBKing, easy *EasyNews) (*Finder, error) {
	index, err := httpx.New(indexURL, nil)
	if err != nil {
		return nil, err
	}
	binsearch, err := httpx.New(binsearchURL, nil)
	if err != nil {
		return nil, err
	}
	index.SetTimeout(downloadTimeout)
	binsearch.SetTimeout(downloadTimeout)
	return &Finder{king: king, easy: easy, index: index, binsearch: binsearch}, nil
}

// Find tries NZBKing, NZBIndex, EasyNews and Binsearch in that order, leaving
// out those that lack an account, and returns the first validated NZB. When
// every index fails, the error says what each answered.
func (f *Finder) Find(ctx context.Context, code string) ([]byte, error) {
	code = strings.TrimSpace(code)
	if len(code) < 6 || len(code) > 128 || strings.ContainsFunc(code, unicode.IsControl) {
		return nil, &catalog.PublicError{Text: "abook.link returned a search code Yorkie cannot use."}
	}
	type index struct {
		key, name string
		find      func(context.Context, string) ([]byte, error)
	}
	var indexes []index
	if f.king != nil {
		indexes = append(indexes, index{"nzbking", "NZBKing", f.king.find})
	}
	indexes = append(indexes, index{"nzbindex", "NZBIndex", f.nzbindex})
	if f.easy != nil {
		indexes = append(indexes, index{"easynews", "EasyNews", f.easy.find})
	}
	indexes = append(indexes, index{"binsearch", "Binsearch", f.binsearchNZB})
	var outcomes []string
	for _, ix := range indexes {
		grab.Report(ctx, ix.key, "Searching "+ix.name+"…", grab.Running)
		data, err := ix.find(ctx, code)
		if err == nil {
			grab.Report(ctx, ix.key, "Found on "+ix.name, grab.Done)
			return data, nil
		}
		if ctx.Err() != nil {
			grab.Report(ctx, ix.key, ix.name+": stopped", grab.Failed)
			return nil, ctx.Err()
		}
		state := grab.Failed
		if errors.Is(err, errNoMatch) || errors.Is(err, errSeveral) {
			state = grab.Missed
		}
		text := ix.name + ": " + outcome(err)
		grab.Report(ctx, ix.key, text, state)
		outcomes = append(outcomes, text)
	}
	text := "No index has this release. " + strings.Join(outcomes, "; ") + "."
	if f.king == nil {
		text += " Older posts may need a free NZBKing account."
	} else if f.easy == nil {
		text += " Older posts may need an EasyNews account."
	}
	return nil, &catalog.PublicError{Text: text}
}

// outcome is the fixed text for an index's failure.
func outcome(err error) string {
	for _, known := range []error{errNoMatch, errSeveral, errUnrecognised, errUnusable} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	switch {
	case errors.Is(err, httpx.ErrUnauthorized):
		return "login refused"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	}
	return "unavailable"
}

func (f *Finder) nzbindex(ctx context.Context, code string) ([]byte, error) {
	body, err := search(ctx, f.index, "/api/search?"+url.Values{"q": {code}}.Encode())
	if err != nil {
		return nil, err
	}
	var page struct {
		Data *struct {
			Content []struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Complete bool   `json:"complete"`
			} `json:"content"`
		} `json:"data"`
		Error bool `json:"error"`
	}
	if json.Unmarshal(body, &page) != nil || page.Error || page.Data == nil {
		return nil, errUnrecognised
	}
	var ids []string
	for _, result := range page.Data.Content {
		if result.Complete && indexID.MatchString(result.ID) && containsToken(result.Name, code) {
			ids = append(ids, result.ID)
		}
	}
	id, err := only(ids)
	if err != nil {
		return nil, err
	}
	return download(ctx, f.index, "/api/download/"+id+".nzb")
}

func (f *Finder) binsearchNZB(ctx context.Context, code string) ([]byte, error) {
	body, err := search(ctx, f.binsearch, "/search?"+url.Values{"q": {code}}.Encode())
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	// A search without results still has its table, holding only the headers.
	if err != nil || doc.Find("table").Length() == 0 {
		return nil, errUnrecognised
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
	id, err := only(ids)
	if err != nil {
		return nil, err
	}
	return download(ctx, f.binsearch, "/nzb?"+url.Values{id: {"on"}}.Encode())
}

// only returns the single match. Combining several post sets, or guessing
// between them, could send the wrong book.
func only(ids []string) (string, error) {
	switch len(ids) {
	case 0:
		return "", errNoMatch
	case 1:
		return ids[0], nil
	}
	return "", errSeveral
}

// binsearchCollection reports whether id is a Binsearch collection ID: a
// UUID in base64, the way its result checkboxes are named.
func binsearchCollection(id string) bool {
	raw, err := base64.StdEncoding.DecodeString(id)
	return err == nil && indexID.Match(raw)
}

func search(ctx context.Context, client *httpx.Client, reference string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	return read(ctx, client, reference, 2<<20)
}

func download(ctx context.Context, client *httpx.Client, reference string) ([]byte, error) {
	data, err := read(ctx, client, reference, artifact.NZBLimit)
	if err != nil {
		return nil, err
	}
	if artifact.ValidateNZB(data, artifact.NZBLimit) != nil {
		return nil, errUnusable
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
