package abooklink

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/PuerkitoBio/goquery"
)

const pageLimit = 2 << 20

var errSignIn = errors.New("abook.link did not authenticate the session")

func (p *Provider) search(ctx context.Context, query string) ([]catalog.Entry, error) {
	searchURL := p.link("action=search")
	doc, err := p.sessionPage(ctx, func() (*goquery.Document, error) {
		form, err := p.fetchPage(ctx, searchURL)
		if err != nil || p.signInForm(form, searchURL) {
			return form, err
		}
		action, fields := p.form(form, searchURL, "search2")
		if action == nil {
			return nil, errors.New("abook.link search form is unavailable")
		}
		fields.Set("search", query)
		fields.Set("subject_only", "1")
		fields.Set("nograve", "1")
		body, err := p.post(ctx, action, fields)
		if err != nil {
			return nil, err
		}
		return parseHTML(body)
	})
	if err != nil {
		return nil, err
	}
	return p.listing(doc, searchURL, "")
}

func (p *Provider) readPage(ctx context.Context, u *url.URL) (*goquery.Document, error) {
	return p.sessionPage(ctx, func() (*goquery.Document, error) {
		return p.fetchPage(ctx, u)
	})
}

// sessionPage renews an existing session once when a protected page returns a
// sign-in form. The callback is read-only, including the forum's search POST.
func (p *Provider) sessionPage(ctx context.Context, load func() (*goquery.Document, error)) (*goquery.Document, error) {
	mayRenew := p.authenticated
	if !mayRenew {
		if err := p.login(ctx); err != nil {
			return nil, err
		}
	}
	for {
		doc, err := load()
		if !errors.Is(err, httpx.ErrUnauthorized) && !p.signInForm(doc, p.index) {
			return doc, err
		}
		p.authenticated = false
		if !mayRenew {
			return nil, errSignIn
		}
		if err := p.login(ctx); err != nil {
			return nil, err
		}
		mayRenew = false
	}
}

func (p *Provider) login(ctx context.Context) error {
	u := p.link("action=login")
	doc, err := p.fetchPage(ctx, u)
	if err != nil {
		return err
	}
	action, fields := p.form(doc, u, "login2")
	if action == nil {
		return errors.New("abook.link login form is unavailable")
	}
	fields.Set("user", p.user)
	fields.Set("passwrd", p.password)
	fields.Set("cookielength", "60")
	fields.Del("cookienever")
	body, err := p.post(ctx, action, fields)
	switch {
	case errors.Is(err, httpx.ErrRedirect):
		// The cookie jar receives Set-Cookie before the redirect is refused.
		// The next protected read confirms the login.
	case err != nil:
		return err
	default:
		doc, err := parseHTML(body)
		if err != nil || p.signInForm(doc, u) {
			return errSignIn
		}
	}
	p.authenticated = true
	return nil
}

func (p *Provider) form(doc *goquery.Document, from *url.URL, action string) (*url.URL, url.Values) {
	var target *url.URL
	var fields url.Values
	if doc == nil {
		return nil, nil
	}
	doc.Find("form[action]").EachWithBreak(func(_ int, selection *goquery.Selection) bool {
		reference, _ := selection.Attr("action")
		u := p.resolve(from, reference)
		if p.action(u) != action {
			return true
		}
		target, fields = u, make(url.Values)
		selection.Find(`input[type="hidden"][name]`).Each(func(_ int, input *goquery.Selection) {
			name, _ := input.Attr("name")
			value, _ := input.Attr("value")
			fields.Add(name, value)
		})
		return false
	})
	return target, fields
}

func (p *Provider) signInForm(doc *goquery.Document, from *url.URL) bool {
	action, _ := p.form(doc, from, "login2")
	return action != nil
}

func (p *Provider) post(ctx context.Context, u *url.URL, fields url.Values) ([]byte, error) {
	req, err := p.http.Request(ctx, http.MethodPost, u.String(), strings.NewReader(fields.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return p.http.Send(req, pageLimit)
}

func (p *Provider) fetchPage(ctx context.Context, u *url.URL) (*goquery.Document, error) {
	body, err := p.read(ctx, u, pageLimit)
	if err != nil {
		return nil, err
	}
	return parseHTML(body)
}

func parseHTML(body []byte) (*goquery.Document, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("abook.link returned malformed HTML")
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
