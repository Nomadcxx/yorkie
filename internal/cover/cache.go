// Package cover downloads, validates and caches cover art, and renders it
// with the Kitty graphics protocol.
package cover

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	maxBytes = 4 << 20
	maxSide  = 4096
	// maxArea bounds decode memory while admitting 2400×2400 store covers.
	maxArea = 3000 * 3000
)

var (
	ErrInvalidURL   = errors.New("cover URL is not a public HTTP(S) address")
	ErrFetch        = errors.New("cover download failed")
	ErrInvalidImage = errors.New("cover is not a PNG or JPEG within the size limits")
)

// Cache stores validated cover bytes under a hash of their URL.
type Cache struct {
	dir    string
	client *http.Client
	// allowPrivate lets tests reach httptest servers on loopback.
	allowPrivate bool
}

// NewCache returns a cache whose credential-free client reuses connections.
func NewCache(dir string) *Cache {
	c := &Cache{dir: dir}
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		addr, err := netip.ParseAddrPort(address)
		if err != nil || (!c.allowPrivate && !public(addr.Addr())) {
			return ErrInvalidURL
		}
		return nil
	}}
	c.client = &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 10 * time.Second,
			MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second,
		},
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) > 3 || (next.URL.Scheme != "http" && next.URL.Scheme != "https") || next.URL.User != nil {
				return ErrInvalidURL
			}
			return nil
		},
	}
	return c
}

// Get returns the decoded cover, fetching it with a credential-free client on
// a cache miss.
func (c *Cache) Get(ctx context.Context, raw string) (image.Image, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, ErrInvalidURL
	}
	sum := sha256.Sum256([]byte(u.String()))
	path := filepath.Join(c.dir, hex.EncodeToString(sum[:]))
	if data, err := os.ReadFile(path); err == nil {
		if img, err := decode(data); err == nil {
			return img, nil
		}
	}
	data, err := c.fetch(ctx, u)
	if err != nil {
		return nil, err
	}
	img, err := decode(data)
	if err != nil {
		return nil, err
	}
	// A failed cache write only costs a later refetch.
	_ = writeAtomic(c.dir, path, data)
	return img, nil
}

func (c *Cache) fetch(ctx context.Context, u *url.URL) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrInvalidURL
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Yorkie")
	req.Header.Set("Accept", "image/png,image/jpeg")
	resp, err := c.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrInvalidURL) {
			return nil, ErrInvalidURL
		}
		return nil, ErrFetch
	}
	defer resp.Body.Close()
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || (media != "image/png" && media != "image/jpeg" && media != "image/jpg") {
		return nil, ErrFetch
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, ErrFetch
	}
	if len(data) > maxBytes {
		return nil, ErrInvalidImage
	}
	return data, nil
}

var (
	// reserved holds special-purpose ranges that IsGlobalUnicast admits.
	reserved = prefixes("0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b:1::/48", "2001::/32", "2001:db8::/32", "fec0::/10")
	nat64, compatible, sixToFour = prefixes("64:ff9b::/96")[0], prefixes("::/96")[0], prefixes("2002::/16")[0]
)

func prefixes(raw ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(raw))
	for i, p := range raw {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

func public(addr netip.Addr) bool {
	addr = embedded(addr.Unmap())
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	for _, p := range reserved {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// embedded returns the IPv4 address that a NAT64, IPv4-compatible or 6to4
// address reaches, so the guard judges the real destination.
func embedded(addr netip.Addr) netip.Addr {
	b := addr.As16()
	switch {
	case !addr.Is6():
		return addr
	case nat64.Contains(addr), compatible.Contains(addr):
		return netip.AddrFrom4([4]byte(b[12:16]))
	case sixToFour.Contains(addr):
		return netip.AddrFrom4([4]byte(b[2:6]))
	}
	return addr
}

func decode(data []byte) (image.Image, error) {
	if len(data) > maxBytes {
		return nil, ErrInvalidImage
	}
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg":
	default:
		return nil, ErrInvalidImage
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxArea {
		return nil, ErrInvalidImage
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrInvalidImage
	}
	return img, nil
}

func writeAtomic(dir, path string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cover-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
