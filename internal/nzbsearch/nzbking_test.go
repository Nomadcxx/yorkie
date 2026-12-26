package nzbsearch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/grab"
	"github.com/Nomadcxx/yorkie/internal/httpx"
)

const (
	kingHit  = "60f60fc22df7583b0e42e96f"
	kingPass = "king pass&1"
	kingNone = `<p>Your search criteria did not match any documents.</p>`
)

func kingRow(id, subject, parts string) string {
	return fmt.Sprintf(`<div class='search-result'><div class='search-select'><input type="checkbox" name="nzb" value=%q></div><div class='search-subject'>
[1/2] &quot;%s.par2&quot; yEnc
<br><a href="/nzb:%s/">NZB</a> parts:

 %s
 size: 578MB</div></div>`, id, subject, id, parts)
}

// kingSite mirrors NZBKing: anyone may search, but only a session from the
// sign-in form is offered NZBs.
type kingSite struct {
	results, reply string // reply is the sign-in answer; empty checks the login
	signIns        int
	expired        bool // forget the session before the next search
	paths          []string
}

func (s *kingSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.paths = append(s.paths, r.URL.Path)
	cookie, _ := r.Cookie("sessionid")
	in := cookie != nil && cookie.Value == fmt.Sprint(s.signIns) && !s.expired
	switch {
	case r.URL.Path == "/signin.html":
		http.SetCookie(w, &http.Cookie{Name: "csrftoken", Value: "tok", Path: "/"})
		fmt.Fprint(w, `<form method="post" action="/signin/"><input name="user"><input type="hidden" name="csrfmiddlewaretoken" value="tok"></form>`)
	case r.URL.Path == "/signin/":
		csrf, _ := r.Cookie("csrftoken")
		if r.Method != http.MethodPost || csrf == nil || r.PostFormValue("csrfmiddlewaretoken") != "tok" || r.Header.Get("Referer") != "http://"+r.Host+"/signin.html" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case s.reply != "":
			fmt.Fprint(w, s.reply)
		case r.PostFormValue("user") == "king-user" && r.PostFormValue("current-password") == kingPass:
			s.signIns++
			s.expired = false
			http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: fmt.Sprint(s.signIns), Path: "/"})
			fmt.Fprint(w, `{"status": 0}`)
		default:
			fmt.Fprint(w, `{"status": 2}`)
		}
	case r.URL.Path == "/search/":
		page := s.results
		if q := r.URL.Query().Get("q"); strings.Contains(q, " - ") && !(strings.HasPrefix(q, `"`) && strings.HasSuffix(q, `"`)) {
			page = kingRow("000000000000000000000009", "Unrelated", "1/1") // a bare dash excludes the code
		}
		if page != kingNone && page != "" && page[0] != '!' {
			page = `<form id="nzblist"><div class='search-results'><div class='search-result'><div class='search-subject-hdr'>Subject</div></div>` + page + `</div></form>`
		}
		if !in {
			page = strings.NewReplacer(`name="nzb"`, "", "/nzb:", "/x:").Replace(page) + `<a href="/signin.html" id="signin">Sign in</a>`
		}
		fmt.Fprint(w, page)
	case r.URL.Path == "/nzb:"+kingHit+"/" && in:
		fmt.Fprint(w, nzb)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *kingSite) client(t *testing.T, password string) *NZBKing {
	t.Helper()
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	k, err := NewNZBKing(server.URL, "king-user", password)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// The first lookup signs in, later ones reuse the session, and an expired one
// is renewed.
func TestNZBKingSignsInWhenNeeded(t *testing.T) {
	site := &kingSite{results: kingRow(kingHit, code, "821/821") +
		kingRow("000000000000000000000001", code+"X", "9/9") + kingRow("000000000000000000000002", code, "8/9")}
	k := site.client(t, kingPass)
	for i, want := range []int{1, 1, 2} {
		site.expired = i == 2
		if data, err := k.find(context.Background(), code); err != nil || string(data) != nzb {
			t.Fatalf("lookup %d: %v", i, err)
		}
		if site.signIns != want {
			t.Fatalf("lookup %d: %d sign-ins, want %d", i, site.signIns, want)
		}
	}
}

// Some codes are "abook.link - <token>"; the dash must not exclude the token.
func TestNZBKingQuotesTheCode(t *testing.T) {
	const dashed = "abook.link - " + code
	site := &kingSite{results: kingRow(kingHit, dashed+` - [02/14] - &quot;`+code, "726/726")}
	if data, err := site.client(t, kingPass).find(context.Background(), dashed); err != nil || string(data) != nzb {
		t.Fatal(err)
	}
}

func TestNZBKingMissNeedsNoSignIn(t *testing.T) {
	site := &kingSite{results: kingNone}
	if _, err := site.client(t, kingPass).find(context.Background(), code); !errors.Is(err, errNoMatch) || !slices.Equal(site.paths, []string{"/search/"}) {
		t.Fatalf("%v after %v", err, site.paths)
	}
}

func TestNZBKingCheck(t *testing.T) {
	if err := (&kingSite{}).client(t, kingPass).Check(context.Background()); err != nil {
		t.Errorf("good login: %v", err)
	}
	if err := (&kingSite{}).client(t, "wrong").Check(context.Background()); !errors.Is(err, httpx.ErrUnauthorized) {
		t.Errorf("bad login: %v", err)
	}
	if err := (&kingSite{reply: `{"status": 3}`}).client(t, kingPass).Check(context.Background()); !errors.Is(err, httpx.ErrTemporary) {
		t.Errorf("service down: %v", err)
	}
	if err := (&kingSite{reply: "<html>"}).client(t, kingPass).Check(context.Background()); err == nil || err.Error() != "NZBKing returned an unexpected reply" {
		t.Errorf("changed reply: %v", err)
	}
}

// Every NZBKing failure moves on to the next index, says why, and keeps the
// login and the code out of the text.
func TestNZBKingFailureFallsThrough(t *testing.T) {
	hit := kingRow(kingHit, code, "1/1")
	for name, c := range map[string]struct {
		site           *kingSite
		password, want string
	}{
		"bad login":      {&kingSite{results: hit}, "wrong-pass", "login refused"},
		"login ignored":  {&kingSite{results: hit, reply: `{"status": 0}`}, kingPass, "login refused"},
		"no results":     {&kingSite{results: kingNone}, kingPass, "no match"},
		"two posts":      {&kingSite{results: hit + kingRow("000000000000000000000001", code, "1/1")}, kingPass, "several matches"},
		"NZB withheld":   {&kingSite{results: strings.Replace(hit, `name="nzb"`, "", 1)}, kingPass, "page not recognised"},
		"other page":     {&kingSite{results: "!maintenance"}, kingPass, "page not recognised"},
		"download fails": {&kingSite{results: kingRow("000000000000000000000001", code, "1/1")}, kingPass, "unavailable"},
	} {
		var steps []grab.Step
		var seen strings.Builder
		ctx := grab.With(context.Background(), func(s grab.Step) { steps = append(steps, s); seen.WriteString(s.Text) })
		f := indexes{index: indexPage(indexRow(indexHit, code, true))}.finder(t, c.site.client(t, c.password), nil, nil)
		if data, err := f.Find(ctx, code); err != nil || string(data) != nzb {
			t.Errorf("%s: %v", name, err)
		}
		if len(steps) != 4 || steps[1].Text != "NZBKing: "+c.want || steps[3].Text != "Found on NZBIndex" {
			t.Errorf("%s: steps %+v", name, steps)
		}
		for _, secret := range []string{"king-user", c.password, code} {
			if strings.Contains(seen.String(), secret) {
				t.Errorf("%s: output holds a secret", name)
			}
		}
	}
}

func TestFindOrder(t *testing.T) {
	var forms []map[string][]string
	easy := easyServer(t, easyPage(), nzb, &forms)
	king := (&kingSite{results: kingNone}).client(t, kingPass)
	_, err := indexes{index: emptyIndex, binsearch: emptyBinsearch}.finder(t, king, easy, nil).Find(context.Background(), code)
	if want := "No index has this release. NZBKing: no match; NZBIndex: no match; EasyNews: no match; Binsearch: no match."; err == nil || err.Error() != want {
		t.Fatalf("%v\nwant %s", err, want)
	}
}
