package nzbsearch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

const code = "VC9M5X0VaASPeK2I8"
const nzb = `<?xml version="1.0" encoding="iso-8859-1" ?><!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.0//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.0.dtd"><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file poster="p" date="1" subject="[1/2] &quot;VC9M5X0VaASPeK2I8.par2&quot; (1/1)"><groups><group>alt.binaries.mp3.abooks</group></groups><segments><segment bytes="42" number="1">a@b</segment></segments></file></nzb>`

// kingRow mirrors an NZBKing search result row.
func kingRow(id, subject string) string {
	return fmt.Sprintf(`<div class='search-result'><div class='search-select'><input type="checkbox" name="nzb" value=%q></div><div class='search-subject'>%s<br><a href="/nzb:%s/">NZB</a></div></div>`, id, subject, id)
}

func TestFindPrefersNZBKingThenFallsBack(t *testing.T) {
	const kingHit, indexHit = "60f60fc22df7583b0e42e96f", "5bf10b76-83b1-3621-969d-418c0c4c5ffb"
	var kingRows string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/king/search/", "/search/":
			if r.URL.Query().Get("q") != code {
				t.Errorf("NZBKing query %q", r.URL.Query().Get("q"))
			}
			fmt.Fprint(w, "<html><form id=nzblist>"+kingRows+"</form></html>")
		case "/nzb:" + kingHit + "/", "/api/download/" + indexHit + ".nzb":
			fmt.Fprint(w, nzb)
		case "/api/search":
			fmt.Fprintf(w, `{"data":{"content":[{"id":%q,"name":"[1/2] \"%s.par2\"","complete":true},{"id":"00000000-0000-0000-0000-000000000000","name":"%sX","complete":true},{"id":"11111111-1111-1111-1111-111111111111","name":"%s","complete":false}]},"error":false}`, indexHit, code, code, code)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	finder, err := New(server.URL+"/king/", server.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// A near-miss subject and an unrelated row leave NZBKing with one match.
	kingRows = kingRow(kingHit, `[1/2] &quot;`+code+`.par2&quot;`) + kingRow("0123456789abcdef01234567", code+"Z.rar") + kingRow("not-an-id", code)
	if data, err := finder.Find(ctx, code); err != nil || string(data) != nzb {
		t.Fatalf("NZBKing match: %v", err)
	}
	// No NZBKing result falls back to NZBIndex, which ignores incomplete and near-miss sets.
	kingRows = ""
	if data, err := finder.Find(ctx, code); err != nil || string(data) != nzb {
		t.Fatalf("NZBIndex fallback: %v", err)
	}
	if _, err := finder.Find(ctx, "has space"); err == nil {
		t.Fatal("accepted an invalid code")
	}
}

func TestFindRejectsAmbiguousAndInvalidNZB(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/":
			fmt.Fprint(w, kingRow("60f60fc22df7583b0e42e96f", code)+kingRow("70f60fc22df7583b0e42e96f", code+".vol01"))
		case "/api/search":
			fmt.Fprintf(w, `{"data":{"content":[{"id":"5bf10b76-83b1-3621-969d-418c0c4c5ffb","name":%q,"complete":true}]},"error":false}`, code)
		case "/api/download/5bf10b76-83b1-3621-969d-418c0c4c5ffb.nzb":
			fmt.Fprint(w, "<html>login required</html>")
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer server.Close()
	finder, err := New(server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := finder.Find(context.Background(), code); err == nil || errors.Is(err, ErrNoMatch) {
		t.Fatalf("expected the invalid NZBIndex download to be reported, got %v", err)
	}
}
