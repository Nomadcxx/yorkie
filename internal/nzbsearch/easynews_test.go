package nzbsearch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/grab"
	"github.com/Nomadcxx/yorkie/internal/httpx"
)

const easyPass, easySig = "easy-pass", "sig-secret"

func easyFile(id, name, set string) string {
	return fmt.Sprintf(`{"0":%q,"7":"poster","10":%q,"11":".rar","19":%q,"sig":%q,"ts":1500000000,"size":42}`, id, name, set, easySig)
}

func easyPage(rows ...string) string { return `{"data":[` + strings.Join(rows, ",") + `]}` }

// easyServer answers searches with page and records each posted form.
func easyServer(t *testing.T, page, reply string, forms *[]map[string][]string) *EasyNews {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "easy-user" || pass != easyPass {
			t.Error("request lost the login")
		}
		switch r.URL.Path {
		case "/2.0/search/solr-search/":
			q := r.URL.Query()
			if q.Get("gps") != code || q.Get("pby") != "1000" || q.Get("s1") != "dtime" || q.Get("s1d") != "-" || q.Get("s2d") != "+" {
				t.Errorf("search query %q", r.URL.RawQuery)
			}
			fmt.Fprint(w, page)
		case "/2.0/api/dl-nzb":
			if err := r.ParseMultipartForm(1 << 20); err != nil || r.Method != http.MethodPost {
				t.Errorf("NZB request: %v", err)
				return
			}
			*forms = append(*forms, r.MultipartForm.Value)
			fmt.Fprint(w, reply)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	t.Cleanup(server.Close)
	return newEasy(t, server.URL)
}

func newEasy(t *testing.T, origin string) *EasyNews {
	t.Helper()
	e, err := NewEasyNews(origin, "easy-user", easyPass)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestEasyNewsSkipsUnrelatedFirstSet(t *testing.T) {
	var forms []map[string][]string
	page := easyPage(easyFile("a1", "Unrelated", "A"), easyFile("x", "loose", ""), easyFile("b1", code, "B"), easyFile("a2", code+"X", "A"), easyFile("b2", "vol", "B"))
	data, err := easyServer(t, page, nzb, &forms).find(context.Background(), code)
	if err != nil || string(data) != nzb || len(forms) != 1 {
		t.Fatalf("find: %v, %d NZB requests", err, len(forms))
	}
	// Base64 without padding: the code, "vol" and ".rar".
	want := map[string]string{"autoNZB": "1", "0&sig=" + easySig: "b1|VkM5TTVYMFZhQVNQZUsySTg:LnJhcg", "1&sig=" + easySig: "b2|dm9s:LnJhcg"}
	for key, value := range want {
		if got := forms[0][key]; len(got) != 1 || got[0] != value {
			t.Errorf("%s = %q, want %q", key, got, value)
		}
	}
	if len(forms[0]) != len(want) {
		t.Errorf("form has %d fields, want %d", len(forms[0]), len(want))
	}
}

func TestEasyNewsMatchesNZBSubject(t *testing.T) {
	page := easyPage(easyFile("a1", "Real Book", "A"), easyFile("b1", "Other", "B"))
	var forms []map[string][]string
	if data, err := easyServer(t, page, nzb, &forms).find(context.Background(), code); err != nil || string(data) != nzb {
		t.Fatalf("subject match: %v", err)
	}
	forms = nil
	_, err := easyServer(t, page, strings.ReplaceAll(nzb, code, "SomethingElse"), &forms).find(context.Background(), code)
	if !errors.Is(err, errNoMatch) || len(forms) != 1 {
		t.Fatalf("unrelated NZB: %v, %d requests", err, len(forms))
	}
}

func TestEasyNewsTakesNewestMatchingSet(t *testing.T) {
	var forms []map[string][]string
	page := easyPage(easyFile("new", code, "N"), easyFile("old", code, "O"))
	if _, err := easyServer(t, page, nzb, &forms).find(context.Background(), code); err != nil {
		t.Fatal(err)
	}
	if got := forms[0]["0&sig="+easySig]; len(got) != 1 || !strings.HasPrefix(got[0], "new|") {
		t.Fatalf("fetched %q", got)
	}
}

func TestEasyNewsSkipsThePostedNZB(t *testing.T) {
	var forms []map[string][]string
	page := easyPage(strings.Replace(easyFile("n", code, "N"), ".rar", ".nzb", 1), easyFile("book", code, "B"))
	if _, err := easyServer(t, page, nzb, &forms).find(context.Background(), code); err != nil {
		t.Fatal(err)
	}
	if got := forms[0]["0&sig="+easySig]; len(got) != 1 || !strings.HasPrefix(got[0], "book|") {
		t.Fatalf("fetched %q", got)
	}
}

func TestEasyNewsFailureFallsThrough(t *testing.T) {
	for want, handler := range map[string]http.HandlerFunc{
		"login refused":       func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) },
		"unavailable":         func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) },
		"page not recognised": func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") },
		"no match":            func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"data":[]}`) },
	} {
		server := httptest.NewServer(handler)
		var steps []grab.Step
		ctx := grab.With(context.Background(), func(s grab.Step) { steps = append(steps, s) })
		f := indexes{index: emptyIndex, binsearch: binsearchHit}.finder(t, nil, newEasy(t, server.URL), nil)
		data, err := f.Find(ctx, code)
		server.Close()
		if err != nil || string(data) != nzb {
			t.Errorf("%s: %v", want, err)
		}
		if len(steps) < 4 || steps[3].Text != "EasyNews: "+want {
			t.Errorf("%s: steps %+v", want, steps)
		}
	}
	dead := httptest.NewServer(nil)
	dead.Close()
	f := indexes{index: emptyIndex, binsearch: binsearchHit}.finder(t, nil, newEasy(t, dead.URL), nil)
	if _, err := f.Find(context.Background(), code); err != nil {
		t.Errorf("EasyNews down: %v", err)
	}
}

func TestEasyNewsSecretsStayOut(t *testing.T) {
	var forms []map[string][]string
	easy := easyServer(t, easyPage(easyFile("a", code, "A")), "<html>"+easySig+"</html>", &forms)
	var seen strings.Builder
	ctx := grab.With(context.Background(), func(s grab.Step) { seen.WriteString(s.Text + "\n") })
	_, err := indexes{index: emptyIndex, binsearch: emptyBinsearch}.finder(t, nil, easy, nil).Find(ctx, code)
	if err == nil {
		t.Fatal("expected a failure")
	}
	if want := "No index has this release. NZBIndex: no match; EasyNews: unusable NZB; Binsearch: no match." + hint; err.Error() != want {
		t.Errorf("error %q, want %q", err, want)
	}
	seen.WriteString(err.Error())
	for _, secret := range []string{"easy-user", easyPass, easySig, code} {
		if strings.Contains(seen.String(), secret) {
			t.Errorf("output holds %q", secret)
		}
	}
}

func TestEasyNewsRefusesRedirect(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed a redirect with the login") }))
	defer elsewhere.Close()
	server := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusFound))
	defer server.Close()
	if err := newEasy(t, server.URL).Check(context.Background()); !errors.Is(err, httpx.ErrRedirect) {
		t.Fatalf("redirect: %v", err)
	}
}
