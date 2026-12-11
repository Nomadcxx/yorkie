package abooklink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
)

type stubFinder struct {
	calls int
	got   string
	data  []byte
	err   error
}

func (f *stubFinder) Find(_ context.Context, code string) ([]byte, error) {
	f.calls++
	f.got = code
	if f.err != nil {
		return nil, f.err
	}
	if len(f.data) > 0 {
		return f.data, nil
	}
	return []byte("<nzb/>"), nil
}

func newTestProvider(t *testing.T, handler http.HandlerFunc, finder NZBFinder) (*Provider, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer abook_TEST" {
			t.Errorf("Authorization = %q, want Bearer abook_TEST", got)
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"code":"invalid_key","message":"bad"}}`)
			return
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q, want application/json", got)
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	p, err := New(srv.URL+"/book/", "abook_TEST", finder)
	if err != nil {
		t.Fatal(err)
	}
	p.http.Pace(0)
	return p, srv
}

func TestSearchUsesQAndMapsItems(t *testing.T) {
	var gotPath, gotRawQuery string
	var srvURL string
	p, srv := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotRawQuery = r.URL.RawQuery
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{{
				"id":        "108042",
				"url":       srvURL + "/d/108042-jules-verne",
				"subject":   "Jules Verne - 20,000 Leagues (1870)",
				"createdAt": "2026-12-01T10:00:00Z",
				"board":     map[string]any{"slug": "history-34", "name": "History", "child": nil},
				"book":      map[string]any{"title": "20,000 Leagues", "author": "Jules Verne"},
			}},
			"nextBefore": nil,
		})
	}, nil)
	srvURL = srv.URL

	entries, err := p.Search(context.Background(), "jules verne")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/abook/v1/books" || gotRawQuery != "limit=50&q=jules+verne" {
		t.Fatalf("request = %s?%s", gotPath, gotRawQuery)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	e := entries[0]
	if e.Source != "abooklink" || e.SourceID != "108042" || e.Kind != catalog.KindNZB ||
		e.Title != "Jules Verne - 20,000 Leagues (1870)" || e.Author != "Jules Verne" ||
		len(e.Categories) != 1 || e.Categories[0] != catalog.History ||
		e.SourceURL != srv.URL+"/d/108042-jules-verne" {
		t.Fatalf("entry = %+v", e)
	}
}

func TestSearchTrimsQueryTo120Characters(t *testing.T) {
	var gotQ string
	p, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		gotQ = r.URL.Query().Get("q")
		fmt.Fprint(w, `{"items":[],"nextBefore":null}`)
	}, nil)
	if _, err := p.Search(context.Background(), strings.Repeat("a", 200)); err != nil {
		t.Fatal(err)
	}
	if len([]rune(gotQ)) != 120 {
		t.Fatalf("q length = %d, want 120", len([]rune(gotQ)))
	}
}

func TestSearchIgnoresOffOriginURL(t *testing.T) {
	p, srv := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[{"id":"1","url":"https://evil.example/d/1","subject":"Book","board":{"slug":"history-34","name":"History"},"book":{"author":"A"}}],"nextBefore":null}`)
	}, nil)
	entries, err := p.Search(context.Background(), "book")
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
	if want := srv.URL + "/d/1"; entries[0].SourceURL != want {
		t.Fatalf("SourceURL = %q, want %q", entries[0].SourceURL, want)
	}
}

func TestLatestFollowsNextBeforeUpToThreePages(t *testing.T) {
	var calls int
	var cursors []string
	pages := []string{
		`{"items":[{"id":"40","subject":"D","board":{"slug":"science-fiction-7"},"book":{}},{"id":"30","subject":"C","board":{"slug":"science-fiction-7"},"book":{}}],"nextBefore":"30"}`,
		`{"items":[{"id":"30","subject":"C","board":{"slug":"science-fiction-7"},"book":{}},{"id":"20","subject":"B","board":{"slug":"science-fiction-7"},"book":{}}],"nextBefore":"20"}`,
		`{"items":[{"id":"10","subject":"A","board":{"slug":"science-fiction-7"},"book":{}}],"nextBefore":"10"}`,
		`{"items":[{"id":"5","subject":"Ignored","board":{"slug":"science-fiction-7"},"book":{}}],"nextBefore":null}`,
	}
	p, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("board") != "science-fiction-7" {
			t.Errorf("board = %q", r.URL.Query().Get("board"))
		}
		cursors = append(cursors, r.URL.Query().Get("before"))
		fmt.Fprint(w, pages[calls])
		calls++
	}, nil)

	entries, err := p.Latest(context.Background(), catalog.SciFi)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	if len(cursors) != 3 || cursors[0] != "" || cursors[1] != "30" || cursors[2] != "20" {
		t.Fatalf("cursors = %v", cursors)
	}
	if len(entries) != 4 {
		t.Fatalf("len(entries) = %d, want 4 deduplicated items", len(entries))
	}
}

