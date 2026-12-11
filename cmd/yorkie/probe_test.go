package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/source/newznab"
	"github.com/Nomadcxx/yorkie/internal/tui"
)

// fakeQBittorrent answers the three endpoints a health check reads.
func fakeQBittorrent(t *testing.T, hits *int) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		switch r.URL.Path {
		case "/api/v2/app/version":
			fmt.Fprint(w, "v4.6.4")
		case "/api/v2/app/webapiVersion":
			fmt.Fprint(w, "2.11.4")
		case "/api/v2/torrents/categories":
			fmt.Fprint(w, `{"AUDIOBOOK":{"name":"AUDIOBOOK"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fakeSABnzbd answers the two endpoints a health check reads.
func fakeSABnzbd(t *testing.T, hits *int) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		switch r.URL.Query().Get("mode") {
		case "version":
			fmt.Fprint(w, `{"version":"3.1.0"}`)
		case "get_cats":
			fmt.Fprint(w, `{"categories":["audio"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// probe runs only the named target's own check, reports unknown targets and
// unconfigured services, and reads an indexer's health from its caps.
func TestProbeRunsTheTargetCheck(t *testing.T) {
	ctx := context.Background()
	var qbitHits, sabHits int
	qbit := fakeQBittorrent(t, &qbitHits)
	sab := fakeSABnzbd(t, &sabHits)
	cfg := &config.Config{
		QBittorrentURL:      qbit.URL,
		QBittorrentCategory: "AUDIOBOOK",
		SABnzbdURL:          sab.URL,
		SABnzbdAPIKey:       "sab-probe-key",
		SABnzbdCategory:     "audio",
	}
	if err := probe(ctx, cfg, "qbittorrent"); err != nil {
		t.Fatalf("probe qbittorrent = %v", err)
	}
	if qbitHits == 0 || sabHits != 0 {
		t.Fatalf("probe hit qBittorrent %d times, SABnzbd %d times", qbitHits, sabHits)
	}

	qbitHits = 0
	if err := probe(ctx, cfg, "sabnzbd"); err != nil {
		t.Fatalf("probe sabnzbd = %v", err)
	}
	if sabHits == 0 || qbitHits != 0 {
		t.Fatalf("probe hit qBittorrent %d times, SABnzbd %d times", qbitHits, sabHits)
	}

	ixSrv, _ := fakeIndexer(t, "IDX-KEY", "3030")
	cfg.Indexers = []config.Indexer{
		{Name: "probe", Label: "Probe Indexer", URL: ixSrv.URL, APIKey: "IDX-KEY", Categories: []int{3030}},
	}
	if err := probe(ctx, cfg, "indexer:probe"); err != nil {
		t.Errorf("probe indexer:probe = %v", err)
	}

	if err := probe(ctx, cfg, "glances"); err == nil || err.Error() != `unknown service "glances"` {
		t.Errorf("unknown target = %v", err)
	}
	if err := probe(ctx, cfg, "indexer:nope"); err == nil || err.Error() != `unknown service "indexer:nope"` {
		t.Errorf("unknown indexer = %v", err)
	}

	bare := &config.Config{}
	for target, want := range map[string]string{
		"sabnzbd":        "SABnzbd is not configured",
		"qbittorrent":    "qBittorrent is not configured",
		"audiobookshelf": "Audiobookshelf is not configured",
		"audiobookbay":   "AudioBookBay is not configured",
		"abooklink":      "Abooklink is not configured",
	} {
		if err := probe(ctx, bare, target); err == nil || err.Error() != want {
			t.Errorf("probe %s = %v, want %q", target, err, want)
		}
	}
}

// The settings screen needs the indexer's own error type to offer the
// categories it does list, so probe must not re-wrap it.
func TestProbeIndexerKeepsCategoryError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			fmt.Fprint(w, `<?xml version="1.0"?><caps><categories>`+
				`<category id="2000" name="Music"><subcat id="2030" name="Rock"/></category>`+
				`</categories></caps>`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	cfg := &config.Config{Indexers: []config.Indexer{
		{Name: "pod", Label: "Podcasts", URL: srv.URL, APIKey: "K", Categories: []int{3030}},
	}}
	err := probe(context.Background(), cfg, "indexer:pod")
	var missing *newznab.MissingCategoryError
	if !errors.As(err, &missing) {
		t.Fatalf("probe = %v, want a MissingCategoryError", err)
	}
	if missing.Found[2030] != "Rock" {
		t.Errorf("Found = %v, want the listed categories", missing.Found)
	}
}

// A hostile service echoes its own credentials in error bodies. Probe errors
// are shown verbatim on the settings screen, so they must never carry them.
func TestProbeErrorsHideSecrets(t *testing.T) {
	ctx := context.Background()
	sabKey := "sab-secret-4z1"
	qbitPass := "qbit-secret-7x2"
	ixKey := "idx-secret-2m8"

	sab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, "invalid apikey %s", r.URL.Query().Get("apikey"))
	}))
	defer sab.Close()
	qbit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		// Echo the login password back so a client that copies response
		// bodies into its errors fails the assertions below.
		fmt.Fprintf(w, "login required for %s", r.FormValue("password"))
	}))
	defer qbit.Close()
	ix := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, "query rejected: apikey=%s", r.URL.Query().Get("apikey"))
	}))
	defer ix.Close()

	cfg := &config.Config{
		SABnzbdURL:          sab.URL,
		SABnzbdAPIKey:       sabKey,
		SABnzbdCategory:     "audio",
		QBittorrentURL:      qbit.URL,
		QBittorrentUsername: "admin",
		QBittorrentPassword: qbitPass,
		QBittorrentCategory: "AUDIOBOOK",
		Indexers: []config.Indexer{
			{Name: "leak", URL: ix.URL, APIKey: ixKey, Categories: []int{3030}},
		},
	}
	for _, target := range []string{"sabnzbd", "qbittorrent", "indexer:leak"} {
		err := probe(ctx, cfg, target)
		if err == nil {
			t.Fatalf("probe %s = nil, want a failure", target)
		}
		for _, secret := range []string{sabKey, qbitPass, ixKey} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("probe %s error leaks %q: %v", target, secret, err)
			}
		}
	}
}

