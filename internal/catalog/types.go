package catalog

import (
	"net/url"
	"strings"
	"time"
)

// IndexerDetailsLink returns a public HTTP(S) link suitable for history and
// display. A removed indexer has no known key, so still reject auth parameters.
func IndexerDetailsLink(raw, key string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ""
	}
	for name := range query {
		switch strings.ToLower(name) {
		case "apikey", "api_key", "api-key", "token", "password":
			return ""
		}
	}
	u.Fragment, u.RawFragment = "", ""
	link := u.String()
	if key != "" {
		decodedQuery, _ := url.QueryUnescape(u.RawQuery) // ParseQuery checked the encoding.
		if strings.Contains(link, key) || strings.Contains(u.Path, key) || strings.Contains(decodedQuery, key) {
			return ""
		}
	}
	return link
}

type Identity struct {
	Source   string `json:"source"`
	SourceID string `json:"source_id"`
}

func (id Identity) Key() string { return id.Source + ":" + id.SourceID }

type Kind string

const (
	KindTorrent Kind = "torrent"
	KindNZB     Kind = "nzb"
)

type Category string

const (
	History         Category = "history"
	Lecture         Category = "lecture"
	SciFi           Category = "sci-fi"
	PostApocalyptic Category = "postapocalyptic"
	Political       Category = "political"
	Science         Category = "science"
	Philosophy      Category = "philosophy"
	GeneralFiction  Category = "general-fiction"
	ActionAdventure Category = "action-adventure"
)

type Entry struct {
	Identity
	Kind             Kind       `json:"kind"`
	Title            string     `json:"title"`
	Author           string     `json:"author,omitempty"`
	Narrator         string     `json:"narrator,omitempty"`
	Description      string     `json:"description,omitempty"`
	CoverURL         string     `json:"cover_url,omitempty"`
	SourceURL        string     `json:"source_url,omitempty"`
	Categories       []Category `json:"categories"`
	Format           string     `json:"format,omitempty"`
	SizeBytes        int64      `json:"size_bytes,omitempty"`
	PublishedAt      *time.Time `json:"published_at,omitempty"`
	UpdatedAt        *time.Time `json:"updated_at,omitempty"`
	FirstSeenAt      time.Time  `json:"first_seen_at"`
	LastSeenAt       time.Time  `json:"last_seen_at"`
	SeenAt           *time.Time `json:"seen_at,omitempty"`
	DownloadedAt     *time.Time `json:"downloaded_at,omitempty"`
	DetailsFetchedAt *time.Time `json:"details_fetched_at,omitempty"`
}

func (e Entry) IsNew() bool { return e.SeenAt == nil }

var flatten = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// Flatten neutralises scraped text at the catalog boundary: control
// characters become spaces, and single-line fields lose their line breaks.
// Only the description keeps newlines.
func (e Entry) Flatten() Entry {
	for _, field := range []*string{&e.Title, &e.Author, &e.Narrator, &e.Format, &e.SourceURL, &e.CoverURL} {
		*field = strings.TrimSpace(flatten.Replace(CleanText(*field, 2048)))
	}
	e.Description = CleanText(e.Description, 8000)
	return e
}
