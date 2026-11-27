package bookinfo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/catalog"
)

type fakes struct {
	audible, google, library func(q string) any
	queries                  []string
}

func (f *fakes) finder(t *testing.T) *Finder {
	serve := func(answer func(string) any, param string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query().Get(param)
			f.queries = append(f.queries, q)
			body := answer(q)
			if code, ok := body.(int); ok {
				http.Error(w, "quota", code)
				return
			}
			json.NewEncoder(w).Encode(body)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	none := func(string) any { return map[string]any{} }
	for _, a := range []*func(string) any{&f.audible, &f.google, &f.library} {
		if *a == nil {
			*a = none
		}
	}
	finder, err := New(serve(f.audible, "keywords"), serve(f.google, "q"), serve(f.library, "q"))
	if err != nil {
		t.Fatal(err)
	}
	return finder
}

func product(title, author, cover string) map[string]any {
	return map[string]any{
		"title": title, "authors": []map[string]string{{"name": author}}, "narrators": []map[string]string{{"name": "Scott Brick"}},
		"merchandising_summary": "<p>The <b>sequel</b> to Dune.</p>", "product_images": map[string]string{"500": cover},
	}
}

func entry(title string) catalog.Entry {
	return catalog.Entry{Identity: catalog.Identity{Source: "althub", SourceID: "g"}, Title: title}
}

// Audible's best match by title words wins, and its summary loses its HTML.
func TestAudibleMatch(t *testing.T) {
	f := &fakes{audible: func(string) any {
		return map[string]any{"products": []any{
			product("Dune", "Frank Herbert", "https://m.media-amazon.com/dune.jpg"),
			product("Children of Dune", "Frank Herbert", "https://m.media-amazon.com/children.jpg"),
		}}
	}}
	got, err := f.finder(t).Enrich(context.Background(), entry(`Frank Herbert's 'Dune', Bk 3 - Children of Dune NMR (2008) [M4B]`))
	if err != nil {
		t.Fatal(err)
	}
	if got.CoverURL != "https://m.media-amazon.com/children.jpg" || got.Author != "Frank Herbert" || got.Narrator != "Scott Brick" || got.Description != "The sequel to Dune." {
		t.Fatalf("enriched = %+v", got)
	}
	if q := f.queries[0]; strings.ContainsAny(q, "'()[]") || strings.Contains(q, "NMR") || strings.Contains(q, "2008") || strings.Contains(q, "M4B") || !strings.Contains(q, "Children") {
		t.Fatalf("query = %q", q)
	}
}

// A one-word title needs the author in the entry; a fuller title does not.
func TestMatchRejectsLooseCandidates(t *testing.T) {
	f := &fakes{audible: func(string) any {
		return map[string]any{"products": []any{
			product("Dune", "Frank Herbert", "https://m.media-amazon.com/dune.jpg"),
			product("The Heir of Caladan: Dune: The Caladan Trilogy, Book 3", "Brian Herbert", "https://m.media-amazon.com/heir.jpg"),
		}}
	}}
	got, err := f.finder(t).Enrich(context.Background(), entry("Dune Caladan 03-The Heir of Caladan"))
	if err != nil || got.CoverURL != "https://m.media-amazon.com/heir.jpg" {
		t.Fatalf("enriched = %+v, %v", got, err)
	}
	f = &fakes{audible: func(string) any {
		return map[string]any{"products": []any{product("Dune", "Frank Herbert", "https://m.media-amazon.com/dune.jpg")}}
	}}
	if got, err := f.finder(t).Enrich(context.Background(), entry("Dune Caladan 03-The Heir of Caladan")); err == nil {
		t.Fatalf("a one-word title without its author matched: %+v", got)
	}
}

// Google's quota error falls through to Open Library.
func TestFallsBackThroughProviders(t *testing.T) {
	f := &fakes{
		google: func(string) any { return http.StatusTooManyRequests },
		library: func(string) any {
			return map[string]any{"docs": []any{map[string]any{"title": "Children of Dune", "author_name": []string{"Frank Herbert"}, "cover_i": 6976407}}}
		},
	}
	got, err := f.finder(t).Enrich(context.Background(), entry("Frank Herbert - Children of Dune"))
	if err != nil || got.CoverURL != "https://covers.openlibrary.org/b/id/6976407-L.jpg" || got.Author != "Frank Herbert" {
		t.Fatalf("enriched = %+v, %v", got, err)
	}
	if len(f.queries) != 3 {
		t.Fatalf("providers asked = %d, want 3", len(f.queries))
	}
}

// Google covers prefer the largest image and use HTTPS.
func TestGoogleCover(t *testing.T) {
	f := &fakes{google: func(string) any {
		return map[string]any{"items": []any{map[string]any{"volumeInfo": map[string]any{
			"title": "Children of Dune", "authors": []string{"Frank Herbert"}, "description": "Plain text.",
			"imageLinks": map[string]string{"thumbnail": "http://books.google.com/t.jpg", "large": "http://books.google.com/l.jpg"},
		}}}}
	}}
	got, err := f.finder(t).Enrich(context.Background(), entry("Children of Dune - Frank Herbert"))
	if err != nil || got.CoverURL != "https://books.google.com/l.jpg" || got.Description != "Plain text." {
		t.Fatalf("enriched = %+v, %v", got, err)
	}
}

// A book titled with the author's name loses to the author's own book: an
// author match outranks title length. (Live: Audible offered "Yuval Noah
// Harari" by Robin Morgan for a Sapiens release.)
func TestAuthorMatchOutranksTitleLength(t *testing.T) {
	f := &fakes{audible: func(string) any {
		return map[string]any{"products": []any{
			product("Yuval Noah Harari", "Robin Morgan", "https://m.media-amazon.com/wrong.jpg"),
			product("Sapiens", "Yuval Noah Harari", "https://m.media-amazon.com/sapiens.jpg"),
		}}
	}}
	got, err := f.finder(t).Enrich(context.Background(), entry("Yuval.Noah.Harari-Sapiens-A.Brief.History.of.Humankind.audiobook-AsRequested"))
	if err != nil || got.CoverURL != "https://m.media-amazon.com/sapiens.jpg" || got.Author != "Yuval Noah Harari" {
		t.Fatalf("enriched = %+v, %v", got, err)
	}
}