// A refused connection wraps the full request URL — query parameters
// included — into the standard error, and SABnzbd and indexers both carry
// the API key there. Probing a closed port must not show the key either.
func TestProbeTransportErrorsHideSecrets(t *testing.T) {
	ctx := context.Background()
	sabKey := "sab-secret-9k4"
	ixKey := "idx-secret-5t7"

	sab := httptest.NewServer(http.NotFoundHandler())
	sabURL := sab.URL
	sab.Close()
	ix := httptest.NewServer(http.NotFoundHandler())
	ixURL := ix.URL
	ix.Close()

	cfg := &config.Config{
		SABnzbdURL:      sabURL,
		SABnzbdAPIKey:   sabKey,
		SABnzbdCategory: "audio",
		Indexers: []config.Indexer{
			{Name: "shut", URL: ixURL, APIKey: ixKey, Categories: []int{3030}},
		},
	}
	for _, target := range []string{"sabnzbd", "indexer:shut"} {
		err := probe(ctx, cfg, target)
		if err == nil {
			t.Fatalf("probe %s at a closed port = nil, want a failure", target)
		}
		for _, secret := range []string{sabKey, ixKey} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("probe %s error leaks %q: %v", target, secret, err)
			}
		}
	}
}

// Rebuild re-creates the runtime against the database the app already has.
// A second handle to the same file would be a different connection, so the
// rebuilt services must fail exactly when the original handle is closed.
func TestRebuildKeepsDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home")) // the home directory on Windows
	ctx := context.Background()

	aSrv, _ := fakeIndexer(t, "KEY-A", "3030")
	bSrv, _ := fakeIndexer(t, "KEY-B", "3030,3040")
	dbPath := filepath.Join(dir, "yorkie.db")
	cfg := &config.Config{
		DatabasePath: dbPath,
		Indexers: []config.Indexer{
			{Name: "a", Label: "A Indexer", URL: aSrv.URL, APIKey: "KEY-A", Categories: []int{3030}},
		},
	}
	svc, err := services(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	cfg2 := &config.Config{
		DatabasePath: dbPath,
		Indexers: []config.Indexer{
			{Name: "a", Label: "A Indexer", URL: aSrv.URL, APIKey: "KEY-A", Categories: []int{3030}},
			{Name: "b", Label: "B Indexer", URL: bSrv.URL, APIKey: "KEY-B", Categories: []int{3030, 3040}},
		},
	}
	out, err := rebuildOn(svc.DB, tui.Services{})(ctx, cfg2)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rebuild == nil {
		t.Error("rebuilt services cannot rebuild again")
	}
	if len(out.Sources) != 2 {
		t.Errorf("rebuilt Sources = %+v, want both indexers", out.Sources)
	}
	d, err := out.Catalog.Discover(ctx, "dune", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status, ok := d.Sources["b"]; !ok || status.Error != "" {
		t.Errorf("rebuilt catalog source b = %+v, present = %v", status, ok)
	}

	svc.DB.Close()
	if _, err := out.Catalog.Statuses(ctx); err == nil {
		t.Error("the rebuilt catalog reads a database the application did not open")
	}
}

// Saving from an --env-file configuration must write a proper config.toml to
// the default location and leave the environment file alone, without
// normalising the draft the settings screen still holds.
func TestSaveSettingsWritesDefaultPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home")) // the home directory on Windows

	env := filepath.Join(dir, ".env")
	before := "SABNZBD_URL=http://localhost:9999\nSABNZBD_API_KEY=env-secret-9\n"
	if err := os.WriteFile(env, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadEnv(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != env {
		t.Fatalf("LoadEnv Path = %q, want the env file", cfg.Path)
	}

	draft := *cfg
	draft.QBittorrentCategory = ""
	draft.Indexers = []config.Indexer{
		{Name: "podcasts", Label: "Podcasts", URL: "https://pod.example/api", APIKey: "pod-key", Colour: "185"},
	}
	if err := saveSettings(true)(&draft); err != nil {
		t.Fatal(err)
	}

	target, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("the save did not write %s: %v", target, err)
	}
	if !strings.Contains(string(data), "podcasts") {
		t.Errorf("the saved config lacks the new indexer:\n%s", data)
	}
	after, err := os.ReadFile(env)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Errorf("the .env file changed:\n%s", after)
	}
	if draft.QBittorrentCategory != "" {
		t.Errorf("Save filled the draft's category in place: %q", draft.QBittorrentCategory)
	}
	if draft.Indexers[0].Categories != nil {
		t.Errorf("Save filled the draft's indexer categories in place: %v", draft.Indexers[0].Categories)
	}
	if _, ok := draft.Theme.Sources["podcasts"]; ok {
		t.Error("Save coloured the draft's theme in place")
	}
}

