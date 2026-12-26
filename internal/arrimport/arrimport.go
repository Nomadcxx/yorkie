// Package arrimport reads indexers and download clients from Sonarr, Radarr
// and Prowlarr through their HTTP APIs, turning them into importable offers
// for Settings. The *arr API key travels only as the X-Api-Key header and
// never appears in an error, a URL or an offer it does not belong to.
package arrimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/httpx"
)

// Kind is the service an import client talks to.
type Kind string

const (
	Prowlarr Kind = "prowlarr"
	Sonarr   Kind = "sonarr"
	Radarr   Kind = "radarr"
)

// maxResponse caps each API response at 1 MiB; indexer lists stay well under it.
const maxResponse = 1 << 20

// mask is what newer Servarr versions return instead of a stored secret.
const mask = "********"

// audiobookCategory is the Newznab category every offered indexer searches.
const audiobookCategory = 3030

// IndexerOffer is a Newznab feed Settings can add as an indexer. URL already
// omits the trailing /api the newznab provider re-appends.
type IndexerOffer struct {
	Name       string
	URL        string
	APIKey     string
	Categories []int
	NeedsKey   bool
}

// ClientOffer is a download client Settings can adopt. The category the
// service configures is deliberately not imported; Yorkie keeps its own.
type ClientOffer struct {
	Kind        string // "qbittorrent" or "sabnzbd"
	Name        string
	URL         string
	Username    string
	Password    string
	APIKey      string
	NeedsSecret bool
}

// Client talks to one indexer manager or media server.
type Client struct {
	kind   Kind
	http   *httpx.Client
	base   string // the base URL without a trailing slash, for feed URLs
	apiKey string
}

// New validates the base URL and key. The URL must be absolute http/https
// without credentials, query or fragment, and may carry a base path.
func New(kind Kind, baseURL, apiKey string) (*Client, error) {
	switch kind {
	case Prowlarr, Sonarr, Radarr:
	default:
		return nil, fmt.Errorf("unknown import service %q", string(kind))
	}
	if apiKey == "" {
		return nil, errors.New("an API key is required")
	}
	// httpx.New enforces the same endpoint rules config's CheckEndpoint does.
	hc, err := httpx.New(baseURL, nil)
	if err != nil {
		return nil, err
	}
	return &Client{kind: kind, http: hc, base: strings.TrimRight(baseURL, "/"), apiKey: apiKey}, nil
}

// resource is one indexer or download client as all three services return it.
type resource struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	Enable         bool   `json:"enable"`
	Protocol       string `json:"protocol"`
	Implementation string `json:"implementation"`
	Fields         []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
	} `json:"fields"`
	Capabilities struct {
		Categories []category `json:"categories"`
	} `json:"capabilities"`
}

// category is a capability category with optional sub-categories.
type category struct {
	ID            int        `json:"id"`
	SubCategories []category `json:"subCategories"`
}

// containsCategory reports whether id appears among the categories or their
// sub-categories.
func containsCategory(cats []category, id int) bool {
	for _, c := range cats {
		if c.ID == id || containsCategory(c.SubCategories, id) {
			return true
		}
	}
	return false
}

// stringField returns the field's value when it is a JSON string.
func (r resource) stringField(name string) string {
	var v string
	if r.decode(name, &v) != nil {
		return ""
	}
	return v
}

// intField returns the field's value when it is a JSON number.
func (r resource) intField(name string) int {
	var v int
	if r.decode(name, &v) != nil {
		return 0
	}
	return v
}

// boolField returns the field's value when it is a JSON bool.
func (r resource) boolField(name string) bool {
	var v bool
	if r.decode(name, &v) != nil {
		return false
	}
	return v
}

// decode finds a field by name and unmarshals it; absent fields and values of
// another type (arrays, objects, null) return an error.
func (r resource) decode(name string, v any) error {
	for _, f := range r.Fields {
		if f.Name == name {
			return json.Unmarshal(f.Value, v)
		}
	}
	return errors.New("field not found")
}

// Indexers returns the Newznab feeds the service offers for audiobooks.
func (c *Client) Indexers(ctx context.Context) ([]IndexerOffer, error) {
	path := "api/v3/indexer"
	if c.kind == Prowlarr {
		path = "api/v1/indexer"
	}
	resources, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	var offers []IndexerOffer
	for _, r := range resources {
		if c.kind == Prowlarr {
			// A disabled Prowlarr indexer serves no feed; only enabled usenet
			// indexers that carry the audiobook category can be imported.
			if !r.Enable || r.Protocol != "usenet" || !containsCategory(r.Capabilities.Categories, audiobookCategory) {
				continue
			}
			// Prowlarr proxies the feed at <base>/<id>/api with its own key.
			offers = append(offers, IndexerOffer{
				Name:       r.Name,
				URL:        c.base + "/" + strconv.Itoa(r.ID),
				APIKey:     c.apiKey,
				Categories: []int{audiobookCategory},
			})
			continue
		}
		if r.Implementation != "Newznab" {
			continue
		}
		// baseUrl + apiPath, minus the trailing /api the provider re-appends.
		url := strings.TrimSuffix(r.stringField("baseUrl")+r.stringField("apiPath"), "/api")
		key := r.stringField("apiKey")
		needsKey := isMasked(key)
		if needsKey {
			key = "" // never offer the mask as a value
		}
		offers = append(offers, IndexerOffer{
			Name:       r.Name,
			URL:        url,
			APIKey:     key,
			Categories: []int{audiobookCategory}, // Yorkie searches audiobooks, not the service's categories
			NeedsKey:   needsKey,
		})
	}
	return offers, nil
}

