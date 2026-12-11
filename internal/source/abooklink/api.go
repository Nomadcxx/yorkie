package abooklink

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
)

const (
	apiLimit        = 2 << 20
	unlockRetryText = "abook.link may have recorded the thanks; confirming again is safe"
)

var validIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,11}$`)

func validID(id string) bool { return validIDPattern.MatchString(id) }

type apiErrorEnvelope struct {
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

type apiBoard struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type apiBook struct {
	Title    *string `json:"title"`
	Author   *string `json:"author"`
	Narrator *string `json:"narrator"`
	Format   *string `json:"format"`
}

type apiDetails struct {
	Narrator    *string `json:"narrator"`
	Format      *string `json:"format"`
	Duration    *string `json:"duration"`
	SizeBytes   *int64  `json:"sizeBytes"`
	Description *string `json:"description"`
	CoverURL    *string `json:"coverUrl"`
}

type apiItem struct {
	ID        string      `json:"id"`
	URL       string      `json:"url"`
	Subject   string      `json:"subject"`
	CreatedAt *string     `json:"createdAt"`
	Board     *apiBoard   `json:"board"`
	Book      apiBook     `json:"book"`
	Details   *apiDetails `json:"details"`
}

type booksResponse struct {
	Items      []apiItem `json:"items"`
	NextBefore *string   `json:"nextBefore"`
}

type bookResponse struct {
	Item apiItem `json:"item"`
}

type capabilitiesResponse struct {
	Scopes []string `json:"scopes"`
}

type unlockResponse struct {
	DiscussionID string  `json:"discussionId"`
	PostID       string  `json:"postId"`
	SearchString string  `json:"searchString"`
	Password     *string `json:"password"`
	Thanked      bool    `json:"thanked"`
}

func (p *Provider) newRequest(ctx context.Context, method, ref string) (*http.Request, error) {
	req, err := p.http.Request(ctx, method, ref, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func (p *Provider) getJSON(ctx context.Context, ref string, out any) error {
	req, err := p.newRequest(ctx, http.MethodGet, ref)
	if err != nil {
		return err
	}
	resp, err := p.http.Call(req, apiLimit)
	if err != nil {
		return err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return mapAPIError(resp, false)
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return &catalog.PublicError{Text: "abook.link returned an unexpected reply"}
	}
	return nil
}

func (p *Provider) postUnlock(ctx context.Context, id string) (unlockResponse, error) {
	req, err := p.newRequest(ctx, http.MethodPost, "books/"+id+"/unlock")
	if err != nil {
		return unlockResponse{}, err
	}
	resp, err := p.http.Call(req, apiLimit)
	if err != nil {
		return unlockResponse{}, &catalog.PublicError{Text: unlockRetryText}
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return unlockResponse{}, mapAPIError(resp, true)
	}
	var out unlockResponse
	if err := json.Unmarshal(resp.Body, &out); err != nil || strings.TrimSpace(out.SearchString) == "" {
		return unlockResponse{}, &catalog.PublicError{Text: unlockRetryText}
	}
	return out, nil
}

func mapAPIError(resp httpx.Response, forUnlock bool) error {
	var env apiErrorEnvelope
	_ = json.Unmarshal(resp.Body, &env)
	code := strings.TrimSpace(env.Error.Code)

	switch {
	case code == "invalid_key", code == "authentication_required", resp.Status == http.StatusUnauthorized:
		return &catalog.PublicError{Text: "abook.link key is invalid, expired or revoked"}
	case code == "insufficient_scope":
		if forUnlock {
			return &catalog.PublicError{Text: `abook.link key cannot unlock; make a "Look up and unlock" key`}
		}
		return &catalog.PublicError{Text: "abook.link key cannot search the catalogue"}
	case code == "access_unavailable":
		return &catalog.PublicError{Text: "abook.link has turned off API access for this account"}
	case code == "thanks_forbidden":
		return &catalog.PublicError{Text: "abook.link does not let this account thank this release"}
	case code == "not_found", resp.Status == http.StatusNotFound:
		return &catalog.PublicError{Text: "abook.link release not found"}
	case code == "no_release":
		return &catalog.PublicError{Text: "this abook.link thread has no release to unlock"}
	case code == "unlock_limit":
		if wait := formatRetryAfter(resp.Header.Get("Retry-After")); wait != "" {
			return &catalog.PublicError{Text: "abook.link daily unlock limit reached; try again in " + wait}
		}
		return &catalog.PublicError{Text: "abook.link daily unlock limit reached"}
	case code == "rate_limited", resp.Status == http.StatusTooManyRequests:
		if wait := formatRetryAfter(resp.Header.Get("Retry-After")); wait != "" {
			return &catalog.PublicError{Text: "abook.link rate limit reached; try again in " + wait}
		}
		return &catalog.PublicError{Text: "abook.link rate limit reached"}
	case resp.Status >= 500 && resp.Status < 600:
		if forUnlock {
			return &catalog.PublicError{Text: unlockRetryText}
		}
		return fmt.Errorf("%w (HTTP %d)", httpx.ErrTemporary, resp.Status)
	default:
		return &catalog.PublicError{Text: "abook.link refused the request"}
	}
}

func formatRetryAfter(raw string) string {
	secs, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || secs <= 0 {
		return ""
	}
	if secs >= 3600 {
		return fmt.Sprintf("%dh%dm", secs/3600, (secs%3600)/60)
	}
	if secs >= 60 {
		return fmt.Sprintf("%dm", secs/60)
	}
	return fmt.Sprintf("%ds", secs)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func safeCoverURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	return u.String()
}