// Saving a normally loaded config writes the file it came from.
func TestSaveSettingsWritesLoadedPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home")) // the home directory on Windows

	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	draft := *cfg
	draft.QBittorrentCategory = ""
	draft.SABnzbdURL = "http://localhost:9999"
	draft.SABnzbdAPIKey = "loaded-key"
	if err := saveSettings(false)(&draft); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cfg.Path)
	if err != nil {
		t.Fatalf("the save did not write %s: %v", cfg.Path, err)
	}
	if !strings.Contains(string(data), "localhost:9999") {
		t.Errorf("the saved config lacks the edit:\n%s", data)
	}
	if draft.QBittorrentCategory != "" {
		t.Errorf("Save filled the draft's category in place: %q", draft.QBittorrentCategory)
	}
}

func TestProbeAbooklinkCapabilities(t *testing.T) {
	ctx := context.Background()
	const key = "abook_probe_secret_9k1"

	t.Run("missing api key", func(t *testing.T) {
		cfg := &config.Config{AbookURL: "https://abook.link/book/"}
		err := probe(ctx, cfg, "abooklink")
		if err == nil || err.Error() != "Abooklink needs an API key" {
			t.Fatalf("probe = %v, want %q", err, "Abooklink needs an API key")
		}
	})

	t.Run("bad prefix hides key", func(t *testing.T) {
		cfg := &config.Config{AbookURL: "https://abook.link/", AbookAPIKey: "bad-secret-value"}
		err := probe(ctx, cfg, "abooklink")
		if err == nil || strings.Contains(err.Error(), "bad-secret-value") {
			t.Fatalf("probe = %v", err)
		}
	})

	var status int
	var body string
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/abook/v1/capabilities" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	cfg := &config.Config{AbookURL: srv.URL + "/book/", AbookAPIKey: key}

	t.Run("search only scope refused", func(t *testing.T) {
		status = http.StatusOK
		body = `{"scopes":["catalogue:read"]}`
		err := probe(ctx, cfg, "abooklink")
		want := `abook.link key can search but cannot unlock; make a "Look up and unlock" key`
		if err == nil || err.Error() != want {
			t.Fatalf("probe = %v, want %q", err, want)
		}
		if gotAuth != "Bearer "+key {
			t.Errorf("Authorization = %q", gotAuth)
		}
		if strings.Contains(err.Error(), key) {
			t.Errorf("probe error leaked key: %v", err)
		}
	})

	t.Run("search and unlock scopes pass", func(t *testing.T) {
		status = http.StatusOK
		body = `{"scopes":["catalogue:read","releases:unlock"]}`
		if err := probe(ctx, cfg, "abooklink"); err != nil {
			t.Fatalf("probe = %v, want nil", err)
		}
	})

	t.Run("unauthorized hides key", func(t *testing.T) {
		status = http.StatusUnauthorized
		body = fmt.Sprintf(`{"error":{"code":"invalid_key","message":"rejected %s"}}`, key)
		err := probe(ctx, cfg, "abooklink")
		want := "abook.link key is invalid, expired or revoked"
		if err == nil || err.Error() != want {
			t.Fatalf("probe = %v, want %q", err, want)
		}
		if strings.Contains(err.Error(), key) {
			t.Errorf("probe error leaked key: %v", err)
		}
	})
}
