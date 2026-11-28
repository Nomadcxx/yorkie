package arrimport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

// fixture serves a testdata file at a fixed path, echoing back the request the
// client made so tests can assert the API key travelled as a header only.
type fixture struct {
	path string
	body string
	seen *http.Request
}

func newFixture(t *testing.T, path, file string) *fixture {
	t.Helper()
	body, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{path: path, body: string(body)}
}

func (f *fixture) handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != f.path {
		http.NotFound(w, r)
		return
	}
	f.seen = r
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(f.body))
}

// indexerNames and clientNames label offers in failure output without printing
// the key or secret fields they carry.
func indexerNames(offers []IndexerOffer) []string {
	names := make([]string, len(offers))
	for i, o := range offers {
		names[i] = o.Name
	}
	return names
}

func clientNames(offers []ClientOffer) []string {
	names := make([]string, len(offers))
	for i, o := range offers {
		names[i] = o.Name
	}
	return names
}

func TestProwlarrOffersUsenetAudiobookIndexers(t *testing.T) {
	const key = "PROWLARR-KEY-9F3A"
	f := newFixture(t, "/api/v1/indexer", "prowlarr_indexer.json")
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	defer srv.Close()

	c, err := New(Prowlarr, srv.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	offers, err := c.Indexers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.seen == nil || f.seen.Header.Get("X-Api-Key") != key {
		t.Fatalf("the *arr API key was not sent as the X-Api-Key header")
	}
	if f.seen != nil && strings.Contains(f.seen.URL.String(), key) {
		t.Fatalf("the API key leaked into the request URL")
	}
	// Only the enabled usenet indexer carrying category 3030 survives; the
	// torrent indexer and the usenet indexer without 3030 are dropped.
	if len(offers) != 1 {
		t.Fatalf("got %d offers, want 1: %v", len(offers), indexerNames(offers))
	}
	got := offers[0]
	if got.Name != "NZBgeek (Prowlarr)" {
		t.Errorf("Name = %q", got.Name)
	}
	// Prowlarr serves each indexer as a Newznab feed at <base>/<id>; the newznab
	// provider appends /api itself, so the offer stops at the id.
	if want := srv.URL + "/5"; got.URL != want {
		t.Errorf("URL = %q, want %q", got.URL, want)
	}
	// The offer authenticates with the Prowlarr key, never the provider's own.
	if got.APIKey != key {
		t.Errorf("APIKey is not the Prowlarr key")
	}
	if !slices.Equal(got.Categories, []int{3030}) {
		t.Errorf("Categories = %v, want [3030]", got.Categories)
	}
	if got.NeedsKey {
		t.Errorf("NeedsKey is true for a Prowlarr feed that already has a key")
	}
	if strings.Contains(got.APIKey, "PROVIDER-OWN-KEY") {
		t.Errorf("the provider's own field key was offered")
	}
}

func TestSonarrIndexersAndMaskedKeys(t *testing.T) {
	f := newFixture(t, "/api/v3/indexer", "sonarr_indexer.json")
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	defer srv.Close()

	c, err := New(Sonarr, srv.URL, "SONARR-KEY")
	if err != nil {
		t.Fatal(err)
	}
	offers, err := c.Indexers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The Fanzub implementation is not Newznab, so only two offers remain.
	if len(offers) != 2 {
		t.Fatalf("got %d offers, want 2: %v", len(offers), indexerNames(offers))
	}
	// URL = baseUrl + apiPath with the trailing /api removed, so the newznab
	// provider can re-append it.
	if got, want := offers[0].URL, "https://api.nzbgeek.info"; got != want {
		t.Errorf("offers[0].URL = %q, want %q", got, want)
	}
	if offers[0].APIKey != "REALNEWNZBKEY123" {
		t.Errorf("offers[0].APIKey does not match the fixture key")
	}
	if offers[0].NeedsKey {
		t.Errorf("offers[0].NeedsKey is true for a real key")
	}
	// A masked key means the key still needs entering; the mask is not offered.
	if !offers[1].NeedsKey {
		t.Errorf("offers[1].NeedsKey is false for a masked key")
	}
	if offers[1].APIKey != "" {
		t.Errorf("offers[1].APIKey is not empty for a masked key")
	}
	if got, want := offers[1].URL, "https://api.dognzb.co"; got != want {
		t.Errorf("offers[1].URL = %q, want %q", got, want)
	}
	if !slices.Equal(offers[1].Categories, []int{3030}) {
		t.Errorf("offers[1].Categories = %v, want [3030]", offers[1].Categories)
	}
}

func TestDownloadClientURLs(t *testing.T) {
	t.Run("Sonarr", func(t *testing.T) {
		f := newFixture(t, "/api/v3/downloadclient", "sonarr_downloadclient.json")
		srv := httptest.NewServer(http.HandlerFunc(f.handler))
		defer srv.Close()
		c, err := New(Sonarr, srv.URL, "SONARR-KEY")
		if err != nil {
			t.Fatal(err)
		}
		clients, err := c.DownloadClients(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		// Deluge is not importable; qBittorrent and SABnzbd remain.
		if len(clients) != 2 {
			t.Fatalf("got %d clients, want 2: %v", len(clients), clientNames(clients))
		}
		qb := clients[0]
		if qb.Kind != "qbittorrent" {
			t.Errorf("clients[0].Kind = %q, want qbittorrent", qb.Kind)
		}
		if got, want := qb.URL, "http://qbittorrent:8080/qb"; got != want {
			t.Errorf("clients[0].URL = %q, want %q", got, want)
		}
		if qb.Username != "yorkie" {
			t.Errorf("clients[0].Username = %q, want yorkie", qb.Username)
		}
		if !qb.NeedsSecret {
			t.Errorf("clients[0].NeedsSecret is false with an empty password and a username")
		}
		sab := clients[1]
		if sab.Kind != "sabnzbd" {
			t.Errorf("clients[1].Kind = %q, want sabnzbd", sab.Kind)
		}
		// The masked SABnzbd key means the key must be entered; the mask is not offered.
		if !sab.NeedsSecret {
			t.Errorf("clients[1].NeedsSecret is false for a masked key")
		}
		if sab.APIKey != "" {
			t.Errorf("clients[1].APIKey is not empty for a masked key")
		}
	})
	t.Run("Radarr", func(t *testing.T) {
		f := newFixture(t, "/api/v3/downloadclient", "radarr_downloadclient.json")
		srv := httptest.NewServer(http.HandlerFunc(f.handler))
		defer srv.Close()
		c, err := New(Radarr, srv.URL, "RADARR-KEY")
		if err != nil {
			t.Fatal(err)
		}
		clients, err := c.DownloadClients(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		// RTorrent is not importable; the secure SABnzbd and qBittorrent remain.
		if len(clients) != 2 {
			t.Fatalf("got %d clients, want 2: %v", len(clients), clientNames(clients))
		}
		sab := clients[0]
		if got, want := sab.URL, "https://sab:443/sab"; got != want {
			t.Errorf("SABnzbd URL = %q, want %q", got, want)
		}
		if sab.APIKey != "0123456789abcdef" {
			t.Errorf("SABnzbd APIKey does not match the fixture key")
		}
		if sab.NeedsSecret {
			t.Errorf("SABnzbd NeedsSecret is true for a real key")
		}
		qb := clients[1]
		if got, want := qb.URL, "http://192.168.1.20:8080"; got != want {
			t.Errorf("qBittorrent URL = %q, want %q", got, want)
		}
		if !qb.NeedsSecret || qb.Password != "" {
			t.Errorf("masked qBittorrent password: NeedsSecret=%v, want true with an empty Password", qb.NeedsSecret)
		}
	})
}

func TestSlug(t *testing.T) {
	tests := []struct {
		name  string
		taken []string
		want  string
	}{
		{"NZBgeek (Prowlarr)", []string{"nzbgeek-prowlarr"}, "nzbgeek-prowlarr-2"},
		{"abooklink", nil, "abooklink-2"},
		{"audiobookbay", nil, "audiobookbay-2"},
		{"  NZB Indexer!!  ", nil, "nzb-indexer"},
		{"Dots.And.Dashes---", nil, "dots-and-dashes"},
		{"", nil, "indexer"},
		{"***", nil, "indexer"},
		{"nzbgeek", []string{"nzbgeek", "nzbgeek-2"}, "nzbgeek-3"},
		{"The Quick Brown Fox Jumps Over 32 Characters", nil, "the-quick-brown-fox-jumps-over-3"},
		{"UPPER", []string{"upper"}, "upper-2"},
		// A clash on a full 32-character base cuts the base so the whole stays within 32.
		{"abcdefghijklm-112233445566778890", []string{"abcdefghijklm-112233445566778890"}, "abcdefghijklm-1122334455667788-2"},
	}
	for _, tt := range tests {
		if got := Slug(tt.name, tt.taken); got != tt.want {
			t.Errorf("Slug(%q, %v) = %q, want %q", tt.name, tt.taken, got, tt.want)
		}
	}
}

func TestImportErrorsHideKey(t *testing.T) {
	const key = "SECRET-KEY-4B7C"
	// A 401 whose body echoes the key: the error must say "unauthorised" and
	// must never repeat the key or the response body.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("bad key " + key))
	}))
	defer srv.Close()
	c, err := New(Prowlarr, srv.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Indexers(context.Background())
	if err == nil {
		t.Fatal("a 401 produced no error")
	}
	if !strings.Contains(err.Error(), "unauthorised") {
		t.Errorf("error = %q, want it to mention unauthorised", err)
	}
	if strings.Contains(err.Error(), key) {
		t.Errorf("error leaks the API key: %q", err)
	}

	// A 404 names the kind so the user can check the URL, but still hides the key.
	notFound := httptest.NewServer(http.NotFoundHandler())
	defer notFound.Close()
	nf, err := New(Sonarr, notFound.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	_, err = nf.DownloadClients(context.Background())
	if err == nil {
		t.Fatal("a 404 produced no error")
	}
	if !strings.Contains(err.Error(), "not found") || !strings.Contains(err.Error(), "sonarr") {
		t.Errorf("error = %q, want it to mention not found and sonarr", err)
	}
	if strings.Contains(err.Error(), key) {
		t.Errorf("error leaks the API key: %q", err)
	}
}

func TestUnexpectedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not json</html>"))
	}))
	defer srv.Close()
	c, err := New(Radarr, srv.URL, "KEY")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Indexers(context.Background()); err == nil || !strings.Contains(err.Error(), "unexpected response") {
		t.Errorf("got %v, want an unexpected response error", err)
	}
}

func TestNewValidation(t *testing.T) {
	if _, err := New(Prowlarr, "http://host:9696", ""); err == nil {
		t.Errorf("New accepted an empty API key")
	}
	for _, bad := range []string{"", "ftp://host", "http://user:pass@host", "http://host/?q=1", "http://host/#frag"} {
		if _, err := New(Sonarr, bad, "KEY"); err == nil {
			t.Errorf("New accepted base URL %q", bad)
		}
	}
	// A base path is allowed and preserved for building Prowlarr feed URLs.
	if _, err := New(Prowlarr, "http://host:9696/prowlarr", "KEY"); err != nil {
		t.Errorf("New rejected a valid base URL with a path: %v", err)
	}
}

func TestProwlarrHasNoDownloadClients(t *testing.T) {
	c, err := New(Prowlarr, "http://host:9696", "KEY")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.DownloadClients(context.Background()); err == nil || err.Error() != "Prowlarr has no download clients to import" {
		t.Errorf("got %v, want the no-download-clients error", err)
	}
}