func TestLatestStopsWhenCursorRepeats(t *testing.T) {
	var calls int
	p, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprint(w, `{"items":[{"id":"30","subject":"C","board":{"slug":"science-fiction-7"},"book":{}}],"nextBefore":"30"}`)
	}, nil)
	if _, err := p.Latest(context.Background(), catalog.SciFi); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestDetailsUsesDetailsThenBook(t *testing.T) {
	p, srv := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/abook/v1/books/10":
			fmt.Fprint(w, `{"item":{"id":"10","subject":"Title 10","board":{"slug":"history-34"},"book":{"author":"Auth","narrator":"Book Narrator","format":"MP3"},"details":{"narrator":"Detail Narrator","format":"M4B","sizeBytes":274726912,"description":"Desc 10","coverUrl":"javascript:x"}}}`)
		case "/api/abook/v1/books/11":
			fmt.Fprint(w, `{"item":{"id":"11","subject":"Title 11","board":{"slug":"history-34"},"book":{"author":"Auth","narrator":"Book Narrator","format":"MP3"},"details":{"narrator":null,"format":null,"sizeBytes":null,"description":null,"coverUrl":"https://covers.example/11.jpg"}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)

	e10, err := p.Details(context.Background(), catalog.Entry{Identity: catalog.Identity{Source: "abooklink", SourceID: "10"}})
	if err != nil {
		t.Fatal(err)
	}
	if e10.Narrator != "Detail Narrator" || e10.Format != "M4B" || e10.SizeBytes != 274726912 ||
		e10.Description != "Desc 10" || e10.CoverURL != "" || e10.SourceURL != srv.URL+"/d/10" {
		t.Fatalf("e10 = %+v", e10)
	}
	e11, err := p.Details(context.Background(), catalog.Entry{Identity: catalog.Identity{Source: "abooklink", SourceID: "11"}})
	if err != nil {
		t.Fatal(err)
	}
	if e11.Narrator != "Book Narrator" || e11.Format != "MP3" || e11.CoverURL != "https://covers.example/11.jpg" {
		t.Fatalf("e11 = %+v", e11)
	}
}

func TestArtifactUnlocksThenFindsNZB(t *testing.T) {
	var posts atomic.Int32
	finder := &stubFinder{data: []byte("<nzb>ok</nzb>")}
	p, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/abook/v1/books/108042/unlock" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		posts.Add(1)
		fmt.Fprint(w, `{"discussionId":"108042","postId":"107420","searchString":"opaque-search-code","password":"archive-secret","thanked":true}`)
	}, finder)

	art, err := p.Artifact(context.Background(), catalog.Entry{
		Identity: catalog.Identity{Source: "abooklink", SourceID: "108042"},
		Title:    "Glass Meridian",
	})
	if err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 || finder.calls != 1 || finder.got != "opaque-search-code" {
		t.Fatalf("posts=%d finder=%+v", posts.Load(), finder)
	}
	if art.Kind != catalog.KindNZB || art.Password != "archive-secret" || art.Filename != "Glass Meridian.nzb" {
		t.Fatalf("art = %+v", art)
	}
}

func TestArtifactRefusals(t *testing.T) {
	cases := []struct {
		status     int
		code       string
		retryAfter string
		want       string
	}{
		{401, "invalid_key", "", "abook.link key is invalid, expired or revoked"},
		{403, "insufficient_scope", "", `abook.link key cannot unlock; make a "Look up and unlock" key`},
		{403, "access_unavailable", "", "abook.link has turned off API access for this account"},
		{403, "thanks_forbidden", "", "abook.link does not let this account thank this release"},
		{404, "not_found", "", "abook.link release not found"},
		{422, "no_release", "", "this abook.link thread has no release to unlock"},
		{429, "unlock_limit", "18720", "abook.link daily unlock limit reached; try again in 5h12m"},
		{429, "rate_limited", "30", "abook.link rate limit reached; try again in 30s"},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			finder := &stubFinder{}
			p, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"error":{"code":%q,"message":"server detail"}}`, tc.code)
			}, finder)
			_, err := p.Artifact(context.Background(), catalog.Entry{Identity: catalog.Identity{Source: "abooklink", SourceID: "108042"}})
			if err == nil {
				t.Fatal("refusal succeeded")
			}
			if errors.Is(err, artifact.ErrResolutionUncertain) {
				t.Fatalf("refusal returned ErrResolutionUncertain: %v", err)
			}
			if finder.calls != 0 {
				t.Fatal("finder was called after refusal")
			}
			if got := catalog.SourceFailure(err); got != tc.want {
				t.Fatalf("SourceFailure = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestArtifactFailureAfterSendIsRetryable(t *testing.T) {
	const want = "abook.link may have recorded the thanks; confirming again is safe"
	cases := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"http 500", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"code":"server_error","message":"boom"}}`)
		}},
		{"dropped connection", func(w http.ResponseWriter, r *http.Request) {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Fatal("ResponseWriter does not support Hijacker")
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Fatal(err)
			}
			conn.Close()
		}},
		{"empty searchString", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"discussionId":"108042","postId":"1","searchString":"","password":null,"thanked":true}`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			finder := &stubFinder{}
			p, _ := newTestProvider(t, tc.handler, finder)
			_, err := p.Artifact(context.Background(), catalog.Entry{Identity: catalog.Identity{Source: "abooklink", SourceID: "108042"}})
			if err == nil {
				t.Fatal("expected error")
			}
			if errors.Is(err, artifact.ErrResolutionUncertain) {
				t.Fatalf("returned ErrResolutionUncertain: %v", err)
			}
			if finder.calls != 0 {
				t.Fatal("finder was called")
			}
			if got := catalog.SourceFailure(err); got != want {
				t.Fatalf("SourceFailure = %q, want %q", got, want)
			}
		})
	}
}

