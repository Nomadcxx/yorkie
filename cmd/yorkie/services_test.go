package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/store"
	"github.com/Nomadcxx/yorkie/internal/tui"
)

func TestBuildCleansSavedIndexerLinks(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const key = "fixture+/key"
	const public = "https://indexer.example/details?guid=42"
	tests := []struct {
		source, id, original, want string
	}{
		{"demo", "1", public + "&" + url.Values{"credentials": {key}}.Encode(), ""},
		{"removed", "2", public + "&apikey=fixture", ""},
		{"demo", "3", public, public},
		{"audiobookbay", "4", "https://audiobookbay.example/abss/4/", "https://audiobookbay.example/abss/4/"},
	}
	for _, test := range tests {
		id := catalog.Identity{Source: test.source, SourceID: test.id}
		if err := db.UpsertSummary(ctx, catalog.Entry{Identity: id, Title: "Book", Kind: catalog.KindNZB, SourceURL: test.original}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.Indexers = []config.Indexer{{Name: "demo", URL: "https://indexer.example", APIKey: key}}
	if _, err := build(ctx, cfg, db); err != nil {
		t.Fatal(err)
	}
	for _, test := range tests {
		entry, err := db.Entry(ctx, catalog.Identity{Source: test.source, SourceID: test.id})
		if err != nil || entry.SourceURL != test.want {
			t.Errorf("stored link for %s:%s has unexpected contents: %v", test.source, test.id, err)
		}
	}
}

const capsXML = `<?xml version="1.0" encoding="UTF-8"?>
<caps><categories><category id="3000" name="Audio"><subcat id="3030" name="Audiobook"/><subcat id="3040" name="Music"/></category></categories></caps>`

const emptyRSS = `<?xml version="1.0" encoding="UTF-8"?><rss><channel></channel></rss>`

// fakeIndexer is a Newznab API that lists caps and searches one category
// list. It 404s searches for "history" and wrong category lists, so a health
// check that still searched instead of reading caps, or a provider that
// ignored its configured categories, fails the checks and discovery below.
func fakeIndexer(t *testing.T, key, wantCat string) (*httptest.Server, *string) {
	var cat string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("apikey") != key:
			fmt.Fprint(w, `<?xml version="1.0"?><error code="100" description="Incorrect user credentials"/>`)
		case q.Get("t") == "caps":
			fmt.Fprint(w, capsXML)
		case q.Get("t") == "search" && q.Get("cat") == wantCat && q.Get("q") != "history":
			cat = q.Get("cat")
			fmt.Fprint(w, emptyRSS)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &cat
}

// Every configured indexer becomes a catalog source with its own health
// check, searching exactly the categories configured for it.
func TestServicesBuildEveryIndexer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home")) // the home directory on Windows
	aSrv, aCat := fakeIndexer(t, "KEY-A", "3030")
	bSrv, bCat := fakeIndexer(t, "KEY-B", "3030,3040")
	cfg := &config.Config{
		DatabasePath: filepath.Join(dir, "yorkie.db"),
		Indexers: []config.Indexer{
			{Name: "a", Label: "A Indexer", URL: aSrv.URL, APIKey: "KEY-A", Categories: []int{3030}},
			{Name: "b", Label: "B Indexer", URL: bSrv.URL, APIKey: "KEY-B", Categories: []int{3030, 3040}},
		},
	}
	ctx := context.Background()
	svc, err := services(ctx, cfg)
	if svc.DB != nil {
		defer svc.DB.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	var checks []string
	for _, c := range svc.Checks {
		checks = append(checks, c.Name)
	}
	if !slices.Contains(checks, "a") || !slices.Contains(checks, "b") {
		t.Fatalf("checks = %v", checks)
	}
	for _, c := range svc.Checks {
		if c.Name != "a" && c.Name != "b" {
			continue
		}
		if err := c.Run(ctx); err != nil {
			t.Errorf("check %s = %v", c.Name, err)
		}
	}
	d, err := svc.Catalog.Discover(ctx, "dune", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		status, ok := d.Sources[name]
		if !ok || status.Error != "" {
			t.Errorf("source %s = %+v, present = %v", name, status, ok)
		}
	}
	if *aCat != "3030" || *bCat != "3030,3040" {
		t.Fatalf("search cats = %q and %q", *aCat, *bCat)
	}
}

// Built-in sources keep their names, tags and colours; indexers take their
// labels, known short tags, and palette colours that no other source uses.
func TestSourceInfos(t *testing.T) {
	cfg := &config.Config{
		BayURL: "https://bay.example",
		Indexers: []config.Indexer{
			{Name: "plain", Label: "Plain Indexer", URL: "https://p.example", APIKey: "K", Categories: []int{3030}},
			{Name: "althub", Label: "AltHUB", URL: "https://a.example", APIKey: "K", Categories: []int{3030}, Colour: "185"},
			{Name: "off", Label: "Off", URL: "", APIKey: ""},
			{Name: "myidx", Label: "My Indexer", URL: "https://m.example", APIKey: "K", Categories: []int{3030}},
		},
	}
	want := []tui.SourceInfo{
		{Name: "audiobookbay", Label: "AudioBookBay", Short: "ABB", Colour: "215"},
		{Name: "plain", Label: "Plain Indexer", Short: "Plain ", Colour: "211"},
		{Name: "althub", Label: "AltHUB", Short: "altHUB", Colour: "185"},
		{Name: "myidx", Label: "My Indexer", Short: "My Ind", Colour: "117"},
	}
	got := sourceInfos(cfg)
	if !slices.Equal(got, want) {
		t.Fatalf("sourceInfos = %+v, want %+v", got, want)
	}
}

// theme.sources colours the built-ins and indexers without a colour of their
// own; an indexer's colour key still wins over the theme, and every resolved
// colour stays out of the rotation for the rest.
func TestSourceInfosHonoursThemeSources(t *testing.T) {
	cfg := &config.Config{
		BayURL:      "https://bay.example",
		AbookURL:    "https://abook.example",
		AbookAPIKey: "abook_TEST",
		Theme: config.Theme{Sources: map[string]config.Colour{
			"audiobookbay": "200",
			"themed":       "190",
			"own":          "191",
			"rot":          "149",
		}},
		Indexers: []config.Indexer{
			{Name: "themed", Label: "Themed", URL: "https://t.example", APIKey: "K", Categories: []int{3030}},
			{Name: "own", Label: "Own", URL: "https://o.example", APIKey: "K", Categories: []int{3030}, Colour: "140"},
			{Name: "rot", Label: "Rot", URL: "https://r.example", APIKey: "K", Categories: []int{3030}},
			{Name: "bare", Label: "Bare", URL: "https://b.example", APIKey: "K", Categories: []int{3030}},
		},
	}
	want := []tui.SourceInfo{
		{Name: "audiobookbay", Label: "AudioBookBay", Short: "ABB", Colour: "200"},
		{Name: "abooklink", Label: "abook.link", Short: "abook", Colour: "111"},
		{Name: "themed", Label: "Themed", Short: "Themed", Colour: "190"},
		{Name: "own", Label: "Own", Short: "Own", Colour: "140"},
		{Name: "rot", Label: "Rot", Short: "Rot", Colour: "149"},
		{Name: "bare", Label: "Bare", Short: "Bare", Colour: "117"},
	}
	got := sourceInfos(cfg)
	if !slices.Equal(got, want) {
		t.Fatalf("sourceInfos = %+v, want %+v", got, want)
	}
}

func TestAbooklinkNeedsAPIKeyToEnable(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ixSrv, _ := fakeIndexer(t, "KEY-A", "3030")
	cfg := &config.Config{
		AbookURL: "https://abook.example/book/",
		Indexers: []config.Indexer{
			{Name: "a", Label: "A Indexer", URL: ixSrv.URL, APIKey: "KEY-A", Categories: []int{3030}},
		},
	}

	for _, info := range sourceInfos(cfg) {
		if info.Name == "abooklink" {
			t.Fatalf("sourceInfos included abooklink without an API key: %+v", sourceInfos(cfg))
		}
	}
	svc, err := build(ctx, cfg, db)
	if err != nil {
		t.Fatalf("build without abooklink key = %v", err)
	}
	for _, c := range svc.Checks {
		if c.Name == "abooklink" {
			t.Fatalf("build added abooklink check without an API key")
		}
	}
	d, err := svc.Catalog.Discover(ctx, "dune", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Sources["abooklink"]; ok {
		t.Fatalf("catalog included abooklink without an API key: %+v", d.Sources)
	}

	cfg.AbookAPIKey = "abook_TEST"
	foundInfo := false
	for _, info := range sourceInfos(cfg) {
		if info.Name == "abooklink" {
			foundInfo = true
		}
	}
	if !foundInfo {
		t.Fatalf("sourceInfos omitted abooklink when URL and key are set: %+v", sourceInfos(cfg))
	}
	svc, err = build(ctx, cfg, db)
	if err != nil {
		t.Fatalf("build with abooklink key = %v", err)
	}
	foundCheck := false
	for _, c := range svc.Checks {
		if c.Name == "abooklink" {
			foundCheck = true
		}
	}
	if !foundCheck {
		t.Fatalf("build omitted abooklink check when URL and key are set")
	}
}