// DownloadClients returns the qBittorrent and SABnzbd clients the service
// configures. Prowlarr has none.
func (c *Client) DownloadClients(ctx context.Context) ([]ClientOffer, error) {
	if c.kind == Prowlarr {
		return nil, errors.New("Prowlarr has no download clients to import")
	}
	resources, err := c.get(ctx, "api/v3/downloadclient")
	if err != nil {
		return nil, err
	}
	var offers []ClientOffer
	for _, r := range resources {
		var kind string
		switch r.Implementation {
		case "QBittorrent":
			kind = "qbittorrent"
		case "Sabnzbd":
			kind = "sabnzbd"
		default:
			continue
		}
		scheme := "http"
		if r.boolField("useSsl") {
			scheme = "https"
		}
		url := fmt.Sprintf("%s://%s:%d%s", scheme, r.stringField("host"), r.intField("port"), r.stringField("urlBase"))
		username := r.stringField("username")
		password := r.stringField("password")
		apiKey := r.stringField("apiKey")
		offer := ClientOffer{
			Kind:     kind,
			Name:     r.Name,
			URL:      url,
			Username: username,
			Password: clearSecret(password),
			APIKey:   clearSecret(apiKey),
		}
		// The secrets a client needs: SABnzbd authenticates with its API key,
		// and a configured username means a password must come with it.
		if (kind == "sabnzbd" && isMasked(apiKey)) || (username != "" && isMasked(password)) {
			offer.NeedsSecret = true
		}
		offers = append(offers, offer)
	}
	return offers, nil
}

// isMasked reports whether a secret came back absent or masked, so it still
// needs entering.
func isMasked(v string) bool {
	return v == "" || v == mask
}

// clearSecret keeps a real secret and drops an empty or masked value.
func clearSecret(v string) string {
	if isMasked(v) {
		return ""
	}
	return v
}

// get reads and decodes one JSON array endpoint of the service.
func (c *Client) get(ctx context.Context, reference string) ([]resource, error) {
	req, err := c.http.Request(ctx, http.MethodGet, reference, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", c.apiKey)
	data, err := c.http.Read(req, maxResponse)
	if err != nil {
		return nil, c.serviceError(err)
	}
	var resources []resource
	if err := json.Unmarshal(data, &resources); err != nil {
		// The body may hold anything, including nothing worth showing.
		return nil, fmt.Errorf("unexpected response from %s", c.kind)
	}
	return resources, nil
}

// serviceError maps httpx sentinels to short guidance. It never carries a
// response body, a URL, or the API key.
func (c *Client) serviceError(err error) error {
	switch {
	case errors.Is(err, httpx.ErrUnauthorized):
		return errors.New("unauthorised (check the API key)")
	case errors.Is(err, httpx.ErrNotFound):
		return fmt.Errorf("not found (check the URL and that this is %s)", c.kind)
	default:
		return err // the sentinel's own text
	}
}

// Slug turns a service-side name into a valid, unique indexer name:
// lower-case [a-z0-9-], at most 32 characters, never a built-in source name.
// Clashes get "-2", "-3", ... appended, cutting the base to stay within 32.
func Slug(name string, taken []string) string {
	base := slugBase(name)
	if !slugClash(base, taken) {
		return base
	}
	for n := 2; ; n++ {
		suffix := "-" + strconv.Itoa(n)
		head := base
		if len(head)+len(suffix) > 32 {
			head = strings.Trim(head[:32-len(suffix)], "-")
		}
		if candidate := head + suffix; !slugClash(candidate, taken) {
			return candidate
		}
	}
}

// slugClash reports a name Settings could not save: taken or a built-in.
func slugClash(name string, taken []string) bool {
	return name == "audiobookbay" || name == "abooklink" || name == "nzbking" || name == "easynews" || slices.Contains(taken, name)
}

// slugBase normalises a display name to the indexer-name shape config checks.
func slugBase(name string) string {
	var b strings.Builder
	pendingDash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingDash && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingDash = false
			b.WriteRune(r)
		} else {
			pendingDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 32 {
		slug = strings.Trim(slug[:32], "-")
	}
	if slug == "" {
		return "indexer"
	}
	return slug
}
