package catalog_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/store"
)

type source struct {
	name   string
	broken bool
	opens  int
}

func (s *source) Name() string { return s.name }
func (s *source) Search(ctx context.Context, q string) ([]catalog.Entry, error) {
	return s.Latest(ctx, catalog.History)
}
func (s *source) Latest(_ context.Context, category catalog.Category) ([]catalog.Entry, error) {
	if s.broken {
		return nil, errors.New("source response contained a secret")
	}
	return []catalog.Entry{{Identity: catalog.Identity{Source: s.name, SourceID: "one"}, Title: "History", Kind: catalog.KindTorrent, Categories: []catalog.Category{category}}}, nil
}
func (s *source) Details(_ context.Context, e catalog.Entry) (catalog.Entry, error) {
	s.opens++
	e.Description = "Reviewed"
	return e, nil
}

func TestDiscoveryAndOpenPreserveLocalStateAcrossOutage(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ok, bad := &source{name: "bay"}, &source{name: "bad", broken: true}
	service := catalog.NewService(db, ok, bad)
	var updates int
	result, err := service.Discover(ctx, "", []catalog.Category{catalog.History}, func(catalog.Discovery) { updates++ })
	if err != nil || len(result.Entries) != 1 || result.Sources["bad"].Error == "" || updates < 2 {
		t.Fatalf("partial discovery = %+v, %v, updates %d", result, err, updates)
	}
	id := result.Entries[0].Identity
	for range 2 {
		entry, err := service.Open(ctx, id)
		if err != nil || entry.IsNew() || entry.Description != "Reviewed" {
			t.Fatalf("detail = %+v, %v", entry, err)
		}
	}
	ok.broken = true
	result, err = service.Discover(ctx, "", []catalog.Category{catalog.History}, nil)
	if err == nil || len(result.Entries) != 1 || result.Entries[0].IsNew() || ok.opens != 1 {
		t.Fatalf("cached discovery = %+v, %v, opens %d", result, err, ok.opens)
	}
}

func TestDiscoveryFlattensSingleLineFields(t *testing.T) {
	e := catalog.Entry{Identity: catalog.Identity{Source: "good", SourceID: "1"}, Kind: catalog.KindTorrent, Title: "Real\n• Fake", Author: "A\r\nB"}
	if got := e.Flatten(); strings.ContainsAny(got.Title+got.Author, "\r\n") {
		t.Fatalf("flattened = %q %q", got.Title, got.Author)
	}
}

// listingSource returns whichever ids it currently holds for any category.
type listingSource struct {
	ids    []string
	broken bool
}

func (s *listingSource) Name() string { return "bay" }
func (s *listingSource) Search(ctx context.Context, _ string) ([]catalog.Entry, error) {
	return s.Latest(ctx, catalog.History)
}
func (s *listingSource) Latest(_ context.Context, category catalog.Category) ([]catalog.Entry, error) {
	if s.broken {
		return nil, errors.New("offline")
	}
	var out []catalog.Entry
	for _, id := range s.ids {
		out = append(out, catalog.Entry{Identity: catalog.Identity{Source: "bay", SourceID: id}, Title: id, Kind: catalog.KindTorrent, Categories: []catalog.Category{category}})
	}
	return out, nil
}
func (s *listingSource) Details(_ context.Context, e catalog.Entry) (catalog.Entry, error) {
	return e, nil
}

// Listed is the category's latest successful listing, not every entry ever
// cached for it; searches and failed listings leave it alone.
func TestListedFollowsTheLatestListing(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src := &listingSource{ids: []string{"a", "b"}}
	service := catalog.NewService(db, src)
	listed := func() []string {
		entries, err := service.Listed(ctx, catalog.History)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range entries {
			ids = append(ids, e.SourceID)
		}
		slices.Sort(ids)
		return ids
	}
	if _, err := service.Discover(ctx, "", []catalog.Category{catalog.History}, nil); err != nil {
		t.Fatal(err)
	}
	src.ids = []string{"b", "c"}
	if _, err := service.Discover(ctx, "", []catalog.Category{catalog.History}, nil); err != nil {
		t.Fatal(err)
	}
	if got := listed(); !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("listed = %v, want the latest listing [b c]", got)
	}
	src.ids = []string{"d"}
	if _, err := service.Discover(ctx, "d", nil, nil); err != nil {
		t.Fatal(err)
	}
	src.broken = true
	service.Discover(ctx, "", []catalog.Category{catalog.History}, nil)
	if got := listed(); !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("listed = %v after a search and a failed listing, want [b c]", got)
	}
	if got, _ := service.Listed(ctx, catalog.Science); len(got) != 0 {
		t.Fatalf("an unlisted category returned %d entries", len(got))
	}
}

// categorySource lists one entry per category and fails the categories in broken.
type categorySource struct{ broken map[catalog.Category]bool }

func (s *categorySource) Name() string { return "bay" }
func (s *categorySource) Search(ctx context.Context, _ string) ([]catalog.Entry, error) {
	return s.Latest(ctx, catalog.History)
}
func (s *categorySource) Latest(_ context.Context, category catalog.Category) ([]catalog.Entry, error) {
	if s.broken[category] {
		return nil, errors.New("offline")
	}
	return []catalog.Entry{{Identity: catalog.Identity{Source: "bay", SourceID: string(category)}, Title: string(category), Kind: catalog.KindTorrent, Categories: []catalog.Category{category}}}, nil
}
func (s *categorySource) Details(_ context.Context, e catalog.Entry) (catalog.Entry, error) {
	return e, nil
}

