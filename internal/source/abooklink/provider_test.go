package abooklink

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/PuerkitoBio/goquery"
)

const loginForm = `<form action="{{BASE}}/index.php?PHPSESSID=abc&amp;action=login2" name="frmLogin" method="post"><input type="text" name="user"><input type="password" name="passwrd"><input type="hidden" name="hash_passwrd" value=""><input type="hidden" name="c2a995a7" value="test-token"></form>`

type finder struct {
	codes []string
	err   error
}

func (f *finder) Find(_ context.Context, code string) ([]byte, error) {
	f.codes = append(f.codes, code)
	return []byte("<nzb/>"), f.err
}

func fixture(t *testing.T, name, base string) string {
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "{{BASE}}", base)
}

func TestAuthenticatedDiscoveryAndThanks(t *testing.T) {
	var logins, thanks, boardReads atomic.Int32
	var unlocked, denyUnlock atomic.Bool
	var base string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/book/index.php" {
			t.Errorf("unexpected request path %q", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		q, _ := url.ParseQuery(strings.ReplaceAll(r.URL.RawQuery, ";", "&"))
		action := q.Get("action")
		switch action {
		case "login":
			fmt.Fprint(w, strings.ReplaceAll(loginForm, "{{BASE}}", base))
			return
		case "login2":
			if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || r.Form.Get("user") != "tester" || r.Form.Get("passwrd") != "pa#ss$" || r.Form.Get("c2a995a7") != "test-token" || r.Form.Get("cookielength") != "60" {
				t.Error("login did not submit the expected credentials and hidden fields")
			}
			http.SetCookie(w, &http.Cookie{Name: "SMFCookie", Value: fmt.Sprint(logins.Add(1)), Path: "/book"})
			// SMF redirects an accepted login to a check page.
			http.Redirect(w, r, "?action=login2;sa=check", http.StatusFound)
			return
		}
		cookie, err := r.Cookie("SMFCookie")
		// The first session expires before the search, forcing one renewal.
		if err != nil || cookie.Value != fmt.Sprint(logins.Load()) || (action == "search" && cookie.Value == "1") {
			fmt.Fprint(w, strings.ReplaceAll(loginForm, "{{BASE}}", base))
			return
		}
		switch {
		case strings.HasPrefix(q.Get("board"), "34."):
			boardReads.Add(1)
			fmt.Fprint(w, fixture(t, "board.html", base))
		case q.Get("board") != "":
			fmt.Fprint(w, "<html><body>Down for maintenance</body></html>")
		case action == "search":
			fmt.Fprint(w, `<form action="index.php?action=search2" method="post"><input type="hidden" name="token" value="test-search"><input name="search"></form>`)
		case action == "search2":
			if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || r.Form.Get("subject_only") != "1" || r.Form.Get("nograve") != "1" || r.Form.Get("token") != "test-search" {
				t.Error("search did not honor the SMF form")
			}
			name := "search.html"
			if r.Form.Get("search") == "nothing" {
				name = "search_empty.html"
			}
			fmt.Fprint(w, fixture(t, name, base))
		case action == "thank":
			if r.Method != http.MethodGet || q.Get("msg") != "147310" || q.Get("topic") != "124760" {
				t.Error("thanks link did not retain the forum's arguments")
			}
			thanks.Add(1)
			unlocked.Store(!denyUnlock.Load())
			http.Redirect(w, r, "?topic=124760.0", http.StatusFound)
		case action == "" && q.Get("topic") == "124760.0":
			if unlocked.Load() {
				fmt.Fprint(w, strings.ReplaceAll(fixture(t, "topic_unlocked.html", base), `class="hiddenbox"`, `class="unhiddenbox"`))
			} else {
				fmt.Fprint(w, fixture(t, "topic.html", base))
			}
		default:
			t.Errorf("unexpected forum request %s", r.URL.RawQuery)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base = server.URL + "/book"

	nzbs := &finder{}
	provider, err := New(base, "tester", "pa#ss$", nzbs)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	latest, err := provider.Latest(ctx, catalog.History)
	if err != nil || len(latest) != 2 || latest[0].SourceID != "124760" || latest[1].SourceID != "124654" || latest[0].Categories[0] != catalog.History || latest[0].Kind != catalog.KindNZB {
		t.Fatalf("unexpected latest entries: %+v, %v", latest, err)
	}
	if boardReads.Load() != 3 {
		t.Fatalf("board pages read = %d, want the bounded 3", boardReads.Load())
	}
	if _, err := provider.Latest(ctx, catalog.Lecture); err == nil {
		t.Fatal("an unrecognized board page was treated as an empty board")
	}

	results, err := provider.Search(ctx, "ottoman")
	if err != nil || len(results) != 2 || results[0].SourceID != "124760" || results[0].Categories[0] != catalog.History || results[1].SourceID != "1001" || results[1].Categories != nil || logins.Load() != 2 {
		t.Fatalf("unexpected search or renewal: %+v, %v, logins=%d", results, err, logins.Load())
	}
	if empty, err := provider.Search(ctx, "nothing"); err != nil || len(empty) != 0 {
		t.Fatalf("empty search: %v, %v", empty, err)
	}

	entry, err := provider.Details(ctx, results[0])
	if err != nil || entry.Title != "Caroline Finkel - Osman's Dream: The History of the Ottoman Empire (2026)" || entry.Author != "Caroline Finkel" ||
		entry.Narrator != "Philip Ishak Arditti" || entry.Format != "M4B" || entry.SizeBytes != 857<<20 || entry.CoverURL != "https://images.example.invalid/cover.jpeg" ||
		!strings.Contains(entry.Description, "three continents") || strings.Contains(entry.Description, "Audible") || thanks.Load() != 0 {
		t.Fatalf("unexpected details or side effect: %+v, %v, thanks=%d", entry, err, thanks.Load())
	}

	got, err := provider.Artifact(ctx, entry)
	if err != nil || got.Kind != catalog.KindNZB || got.Filename != entry.Title+".nzb" || got.Password != "example.archive.password" || thanks.Load() != 1 ||
		len(nzbs.codes) != 1 || nzbs.codes[0] != "Xq7Lm2Pz9Rt4Vw8Ka" {
		t.Fatalf("unexpected artifact: %+v, %v, thanks=%d, codes=%v", got, err, thanks.Load(), nzbs.codes)
	}
	if again, err := provider.Details(ctx, entry); err != nil || strings.Contains(again.Description, "archive.password") || strings.Contains(again.Description, "Xq7Lm2Pz9Rt4Vw8Ka") {
		t.Fatalf("details exposed the unlocked release: %v", err)
	}
	nzbs.err = artifact.ErrNotIndexed
	if _, err := provider.Artifact(ctx, entry); !errors.Is(err, artifact.ErrNotIndexed) || thanks.Load() != 1 {
		t.Fatalf("an unlocked topic was thanked again or lost the indexing error: %v, thanks=%d", err, thanks.Load())
	}

	unlocked.Store(false)
	denyUnlock.Store(true)
	if _, err := provider.Artifact(ctx, entry); !errors.Is(err, artifact.ErrResolutionUncertain) || thanks.Load() != 2 {
		t.Fatalf("expected one uncertain thanks attempt: %v, thanks=%d", err, thanks.Load())
	}
}

func TestReleaseCodesLabelLayouts(t *testing.T) {
	code := `<div class="codeheader">Code: <a class="codeoperation">[Copy]</a></div><code class="bbc_code">%s</code>`
	for name, box := range map[string]string{
		"wrapped": `<span class="bbc_color">Search:</span><br/>` + fmt.Sprintf(code, "s1") + `<br/><span class="bbc_color">Password:</span><br/>` + fmt.Sprintf(code, "p1"),
		"bare":    `Search: ` + fmt.Sprintf(code, "s1") + `Password: ` + fmt.Sprintf(code, "p1"),
	} {
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<div class="post"><div class="inner"><div class="unhiddenbox"><h6>Hidden content:</h6>` + box + `</div></div></div>`))
		if err != nil {
			t.Fatal(err)
		}
		if search, password := releaseCodes(doc.Selection); search != "s1" || password != "p1" {
			t.Errorf("%s: releaseCodes = %q, %q", name, search, password)
		}
	}
}

func TestEveryCategoryHasABoard(t *testing.T) {
	for _, category := range catalog.Categories {
		if boards[category] == "" {
			t.Errorf("%s has no abook.link board", category)
		}
	}
}
