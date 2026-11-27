package abooklink

import (
	"context"
	"errors"
	"net/http"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/PuerkitoBio/goquery"
)

// NZBFinder resolves an unlocked release's search code to validated NZB bytes.
type NZBFinder interface {
	Find(ctx context.Context, code string) ([]byte, error)
}

// Artifact runs only after a confirmed download. It thanks the topic once if
// the release is still hidden, then resolves the revealed search code to an NZB.
func (p *Provider) Artifact(ctx context.Context, entry catalog.Entry) (artifact.Artifact, error) {
	u, err := p.entryURL(entry)
	if err != nil {
		return artifact.Artifact{}, err
	}
	if p.finder == nil {
		return artifact.Artifact{}, errors.New("no NZB indexer is configured")
	}
	if err := p.acquire(ctx); err != nil {
		return artifact.Artifact{}, err
	}
	defer p.release()

	doc, err := p.readPage(ctx, u)
	if err != nil {
		return artifact.Artifact{}, err
	}
	post, err := firstPost(doc)
	if err != nil {
		return artifact.Artifact{}, err
	}
	search, password := releaseCodes(post)
	if search == "" {
		thanks := p.thanksLink(post, entry.SourceID)
		if thanks == "" {
			return artifact.Artifact{}, errors.New("topic offers no release to unlock")
		}
		if err := p.thank(ctx, thanks); err != nil {
			return artifact.Artifact{}, err
		}
		// From here the account action may have happened, so any failure to
		// see the unlocked release is uncertain and is not retried.
		doc, err = p.readPage(ctx, u)
		if err != nil {
			return artifact.Artifact{}, artifact.ErrResolutionUncertain
		}
		if post, err = firstPost(doc); err != nil {
			return artifact.Artifact{}, artifact.ErrResolutionUncertain
		}
		if search, password = releaseCodes(post); search == "" {
			return artifact.Artifact{}, artifact.ErrResolutionUncertain
		}
	}
	data, err := p.finder.Find(ctx, search)
	if err != nil {
		return artifact.Artifact{}, err
	}
	title := catalog.CleanText(post.Find(".keyinfo h5 a").First().Text(), 200)
	if title == "" {
		title = entry.Title
	}
	return artifact.Artifact{Kind: catalog.KindNZB, Filename: artifact.JobName(title, "abooklink-"+entry.SourceID) + ".nzb", Bytes: data, Password: password}, nil
}

// thanksLink returns the opening post's thanks URL for this topic, if any.
func (p *Provider) thanksLink(post *goquery.Selection, id string) string {
	var link string
	post.Find(".quickbuttons a.thank_you_button_link").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		href, _ := s.Attr("href")
		u := p.resolve(p.index, href)
		if p.action(u) == "thank" && query(u).Get("topic") == id {
			link = u.String()
			return false
		}
		return true
	})
	return link
}

// thank sends the thanks request once. Only refusals the forum reports before
// acting are definite. Every other failure may have recorded the thanks.
func (p *Provider) thank(ctx context.Context, link string) error {
	req, err := p.http.Request(ctx, http.MethodGet, link, nil)
	if err != nil {
		return err
	}
	_, err = p.http.Send(req, pageLimit)
	switch {
	case err == nil, errors.Is(err, httpx.ErrRedirect):
		return nil
	case errors.Is(err, httpx.ErrUnauthorized), errors.Is(err, httpx.ErrBlocked), errors.Is(err, httpx.ErrNotFound):
		return err
	default:
		return artifact.ErrResolutionUncertain
	}
}