// Browsing several categories lists each one, saves each listing, and reports
// a source as failing when any of its categories failed.
func TestDiscoverSeveralCategories(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src := &categorySource{}
	service := catalog.NewService(db, src)
	result, err := service.Discover(ctx, "", []catalog.Category{catalog.History, catalog.Science}, nil)
	if err != nil || len(result.Entries) != 2 || result.Sources["bay"].Error != "" {
		t.Fatalf("two categories = %+v, %v", result, err)
	}
	for _, category := range []catalog.Category{catalog.History, catalog.Science} {
		if got, _ := service.Listed(ctx, category); len(got) != 1 || got[0].SourceID != string(category) {
			t.Fatalf("listing for %s = %+v", category, got)
		}
	}
	src.broken = map[catalog.Category]bool{catalog.Science: true}
	result, err = service.Discover(ctx, "", []catalog.Category{catalog.History, catalog.Science}, nil)
	if err != nil || len(result.Entries) != 2 || result.Sources["bay"].Error == "" {
		t.Fatalf("one failed category = %+v, %v", result, err)
	}
}

func TestParseNewCategories(t *testing.T) {
	for raw, want := range map[string]catalog.Category{
		"philosophy": catalog.Philosophy, "general-fiction": catalog.GeneralFiction, "action-adventure": catalog.ActionAdventure,
		"scifi": catalog.SciFi, "post-apocalyptic": catalog.PostApocalyptic,
	} {
		if got, ok := catalog.ParseCategory(raw); !ok || got != want {
			t.Errorf("ParseCategory(%q) = %q, %v", raw, got, ok)
		}
	}
}

// searchOnly is an indexer: it searches and has no categories.
type searchOnly struct{ categorySource }

func (s *searchOnly) Name() string { return "indexer" }
func (s *searchOnly) Search(context.Context, string) ([]catalog.Entry, error) {
	return []catalog.Entry{{Identity: catalog.Identity{Source: "indexer", SourceID: "g1"}, Title: "Children of Dune", Kind: catalog.KindNZB}}, nil
}
func (s *searchOnly) Latest(context.Context, catalog.Category) ([]catalog.Entry, error) {
	return nil, catalog.ErrNoCategories
}

// A browse skips a source without categories, leaving its status alone; a
// search includes it.
func TestBrowseSkipsSearchOnlySources(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := catalog.NewService(db, &categorySource{}, &searchOnly{})
	browse, err := service.Discover(ctx, "", []catalog.Category{catalog.History}, nil)
	if _, listed := browse.Sources["indexer"]; err != nil || len(browse.Entries) != 1 || listed {
		t.Fatalf("browse = %+v, %v", browse, err)
	}
	search, err := service.Discover(ctx, "dune", nil, nil)
	if err != nil || len(search.Entries) != 2 || search.Sources["indexer"].Error != "" {
		t.Fatalf("search = %+v, %v", search, err)
	}
	only := catalog.NewService(db, &searchOnly{})
	if _, err := only.Discover(ctx, "", []catalog.Category{catalog.History}, nil); err == nil {
		t.Fatal("a browse with only search sources claimed success")
	}
}

type enricher struct {
	calls int
	fail  bool
}

func (e *enricher) Enrich(_ context.Context, entry catalog.Entry) (catalog.Entry, error) {
	e.calls++
	if e.fail {
		return catalog.Entry{}, errors.New("lookup offline")
	}
	entry.CoverURL, entry.Author, entry.Description = "https://covers.example/one.jpg", "Looked Up", "Looked-up summary"
	return entry, nil
}

// Open asks the enricher only for fields the source left empty, keeps the
// source's values, and survives a failed lookup.
func TestOpenFillsMissingMetadata(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lookup := &enricher{}
	service := catalog.NewService(db, &source{name: "bay"}, &searchOnly{})
	service.UseEnricher(lookup)
	found, err := service.Discover(ctx, "dune", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range found.Entries {
		opened, err := service.Open(ctx, e.Identity)
		if err != nil {
			t.Fatal(err)
		}
		if opened.CoverURL != "https://covers.example/one.jpg" || opened.Author != "Looked Up" {
			t.Errorf("%s: missing fields not filled: %+v", e.Source, opened)
		}
		want := "Looked-up summary"
		if e.Source == "bay" {
			want = "Reviewed" // the source's own description wins
		}
		if opened.Description != want {
			t.Errorf("%s: description %q, want %q", e.Source, opened.Description, want)
		}
	}

	other, err := store.Open(ctx, filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	failing := catalog.NewService(other, &searchOnly{})
	failing.UseEnricher(&enricher{fail: true})
	if _, err := failing.Discover(ctx, "dune", nil, nil); err != nil {
		t.Fatal(err)
	}
	if opened, err := failing.Open(ctx, catalog.Identity{Source: "indexer", SourceID: "g1"}); err != nil || opened.DetailsFetchedAt == nil || opened.CoverURL != "" {
		t.Fatalf("failed lookup: %+v, %v", opened, err)
	}
}

func TestSourceFailureShowsPublicText(t *testing.T) {
	wrapped := errors.Join(errors.New("outer"), &catalog.PublicError{Text: "abook.link key cannot unlock"})
	if got := catalog.SourceFailure(wrapped); got != "abook.link key cannot unlock" {
		t.Fatalf("SourceFailure(PublicError) = %q", got)
	}
	if got := catalog.SourceFailure(errors.New("secret detail")); got != "source request failed" {
		t.Fatalf("SourceFailure(ordinary) = %q", got)
	}
}
