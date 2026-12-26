package httpx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrRedirect         = errors.New("HTTP redirect refused")
	ErrResponseTooLarge = errors.New("HTTP response exceeds the byte limit")
	ErrUnauthorized     = errors.New("service rejected authorization")
	ErrBlocked          = errors.New("service returned forbidden")
	ErrNotFound         = errors.New("service resource not found")
	ErrRateLimited      = errors.New("service rate limited the request")
	ErrTemporary        = errors.New("service temporarily unavailable")
	ErrTransport        = errors.New("HTTP request failed")
	// ErrNotSent marks a request that failed before any connection was made,
	// so the service cannot have acted on it.
	ErrNotSent = errors.New("could not connect to the service")
	// ErrRefused is a 4xx reply without an error of its own.
	ErrRefused = errors.New("unexpected HTTP status")
)

// notSent keeps the cause's text and identity while also matching ErrNotSent.
type notSent struct{ cause error }

func (e notSent) Error() string        { return e.cause.Error() }
func (e notSent) Unwrap() error        { return e.cause }
func (e notSent) Is(target error) bool { return target == ErrNotSent }

// Definite reports whether a failed mutation certainly had no effect: the
// request never left, or the service answered it with a 4xx.
func Definite(err error) bool {
	for _, known := range []error{ErrNotSent, ErrUnauthorized, ErrBlocked, ErrNotFound, ErrRateLimited, ErrRefused} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// Response is a bounded non-redirect HTTP reply returned to callers that
// inspect API status codes, headers and error bodies directly.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

type Client struct {
	base *url.URL
	http http.Client

	mu   sync.Mutex
	gap  time.Duration // minimum time between request starts
	next time.Time     // earliest start of the next request
}

// New pins a service to one origin and gives it an isolated session.
func New(endpoint string, transportFrom *http.Client) (*Client, error) {
	base, err := url.Parse(endpoint)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" ||
		base.User != nil || base.ForceQuery || base.RawQuery != "" || strings.Contains(endpoint, "#") {
		return nil, errors.New("invalid HTTP service endpoint")
	}
	if !strings.HasSuffix(base.EscapedPath(), "/") {
		if base.RawPath != "" {
			base.RawPath += "/"
		}
		base.Path += "/"
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &Client{base: base, http: http.Client{Jar: jar, Timeout: 15 * time.Second}}
	if transportFrom != nil {
		client.http.Transport = transportFrom.Transport
		if transportFrom.Timeout > 0 {
			client.http.Timeout = min(client.http.Timeout, transportFrom.Timeout)
		}
	}
	return client, nil
}

// SetTimeout replaces the default 15-second limit on a whole request, body
// included. Call it before the client is shared.
func (c *Client) SetTimeout(d time.Duration) { c.http.Timeout = d }

// Pace spaces request starts at least gap apart, for services that ban an
// address sending pages back to back.
func (c *Client) Pace(gap time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gap = gap
}

// wait reserves the next request slot and sleeps until it opens.
func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	if c.gap <= 0 {
		c.mu.Unlock()
		return nil
	}
	at := time.Now()
	if c.next.After(at) {
		at = c.next
	}
	c.next = at.Add(c.gap)
	c.mu.Unlock()
	timer := time.NewTimer(time.Until(at))
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) sameOrigin(u *url.URL) bool {
	return u != nil && u.Scheme == c.base.Scheme && strings.EqualFold(u.Host, c.base.Host) && u.User == nil && u.Opaque == ""
}

func (c *Client) Request(ctx context.Context, method, reference string, body io.Reader) (*http.Request, error) {
	u, err := c.base.Parse(reference)
	if err != nil || !c.sameOrigin(u) {
		return nil, errors.New("invalid or external service URL")
	}
	u.Fragment, u.RawFragment = "", ""
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, errors.New("invalid service request")
	}
	req.Header.Set("User-Agent", "Yorkie")
	return req, nil
}

// Read allows a short same-origin redirect chain for read-only GET or HEAD requests.
func (c *Client) Read(req *http.Request, maxBytes int64) ([]byte, error) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return nil, errors.New("read requires GET or HEAD")
	}
	return c.do(req, maxBytes, true)
}

// Send forbids redirects and transport replay for requests that may mutate state.
func (c *Client) Send(req *http.Request, maxBytes int64) ([]byte, error) {
	req = req.Clone(req.Context())
	req.GetBody = nil
	if req.Body == nil || req.Body == http.NoBody {
		// A non-rewindable empty body prevents net/http treating a GET mutation
		// as replayable when it loses the response on a reused connection.
		req.Body = io.NopCloser(strings.NewReader(""))
	}
	return c.do(req, maxBytes, false)
}

// Call forbids redirects and returns any non-redirect reply with its status,
// headers and bounded body, so JSON APIs can inspect structured error codes.
// Mutating requests also forbid transport replay.
func (c *Client) Call(req *http.Request, maxBytes int64) (Response, error) {
	req = req.Clone(req.Context())
	req.GetBody = nil
	if req.Method != http.MethodGet && req.Method != http.MethodHead && (req.Body == nil || req.Body == http.NoBody) {
		req.Body = io.NopCloser(strings.NewReader(""))
	}
	return c.exchange(req, maxBytes, false, true)
}

func (c *Client) do(req *http.Request, maxBytes int64, follow bool) ([]byte, error) {
	resp, err := c.exchange(req, maxBytes, follow, false)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

func (c *Client) exchange(req *http.Request, maxBytes int64, follow, rawStatus bool) (Response, error) {
	if !c.sameOrigin(req.URL) || (req.Host != "" && !strings.EqualFold(req.Host, c.base.Host)) {
		return Response{}, errors.New("request does not target the configured service")
	}
	if maxBytes <= 0 || maxBytes == math.MaxInt64 {
		return Response{}, errors.New("invalid HTTP byte limit")
	}
	if err := c.wait(req.Context()); err != nil {
		return Response{}, notSent{err}
	}
	var connected atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	}))
	client := c.http
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if !follow || len(via) > 6 || !c.sameOrigin(next.URL) {
			return ErrRedirect
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		if err = safeError(err); !connected.Load() {
			err = notSent{err}
		}
		return Response{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return Response{}, ErrRedirect
	}
	if !rawStatus {
		if err := statusError(resp.StatusCode); err != nil {
			return Response{}, err
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return Response{}, safeError(err)
	}
	if int64(len(body)) > maxBytes {
		return Response{}, ErrResponseTooLarge
	}
	return Response{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: body}, nil
}

func safeError(err error) error {
	for _, safe := range []error{context.Canceled, context.DeadlineExceeded, ErrRedirect} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return context.DeadlineExceeded
	}
	return ErrTransport
}

func statusError(code int) error {
	switch {
	case code >= 200 && code < 300:
		return nil
	case code >= 300 && code < 400:
		return ErrRedirect
	case code == 401:
		return ErrUnauthorized
	case code == 403:
		return ErrBlocked
	case code == 404:
		return ErrNotFound
	case code == 429:
		return ErrRateLimited
	case code >= 500 && code < 600:
		return fmt.Errorf("%w (HTTP %d)", ErrTemporary, code)
	case code >= 400 && code < 500:
		return fmt.Errorf("%w %d", ErrRefused, code)
	default:
		return fmt.Errorf("unexpected HTTP status %d", code)
	}
}
