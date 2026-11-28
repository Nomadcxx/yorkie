package newznab

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/httpx"
)

const nzb = `<?xml version="1.0" encoding="UTF-8"?>
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file poster="p" date="1" subject="s"><groups><group>alt.binaries.test</group></groups><segments><segment bytes="10" number="1">a@b</segment></segments></file></nzb>`

func server(t *testing.T) (*httptest.Server, *[]string) {
	var queries []string
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Get("t")+" "+q.Get("q")+q.Get("id"))
		switch {
		case r.URL.Path != "/api" || q.Get("apikey") != "SECRETKEY":
			fmt.Fprint(w, `<?xml version="1.0"?><error code="100" description="Incorrect user credentials"/>`)
		case q.Get("t") == "caps":
			data, err := os.ReadFile("testdata/caps.xml")
			if err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, string(data))
		case q.Get("t") == "search" && q.Get("cat") == "3030" && q.Get("q") == "limit":
			fmt.Fprint(w, `<error code="500" description="Request limit reached"/>`)
		case q.Get("t") == "search" && q.Get("cat") == "3030":
			data, err := os.ReadFile("testdata/search.xml")
			if err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, strings.ReplaceAll(string(data), "{{BASE}}", base))
		case q.Get("t") == "get" && q.Get("id") == "a469695cda3a775d5442303a9d730375":
			w.Header().Set("Content-Type", "application/x-nzb")
			fmt.Fprint(w, nzb)
		case q.Get("t") == "get":
			fmt.Fprint(w, `<error code="300" description="No such item"/>`)
		default:
			http.NotFound(w, r)
		}
	}))
	base = srv.URL
	t.Cleanup(srv.Close)
	return srv, &queries
}

func TestSearchParsesItemsWithoutKeepingKeys(t *testing.T) {
	srv, queries := server(t)
	p, err := New("althub", srv.URL, "SECRETKEY", nil)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := p.Search(context.Background(), "dune")
	if err != nil || len(entries) != 2 {
		t.Fatalf("search = %+v, %v", entries, err)
	}
	if (*queries)[0] != "search dune" {
		t.Fatalf("query = %q", (*queries)[0])
	}
	first := entries[0]
	published := time.Date(2025, 6, 12, 9, 30, 22, 0, time.UTC)
	if first.Source != "althub" || first.SourceID != "5f1c60356974ceaa6520f15307074252" || first.Kind != catalog.KindNZB ||
		first.Title != "Frank Herbert's 'Dune', Bk 3 - Children of Dune M4B" || first.SizeBytes != 207425944 ||
		first.PublishedAt == nil || !first.PublishedAt.Equal(published) || first.Format != "M4B" ||
		first.SourceURL != srv.URL+"/details/5f1c60356974ceaa6520f15307074252" || len(first.Categories) != 0 {
		t.Fatalf("first entry = %+v", first)
	}
	if second := entries[1]; second.SizeBytes != 1088206000 || second.SourceURL != srv.URL+"/geekseek.php?guid=a469695cda3a775d5442303a9d730375" {
		t.Fatalf("second entry = %+v", second)
	}
	for _, e := range entries {
		if strings.Contains(fmt.Sprintf("%+v", e), "SECRETKEY") {
			t.Fatalf("an entry keeps the API key: %+v", e)
		}
	}
}

func TestBrowseIsUnsupported(t *testing.T) {
	srv, queries := server(t)
	p, _ := New("nzbgeek", srv.URL, "SECRETKEY", nil)
	if _, err := p.Latest(context.Background(), catalog.History); !errors.Is(err, catalog.ErrNoCategories) {
		t.Fatalf("Latest err = %v", err)
	}
	if len(*queries) != 0 {
		t.Fatal("Latest reached the indexer")
	}
}

func TestDetailsLinkOmitsEncodedCredentials(t *testing.T) {
	const key = "fixture+/key"
	p, err := New("demo", "https://indexer.example", key, nil)
	if err != nil {
		t.Fatal(err)
	}
	link := "https://indexer.example/details?guid=42"
	values := url.Values{"apikey": {key}, "guid": {"42"}}
	got := p.detailsURL(item{Comments: "https://indexer.example/details?" + values.Encode(), GUID: link})
	if got != link {
		t.Fatal("did not fall back to the public details link")
	}
}

func TestNewznabErrors(t *testing.T) {
	srv, _ := server(t)
	wrong, _ := New("althub", srv.URL, "WRONG", nil)
	if _, err := wrong.Search(context.Background(), "dune"); !errors.Is(err, httpx.ErrUnauthorized) {
		t.Fatalf("bad key err = %v", err)
	}
	p, _ := New("althub", srv.URL, "SECRETKEY", nil)
	if _, err := p.Search(context.Background(), "limit"); !errors.Is(err, httpx.ErrRateLimited) {
		t.Fatalf("limit err = %v", err)
	}
}

