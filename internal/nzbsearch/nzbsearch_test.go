package nzbsearch

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/grab"
)

const (
	code     = "VC9M5X0VaASPeK2I8"
	nzb      = `<?xml version="1.0" encoding="iso-8859-1" ?><!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.0//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.0.dtd"><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file poster="p" date="1" subject="[1/2] &quot;VC9M5X0VaASPeK2I8.par2&quot; (1/1)"><groups><group>alt.binaries.mp3.abooks</group></groups><segments><segment bytes="42" number="1">a@b</segment></segments></file></nzb>`
	indexHit = "5bf10b76-83b1-3621-969d-418c0c4c5ffb"
	hint     = " Older posts may need a free NZBKing account."

	emptyIndex     = `{"data":{"content":[]},"error":false}`
	emptyBinsearch = `<table class="result-table"><tr><th>Subject</th></tr></table>`
)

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

// binsearchHit is a results page with the one release that matches code.
var binsearchHit = "<table>" + binsearchRow(collection("e13c740f-7aa7-35e0-84e0-f1bc365aade6"), code, true) + "</table>"

// collection is a Binsearch collection ID: a UUID in base64.
func collection(uuid string) string { return base64.StdEncoding.EncodeToString([]byte(uuid)) }

// indexes serves NZBIndex and Binsearch, whose downloads both return nzb.
type indexes struct{ index, binsearch, download string }

func (i indexes) finder(t *testing.T, king *NZBKing, easy *EasyNews, queries *[]string) *Finder {
	t.Helper()
	if i.download == "" {
		i.download = nzb
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/search":
			if queries != nil {
				*queries = append(*queries, r.URL.Query().Get("q"))
			}
			fmt.Fprint(w, i.index)
		case r.URL.Path == "/search":
			fmt.Fprint(w, i.binsearch)
		case strings.HasPrefix(r.URL.Path, "/api/download/"), r.URL.Path == "/nzb":
			if r.URL.Path == "/nzb" && len(r.URL.Query()) != 1 {
				t.Errorf("Binsearch NZB query %q", r.URL.RawQuery)
			}
			fmt.Fprint(w, i.download)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	f, err := New(server.URL, server.URL, king, easy)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func indexRow(id, name string, complete bool) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"complete":%t}`, id, name, complete)
}

func indexPage(rows ...string) string {
	return `{"data":{"content":[` + strings.Join(rows, ",") + `]},"error":false}`
}

func TestFindUsesNZBIndexThenBinsearch(t *testing.T) {
	// Incomplete and near-miss sets are ignored on both.
	index := indexPage(indexRow(indexHit, `[1/2] "`+code+`.par2"`, true),
		indexRow("00000000-0000-0000-0000-000000000000", code+"X", true),
		indexRow("11111111-1111-1111-1111-111111111111", code, false))
	if data, err := (indexes{index: index}).finder(t, nil, nil, nil).Find(context.Background(), code); err != nil || string(data) != nzb {
		t.Fatalf("NZBIndex: %v", err)
	}
	rows := "<table>" + binsearchRow(collection("e13c740f-7aa7-35e0-84e0-f1bc365aade6"), code+` [01/14] - &quot;`+code+`.7z.001&quot; yEnc`, true) +
		binsearchRow(collection("f184f568-af81-34b7-a2a6-8a234aa85139"), code+` [01/14]`, false) +
		binsearchRow(collection("dac9a63d-c710-30bc-a89c-0fcdae985896"), code+`Z [01/14]`, true) +
		binsearchRow("bm90LWEtdXVpZA==", code, true) + "</table>"
	if data, err := (indexes{index: emptyIndex, binsearch: rows}).finder(t, nil, nil, nil).Find(context.Background(), code); err != nil || string(data) != nzb {
		t.Fatalf("Binsearch: %v", err)
	}
}

func TestFindReportsEachOutcome(t *testing.T) {
	two := "<table>" + binsearchRow(collection("e13c740f-7aa7-35e0-84e0-f1bc365aade6"), code, true) +
		binsearchRow(collection("f184f568-af81-34b7-a2a6-8a234aa85139"), code+".vol01", true) + "</table>"
	for name, c := range map[string]struct {
		in   indexes
		want string
	}{
		"several matches": {indexes{index: emptyIndex, binsearch: two}, "NZBIndex: no match; Binsearch: several matches."},
		"empty results":   {indexes{index: emptyIndex, binsearch: emptyBinsearch}, "NZBIndex: no match; Binsearch: no match."},
		"changed pages":   {indexes{index: "<html>", binsearch: "<html>Checking your browser</html>"}, "NZBIndex: page not recognised; Binsearch: page not recognised."},
		"bad NZB":         {indexes{index: indexPage(indexRow(indexHit, code, true)), binsearch: emptyBinsearch, download: "<html>login required</html>"}, "NZBIndex: unusable NZB; Binsearch: no match."},
	} {
		_, err := c.in.finder(t, nil, nil, nil).Find(context.Background(), code)
		if want := "No index has this release. " + c.want + hint; err == nil || err.Error() != want {
			t.Errorf("%s: %v\nwant %s", name, err, want)
		}
	}
}

func TestFindAcceptsSpacesInCode(t *testing.T) {
	var queries []string
	f := indexes{index: indexPage(indexRow(indexHit, `"two words" yEnc`, true), indexRow("11111111-1111-1111-1111-111111111111", "padded1", true)), binsearch: emptyBinsearch}.finder(t, nil, nil, &queries)
	for _, c := range []string{"two words", " padded1 "} {
		if _, err := f.Find(context.Background(), c); err != nil {
			t.Errorf("%q: %v", c, err)
		}
	}
	if !slices.Equal(queries, []string{"two words", "padded1"}) {
		t.Errorf("queries %q", queries)
	}
	for _, c := range []string{"abc", "bad\x00code", strings.Repeat("a", 129)} {
		if _, err := f.Find(context.Background(), c); err == nil || err.Error() != "abook.link returned a search code Yorkie cannot use." {
			t.Errorf("%q: %v", c, err)
		}
	}
	if len(queries) != 2 {
		t.Error("an unusable code was searched")
	}
}

func TestFindReportsSteps(t *testing.T) {
	var steps []grab.Step
	ctx := grab.With(context.Background(), func(s grab.Step) { steps = append(steps, s) })
	rows := "<table>" + binsearchRow(collection("e13c740f-7aa7-35e0-84e0-f1bc365aade6"), code, true) + "</table>"
	if _, err := (indexes{index: emptyIndex, binsearch: rows}).finder(t, nil, nil, nil).Find(ctx, code); err != nil {
		t.Fatal(err)
	}
	want := []grab.Step{
		{Key: "nzbindex", Text: "Searching NZBIndex…", State: grab.Running},
		{Key: "nzbindex", Text: "NZBIndex: no match", State: grab.Missed},
		{Key: "binsearch", Text: "Searching Binsearch…", State: grab.Running},
		{Key: "binsearch", Text: "Found on Binsearch", State: grab.Done},
	}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps %+v", steps)
	}
}
