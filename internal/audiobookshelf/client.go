package audiobookshelf

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/httpx"
)

type Client struct {
	http      *httpx.Client
	key       string
	libraryID string
}

func New(endpoint, key, libraryID string) (*Client, error) {
	if key == "" {
		return nil, errors.New("Audiobookshelf requires an API key")
	}
	client, err := httpx.New(endpoint, nil)
	if err != nil {
		return nil, err
	}
	return &Client{http: client, key: key, libraryID: libraryID}, nil
}

// Find resolves the given server-side paths to library items with playable audio.
func (c *Client) Find(ctx context.Context, paths []string) (map[string]string, error) {
	matches := make(map[string]string)
	wanted := make(map[string]bool, len(paths))
	parents := make(map[string]bool)
	for _, p := range paths {
		if path.IsAbs(p) {
			p = path.Clean(p)
			wanted[p] = true
			for parent := path.Dir(p); parent != "/"; parent = path.Dir(parent) {
				parents[parent] = true
			}
		}
	}
	if len(wanted) == 0 {
		return matches, nil
	}
	id, err := c.bookLibrary(ctx)
	if err != nil {
		return nil, err
	}
	const pageSize = 200
	// ponytail: bound a full lookup to 20,000 items. For larger catalogs,
	// retain a paged path index between polls.
	for page := range 100 {
		query := url.Values{"minified": {"1"}, "limit": {strconv.Itoa(pageSize)}, "page": {strconv.Itoa(page)}, "sort": {"addedAt"}, "desc": {"1"}}
		var list struct {
			Total   *int `json:"total"`
			Results []struct {
				ID      string `json:"id"`
				Path    string `json:"path"`
				Missing *bool  `json:"isMissing"`
				Invalid *bool  `json:"isInvalid"`
				Media   struct {
					Tracks int `json:"numTracks"`
				} `json:"media"`
			} `json:"results"`
		}
		if err := c.get(ctx, "api/libraries/"+id+"/items?"+query.Encode(), &list); err != nil {
			return matches, err
		}
		if list.Results == nil || list.Total == nil || *list.Total < 0 {
			return matches, errors.New("Audiobookshelf returned an invalid item list")
		}
		for _, item := range list.Results {
			p := path.Clean(item.Path)
			if !validID(item.ID) || item.Missing == nil || *item.Missing || item.Invalid == nil || *item.Invalid || item.Media.Tracks <= 0 {
				continue
			}
			if wanted[p] {
				matches[p] = item.ID
				delete(wanted, p)
			}
			if parents[p] && len(wanted) != 0 {
				if err := c.matchTracks(ctx, item.ID, wanted, matches); err != nil {
					return matches, err
				}
			}
		}
		if len(wanted) == 0 || page*pageSize+len(list.Results) >= *list.Total {
			return matches, nil
		}
		if len(list.Results) != pageSize {
			return matches, errors.New("Audiobookshelf returned an incomplete item page")
		}
	}
	return matches, errors.New("Audiobookshelf item lookup reached its page limit")
}

// matchTracks verifies a downloader's file path against playable tracks.
func (c *Client) matchTracks(ctx context.Context, id string, wanted map[string]bool, matches map[string]string) error {
	var item struct {
		ID      string `json:"id"`
		Missing *bool  `json:"isMissing"`
		Invalid *bool  `json:"isInvalid"`
		Media   struct {
			Tracks []struct {
				Metadata struct {
					Path string `json:"path"`
				} `json:"metadata"`
			} `json:"tracks"`
		} `json:"media"`
	}
	if err := c.get(ctx, "api/items/"+id+"?expanded=1", &item); err != nil {
		return err
	}
	if item.ID != id || item.Missing == nil || *item.Missing || item.Invalid == nil || *item.Invalid {
		return nil
	}
	for _, track := range item.Media.Tracks {
		p := path.Clean(track.Metadata.Path)
		if wanted[p] {
			matches[p] = id
			delete(wanted, p)
		}
	}
	return nil
}

// Check confirms the API key reads the configured book library.
func (c *Client) Check(ctx context.Context) error {
	id, err := c.bookLibrary(ctx)
	if err != nil {
		return err
	}
	var library struct {
		ID string `json:"id"`
	}
	if err := c.get(ctx, "api/libraries/"+id, &library); err != nil {
		return err
	}
	if library.ID != id {
		return errors.New("Audiobookshelf did not return the book library")
	}
	return nil
}

func (c *Client) bookLibrary(ctx context.Context) (string, error) {
	if c.libraryID != "" {
		if !validID(c.libraryID) {
			return "", errors.New("invalid Audiobookshelf library ID")
		}
		return c.libraryID, nil
	}
	var list struct {
		Libraries []struct {
			ID        string `json:"id"`
			MediaType string `json:"mediaType"`
		} `json:"libraries"`
	}
	if err := c.get(ctx, "api/libraries", &list); err != nil {
		return "", err
	}
	var id string
	for _, library := range list.Libraries {
		if library.MediaType != "book" || !validID(library.ID) {
			continue
		}
		if id != "" {
			return "", errors.New("multiple Audiobookshelf book libraries: set library.audiobookshelf.library_id in config.toml, or in Settings → Library, to choose one (AUDIOBOOKSHELF_LIBRARY_ID works too)")
		}
		id = library.ID
	}
	if id == "" {
		return "", errors.New("no Audiobookshelf book library is accessible")
	}
	return id, nil
}

func (c *Client) get(ctx context.Context, ref string, value any) error {
	req, err := c.http.Request(ctx, http.MethodGet, ref, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	data, err := c.http.Read(req, 8<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return errors.New("Audiobookshelf returned invalid JSON")
	}
	return nil
}

func validID(id string) bool {
	return id != "" && len(id) <= 128 && strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) == -1
}