func TestArtifactNeedsAFinderFirst(t *testing.T) {
	var calls atomic.Int32
	p, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}, nil)
	if _, err := p.Artifact(context.Background(), catalog.Entry{Identity: catalog.Identity{Source: "abooklink", SourceID: "108042"}}); err == nil {
		t.Fatal("Artifact succeeded without a finder")
	}
	if calls.Load() != 0 {
		t.Fatalf("made %d requests without a finder", calls.Load())
	}
}

func TestCapabilitiesReadsScopes(t *testing.T) {
	cases := []struct {
		name           string
		status         int
		body           string
		wantSearch     bool
		wantUnlock     bool
		wantErrFailure string
	}{
		{"both", 200, `{"accountId":"1","scopes":["catalogue:read","releases:unlock"],"boards":[]}`, true, true, ""},
		{"search only", 200, `{"accountId":"1","scopes":["catalogue:read"],"boards":[]}`, true, false, ""},
		{"invalid key", 401, `{"error":{"code":"invalid_key","message":"bad"}}`, false, false, "abook.link key is invalid, expired or revoked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/abook/v1/capabilities" {
					t.Errorf("path = %q", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}, nil)
			search, unlock, err := p.Capabilities(context.Background())
			if tc.wantErrFailure != "" {
				if err == nil || catalog.SourceFailure(err) != tc.wantErrFailure {
					t.Fatalf("err = %v (SourceFailure=%q), want %q", err, catalog.SourceFailure(err), tc.wantErrFailure)
				}
				return
			}
			if err != nil || search != tc.wantSearch || unlock != tc.wantUnlock {
				t.Fatalf("Capabilities = (%t, %t, %v), want (%t, %t, nil)", search, unlock, err, tc.wantSearch, tc.wantUnlock)
			}
		})
	}
}

func TestNewRejectsBadKeys(t *testing.T) {
	_, err := New("https://abook.link/", "nope", nil)
	if err == nil {
		t.Fatal("New accepted key without abook_ prefix")
	}
	if strings.Contains(err.Error(), "nope") {
		t.Fatalf("error exposed key: %v", err)
	}
}

func TestArtifactUnlockWithoutPasswordUsesFallbackFilename(t *testing.T) {
	finder := &stubFinder{}
	p, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"discussionId":"108042","postId":"107420","searchString":"only-search","password":null,"thanked":false}`)
	}, finder)
	art, err := p.Artifact(context.Background(), catalog.Entry{
		Identity: catalog.Identity{Source: "abooklink", SourceID: "108042"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if art.Password != "" || art.Filename != "abooklink-108042.nzb" || finder.got != "only-search" {
		t.Fatalf("art=%+v finder=%+v", art, finder)
	}
}
