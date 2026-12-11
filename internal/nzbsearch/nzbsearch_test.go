package nzbsearch

import (
	"context"
	"encoding/base64"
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

// binsearchRow mirrors a Binsearch result row: the checkbox names the
// collection, the details link carries the subject, and only a collection
// with every file gets the complete badge.
func binsearchRow(id, subject string, complete bool) string {
	badge := `<span class="rounded-lg px-2 border bg-gray-100">14 Files</span>`
	if complete {
		badge = `<span class="rounded-lg px-2 border complete bg-gray-100">14 complete Files</span>`
	}
	return fmt.Sprintf(`<tr><td>1.</td><td><input type="checkbox" class="mx-2" name=%q/></td><td><div><a href="/details/%s">%s</a><div>%s</div></div></td><td>5 days</td></tr>`, id, id, subject, badge)
}

// collection is a Binsearch collection ID: a UUID in base64.
func collection(uuid string) string { return base64.StdEncoding.EncodeToString([]byte(uuid)) }

func TestFindFallsBackToBinsearch(t *testing.T) {
	hit := collection("e13c740f-7aa7-35e0-84e0-f1bc365aade6")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/":
			fmt.Fprint(w, "<html><form id=nzblist></form></html>")
		case "/api/search":
			fmt.Fprintf(w, `{"data":{"content":[{"id":"11111111-1111-1111-1111-111111111111","name":%q,"complete":false}]},"error":false}`, code)
		case "/search":
			if r.URL.Query().Get("q") != code {
				t.Errorf("Binsearch query %q", r.URL.Query().Get("q"))
			}
			// Only the first row is a complete collection whose subject holds
			// the code as a whole token.
			fmt.Fprint(w, "<table>"+
				binsearchRow(hit, code+` [01/14] - &quot;`+code+`.7z.001&quot; yEnc`, true)+
				binsearchRow(collection("f184f568-af81-34b7-a2a6-8a234aa85139"), code+` [01/14] - &quot;x.7z.001&quot; yEnc`, false)+
				binsearchRow(collection("dac9a63d-c710-30bc-a89c-0fcdae985896"), code+`Z [01/14]`, true)+
				binsearchRow("bm90LWEtdXVpZA==", code, true)+
				"</table>")
		case "/nzb":
			if r.URL.Query().Get(hit) != "on" || len(r.URL.Query()) != 1 {
				t.Errorf("Binsearch NZB query %q", r.URL.RawQuery)
			}
			fmt.Fprint(w, nzb)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	finder, err := New(server.URL, server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := finder.Find(context.Background(), code); err != nil || string(data) != nzb {
		t.Fatalf("Binsearch fallback: %v", err)
	}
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
	finder, err := New(server.URL+"/king/", server.URL+"/", server.URL+"/binsearch/")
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
		case "/search":
			// Two complete collections for the code leave Binsearch ambiguous too.
			fmt.Fprint(w, "<table>"+binsearchRow(collection("e13c740f-7aa7-35e0-84e0-f1bc365aade6"), code, true)+
				binsearchRow(collection("f184f568-af81-34b7-a2a6-8a234aa85139"), code+".vol01", true)+"</table>")
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer server.Close()
	finder, err := New(server.URL, server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := finder.Find(context.Background(), code); err == nil || errors.Is(err, ErrNoMatch) {
		t.Fatalf("expected the invalid NZBIndex download to be reported, got %v", err)
	}
}
