package nzbsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/PuerkitoBio/goquery"
)

const NZBKingURL = "https://www.nzbking.com/"

var (
	kingID    = regexp.MustCompile(`^[0-9a-f]{24}$`)
	kingParts = regexp.MustCompile(`parts:\s*(\d+)/(\d+)`)
)

// NZBKing looks releases up on NZBKing. Anyone can search it, but it gives
// NZBs only to signed-in visitors, so it needs a free account.
type NZBKing struct {
	http               *httpx.Client
	username, password string
	login              sync.Mutex
}

// NewNZBKing takes the origin so tests can stand in for NZBKingURL.
func NewNZBKing(origin, username, password string) (*NZBKing, error) {
	if username == "" || password == "" {
		return nil, errors.New("NZBKing requires a username and password")
	}
	client, err := httpx.New(origin, nil)
	if err != nil {
		return nil, err
	}
	client.SetTimeout(downloadTimeout)
	return &NZBKing{http: client, username: username, password: password}, nil
}

// Check signs in.
func (k *NZBKing) Check(ctx context.Context) error {
	err := k.signIn(ctx)
	if errors.Is(err, errUnrecognised) {
		return errors.New("NZBKing returned an unexpected reply")
	}
	return err
}

func (k *NZBKing) find(ctx context.Context, code string) ([]byte, error) {
	doc, err := k.search(ctx, code)
	if err != nil {
		return nil, err
	}
	var ids []string
	matched := false
	doc.Find("div.search-result").Each(func(_ int, row *goquery.Selection) {
		// The subject is the cell's own text; its children are the buttons.
		cell := row.Find(".search-subject")
		subject := cell.Clone().Children().Remove().End().Text()
		if parts := kingParts.FindStringSubmatch(cell.Text()); !containsToken(subject, code) || parts != nil && parts[1] != parts[2] {
			return
		}
		matched = true
		if id, _ := row.Find(`input[name="nzb"]`).Attr("value"); kingID.MatchString(id) {
			ids = append(ids, id)
		}
	})
	if matched && len(ids) == 0 {
		return nil, errUnrecognised // the release is there, but its NZB is not offered
	}
	id, err := only(ids)
	if err != nil {
		return nil, err
	}
	return download(ctx, k.http, "/nzb:"+id+"/")
}

// search returns the results as a signed-in visitor sees them. The session
// lasts as long as the client, so most searches need no new sign-in.
func (k *NZBKing) search(ctx context.Context, code string) (*goquery.Document, error) {
	k.login.Lock()
	defer k.login.Unlock()
	// Quoted, because a code may be "abook.link - <token>", and NZBKing reads
	// a bare dash as "without the next word".
	reference := "/search/?" + url.Values{"q": {`"` + strings.ReplaceAll(code, `"`, " ") + `"`}}.Encode()
	doc, err := k.page(ctx, reference)
	if err != nil {
		return nil, err
	}
	if strings.Contains(doc.Text(), "did not match any documents") {
		return nil, errNoMatch // no need to sign in for this
	}
	if signedOut(doc) {
		if err := k.signIn(ctx); err != nil {
			return nil, err
		}
		if doc, err = k.page(ctx, reference); err != nil {
			return nil, err
		}
		if signedOut(doc) {
			return nil, httpx.ErrUnauthorized
		}
	}
	if doc.Find("div.search-results").Length() == 0 {
		return nil, errUnrecognised
	}
	return doc, nil
}

func signedOut(doc *goquery.Document) bool { return doc.Find(`a[href="/signin.html"]`).Length() > 0 }

func (k *NZBKing) page(ctx context.Context, reference string) (*goquery.Document, error) {
	body, err := search(ctx, k.http, reference)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, errUnrecognised
	}
	return doc, nil
}

// signIn posts the site's own form, which wants the token from its page.
func (k *NZBKing) signIn(ctx context.Context) error {
	doc, err := k.page(ctx, "/signin.html")
	if err != nil {
		return err
	}
	token, ok := doc.Find(`form[action="/signin/"] input[name="csrfmiddlewaretoken"]`).Attr("value")
	if !ok {
		return errUnrecognised
	}
	form := url.Values{"user": {k.username}, "current-password": {k.password}, "currenturl": {""}, "csrfmiddlewaretoken": {token}}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	req, err := k.http.Request(ctx, http.MethodPost, "/signin/", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	origin := req.URL.Scheme + "://" + req.URL.Host
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/signin.html")
	body, err := k.http.Send(req, 1<<20)
	if err != nil {
		return err
	}
	var reply struct {
		Status *int `json:"status"`
	}
	if json.Unmarshal(body, &reply) != nil || reply.Status == nil {
		return errUnrecognised
	}
	switch *reply.Status {
	case 0, 1:
		return nil
	case 3:
		return httpx.ErrTemporary
	}
	return httpx.ErrUnauthorized
}