// The categories configured on the indexer go out in the cat parameter,
// comma joined.
func TestSearchUsesConfiguredCategories(t *testing.T) {
	var cat string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cat = r.URL.Query().Get("cat")
		fmt.Fprint(w, `<?xml version="1.0"?><rss><channel></channel></rss>`)
	}))
	defer srv.Close()
	p, err := New("myidx", srv.URL, "SECRETKEY", []int{3030, 3040})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Search(context.Background(), "dune"); err != nil {
		t.Fatal(err)
	}
	if cat != "3030,3040" {
		t.Fatalf("cat = %q", cat)
	}
}

// Caps lists parent categories and subcategories alike, and Check says an
// indexer is not an audiobook indexer, without the API key, when a
// configured category is missing.
func TestCapsAndCheck(t *testing.T) {
	srv, _ := server(t)
	capsWant := map[int]string{3000: "Audio", 3030: "Audiobook", 3040: "Music", 5000: "Other", 5010: "Other"}
	p, err := New("myidx", srv.URL, "SECRETKEY", nil)
	if err != nil {
		t.Fatal(err)
	}
	caps, err := p.Caps(context.Background())
	if err != nil || !maps.Equal(caps, capsWant) {
		t.Fatalf("caps = %+v, %v", caps, err)
	}
	if err := p.Check(context.Background()); err != nil {
		t.Fatalf("check = %v", err)
	}
	missing, _ := New("myidx", srv.URL, "SECRETKEY", []int{9999})
	err = missing.Check(context.Background())
	if err == nil || err.Error() != "not an audiobook indexer" || strings.Contains(err.Error(), "SECRETKEY") {
		t.Fatalf("check err = %q", err)
	}
	var withCats interface{ Categories() map[int]string }
	if !errors.As(err, &withCats) || !maps.Equal(withCats.Categories(), capsWant) {
		t.Fatalf("categories = %+v, %v", withCats, err)
	}
	wrong, _ := New("myidx", srv.URL, "WRONG", nil)
	if err := wrong.Check(context.Background()); !errors.Is(err, httpx.ErrUnauthorized) {
		t.Fatalf("bad key check err = %v", err)
	}
}

func TestArtifactFetchesTheNZBByGUID(t *testing.T) {
	srv, queries := server(t)
	p, _ := New("nzbgeek", srv.URL, "SECRETKEY", nil)
	e := catalog.Entry{Identity: catalog.Identity{Source: "nzbgeek", SourceID: "a469695cda3a775d5442303a9d730375"}, Kind: catalog.KindNZB, Title: "Dune Caladan 03/The Heir"}
	got, err := p.Artifact(context.Background(), e)
	if err != nil || got.Kind != catalog.KindNZB || string(got.Bytes) != nzb || !strings.HasSuffix(got.Filename, ".nzb") || strings.Contains(got.Filename, "/") {
		t.Fatalf("artifact = %+v, %v", got, err)
	}
	if last := (*queries)[len(*queries)-1]; last != "get a469695cda3a775d5442303a9d730375" {
		t.Fatalf("query = %q", last)
	}
	e.SourceID = "0123456789abcdef0123456789abcdef"
	if _, err := p.Artifact(context.Background(), e); err == nil {
		t.Fatal("an indexer error was accepted as an NZB")
	}
	e.SourceID = "../../etc"
	if _, err := p.Artifact(context.Background(), e); err == nil {
		t.Fatal("an invalid GUID was requested")
	}
}

func TestDetailsReturnsTheEntry(t *testing.T) {
	srv, queries := server(t)
	p, _ := New("althub", srv.URL, "SECRETKEY", nil)
	e := catalog.Entry{Identity: catalog.Identity{Source: "althub", SourceID: "x"}, Title: "Book"}
	if got, err := p.Details(context.Background(), e); err != nil || got.Identity != e.Identity || len(*queries) != 0 {
		t.Fatalf("details = %+v, %v", got, err)
	}
}

// Dotted release names read as words, keeping decimal points, and a doubly
// escaped entity is decoded.
func TestReadableTitle(t *testing.T) {
	for raw, want := range map[string]string{
		"Frank.Herberts.Dune,.Bk.2.5.-.The.Winds.of.Dune.(NMR":                "Frank Herberts Dune, Bk 2.5 - The Winds of Dune (NMR",
		"Frank.Herberts.Dune.-.The.Road.To.Dune.(short.stories.&amp;.essays)": "Frank Herberts Dune - The Road To Dune (short stories & essays)",
		"Yuval_Noah_Harari-Sapiens":                                           "Yuval Noah Harari-Sapiens",
		"Andy Weir - Project.Hail.Mary":                                       "Andy Weir - Project.Hail.Mary",
	} {
		if got := readable(raw); got != want {
			t.Errorf("readable(%q) = %q, want %q", raw, got, want)
		}
	}
}
