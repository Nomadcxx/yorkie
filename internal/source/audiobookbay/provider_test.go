package audiobookbay

import (
	"context"
	"crypto/sha1"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
)

const (
	info       = "d6:lengthi1e4:name8:book.mp312:piece lengthi4e6:pieces20:01234567890123456789e"
	torrent    = "d4:info" + info + "e"
	fixtureSum = "9bb994b7c72256a7370facad40fa2e3a71c3ad8c"
	frenchID   = "the-french-revolution-christopher-hibbert"
)

func fixture(t *testing.T, name, base string) string {
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "{{BASE}}", base)
}

func TestDiscoveryDetailsAndTorrent(t *testing.T) {
	hash := fmt.Sprintf("%x", sha1.Sum([]byte(info)))
	var logins, listingReads atomic.Int32
	var listedHash atomic.Value
	listedHash.Store(hash)
	var base string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/audio-books/type/history/" || r.URL.Path == "/audio-books/type/history/page/2/":
			listingReads.Add(1)
			fmt.Fprint(w, fixture(t, "listing.html", base))
		case r.URL.Path == "/" && r.URL.Query().Get("s") == "french":
			fmt.Fprint(w, fixture(t, "listing.html", base))
		case r.URL.Path == "/" && r.URL.Query().Get("s") == "nothing":
			fmt.Fprint(w, fixture(t, "search_empty.html", base))
		case r.URL.Path == "/audio-books/type/lecture/":
			fmt.Fprint(w, "<html><body>Checking your browser</body></html>")
		case r.URL.Path == "/abss/"+frenchID+"/":
			fmt.Fprint(w, strings.ReplaceAll(fixture(t, "detail.html", base), fixtureSum, listedHash.Load().(string)))
		case r.URL.Path == "/member/login.php":
			if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || r.Form.Get("username") != "member" || r.Form.Get("password") != "pa#ss" {
				t.Error("login did not post the member form")
			}
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "member", Path: "/"})
			http.Redirect(w, r, "/member/users/", http.StatusFound)
		case r.URL.Path == "/downld0" && r.URL.Query().Get("downfs") == "94The_French_Revolution":
			if cookie, err := r.Cookie("PHPSESSID"); err != nil || cookie.Value != "member" {
				fmt.Fprint(w, "<meta http-equiv='Refresh' content='0; url=/member/login.php?r='>")
				return
			}
			w.Header().Set("Content-Type", "application/x-bittorrent")
			fmt.Fprint(w, torrent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base = server.URL

	ctx := context.Background()
	provider, err := New(server.URL+"/", "member", "pa#ss")
	if err != nil {
		t.Fatal(err)
	}
	provider.Pace(0)

	latest, err := provider.Latest(ctx, catalog.History)
	if err != nil || len(latest) != 2 || listingReads.Load() != 2 { // page 3 is a 404, ending the listing
		t.Fatalf("latest = %+v, %v (listing reads %d)", latest, err, listingReads.Load())
	}
	french := latest[1]
	published := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	wantSize := int64(765974282) // 730.49 MiB
	if french.SourceID != frenchID || french.Kind != catalog.KindTorrent || french.Title != "The French Revolution - Christopher Hibbert" ||
		len(french.Categories) != 2 || french.Categories[0] != catalog.History || french.Categories[1] != catalog.Political ||
		french.Format != "M4B" || french.SizeBytes != wantSize || french.PublishedAt == nil || !french.PublishedAt.Equal(published) ||
		french.CoverURL == "" || french.SourceURL != server.URL+"/abss/"+frenchID+"/" {
		t.Fatalf("unexpected listing entry %+v", french)
	}
	if found, err := provider.Search(ctx, "french"); err != nil || len(found) != 2 {
		t.Fatalf("search = %v, %v", found, err)
	}
	if empty, err := provider.Search(ctx, "nothing"); err != nil || len(empty) != 0 {
		t.Fatalf("empty search = %v, %v", empty, err)
	}
	if _, err := provider.Latest(ctx, catalog.Lecture); err == nil {
		t.Fatal("a challenge page was treated as an empty category")
	}

	detail, err := provider.Details(ctx, french)
	if err != nil || detail.Author != "Christopher Hibbert" || detail.Narrator != "Malk Williams" || detail.Format != "M4B" ||
		!strings.Contains(detail.Description, "captivating history") || detail.CoverURL == "" || detail.SizeBytes != wantSize {
		t.Fatalf("unexpected details %+v, %v", detail, err)
	}

	anonymous, err := New(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	anonymous.Pace(0)
	if _, err := anonymous.Artifact(ctx, french); err == nil || !strings.Contains(err.Error(), "login") {
		t.Fatalf("anonymous torrent fetch: %v", err)
	}
	got, err := provider.Artifact(ctx, french)
	if err != nil || got.Kind != catalog.KindTorrent || got.InfoHash != hash || string(got.Bytes) != torrent || got.Filename != frenchID+".torrent" || logins.Load() != 1 {
		t.Fatalf("artifact = %+v, %v (logins %d)", got, err, logins.Load())
	}
	if _, err := provider.Artifact(ctx, french); err != nil || logins.Load() != 1 {
		t.Fatalf("session was not reused: %v (logins %d)", err, logins.Load())
	}
	listedHash.Store(fixtureSum)
	if _, err := provider.Artifact(ctx, french); err == nil {
		t.Fatal("accepted a torrent whose infohash differs from the detail page")
	}
	if _, err := provider.Details(ctx, catalog.Entry{Identity: catalog.Identity{Source: name, SourceID: "../member"}}); err == nil {
		t.Fatal("accepted a non-slug source ID")
	}
}

// A mirror whose pages still link to the address it replaced keeps working:
// entries come from the slug, and the torrent comes from the configured mirror.
func TestMirrorLinkingToAnotherAddress(t *testing.T) {
	const dead = "https://dead-mirror.example"
	hash := fmt.Sprintf("%x", sha1.Sum([]byte(info)))
	var torrents atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" && r.URL.Query().Get("s") == "french":
			fmt.Fprint(w, strings.ReplaceAll(fixture(t, "listing.html", dead), `href="/abss/`, `href="`+dead+`/abss/`))
		case r.URL.Path == "/abss/"+frenchID+"/":
			page := strings.ReplaceAll(fixture(t, "detail.html", dead), fixtureSum, hash)
			fmt.Fprint(w, strings.ReplaceAll(page, "href='/downld0", "href='"+dead+"/downld0"))
		case r.URL.Path == "/downld0" && r.URL.Query().Get("downfs") == "94The_French_Revolution":
			torrents.Add(1)
			fmt.Fprint(w, torrent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider, err := New(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	provider.Pace(0)
	ctx := context.Background()
	found, err := provider.Search(ctx, "french")
	if err != nil || len(found) != 2 {
		t.Fatalf("search = %v, %v", found, err)
	}
	i := slices.IndexFunc(found, func(e catalog.Entry) bool { return e.SourceID == frenchID })
	if i < 0 || found[i].SourceURL != server.URL+"/abss/"+frenchID+"/" {
		t.Fatalf("entry does not point at the configured mirror: %+v", found)
	}
	got, err := provider.Artifact(ctx, found[i])
	if err != nil || got.InfoHash != hash || torrents.Load() != 1 {
		t.Fatalf("artifact = %+v, %v (torrent requests %d)", got, err, torrents.Load())
	}
}

// Every Yorkie category has AudioBookBay types; Action & Adventure reads two
// and merges them.
func TestCategoryTypes(t *testing.T) {
	for _, category := range catalog.Categories {
		if len(types[category]) == 0 {
			t.Errorf("%s has no AudioBookBay type", category)
		}
	}
	var reads []string
	var base string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio-books/type/action/", "/audio-books/type/adventure/":
			reads = append(reads, r.URL.Path)
			fmt.Fprint(w, fixture(t, "listing.html", base))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base = server.URL
	provider, err := New(server.URL+"/", "", "")
	if err != nil {
		t.Fatal(err)
	}
	provider.Pace(0)
	latest, err := provider.Latest(context.Background(), catalog.ActionAdventure)
	if err != nil || len(reads) != 2 || len(latest) != 2 || latest[0].Categories[0] != catalog.ActionAdventure {
		t.Fatalf("latest = %+v, %v (reads %v)", latest, err, reads)
	}
}

// Labels are matched whole, so "Science Fiction" is not Science.
func TestCategoryLabels(t *testing.T) {
	got := categories("Category: General Fiction  Action  Adventure  Philosophy  Science Fiction  Post-Apocalyptic  <br/>Language: English", "")
	want := []catalog.Category{catalog.GeneralFiction, catalog.ActionAdventure, catalog.Philosophy, catalog.PostApocalyptic}
	if !slices.Equal(got, want) {
		t.Fatalf("categories = %v, want %v", got, want)
	}
	if got := categories("Category: History, Political", ""); !slices.Equal(got, []catalog.Category{catalog.History, catalog.Political}) {
		t.Fatalf("detail labels = %v", got)
	}
}

// AudioBookBay bans an address that reads pages back to back, so New spaces
// its requests.
func TestRequestsArePaced(t *testing.T) {
	var served atomic.Int32
	var base string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		fmt.Fprint(w, fixture(t, "search_empty.html", base))
	}))
	defer server.Close()
	base = server.URL
	provider, err := New(server.URL+"/", "", "")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for range 2 {
		if _, err := provider.Search(context.Background(), "nothing"); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); served.Load() != 2 || took < requestGap {
		t.Fatalf("%d requests took %v, want them %v apart", served.Load(), took, requestGap)
	}
}
