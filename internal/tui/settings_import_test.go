package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Nomadcxx/yorkie/internal/arrimport"
	"github.com/Nomadcxx/yorkie/internal/config"
)

// importSpy is a Services.Import double. block, when set, holds the call
// until it is closed, so tests can render the fetching state.
type importSpy struct {
	calls    int
	kind     string
	url      string
	key      string
	indexers []arrimport.IndexerOffer
	clients  []arrimport.ClientOffer
	err      error
	block    chan struct{}
}

func (spy *importSpy) services() Services {
	return Services{Import: func(_ context.Context, kind, baseURL, apiKey string) ([]arrimport.IndexerOffer, []arrimport.ClientOffer, error) {
		spy.calls++
		spy.kind, spy.url, spy.key = kind, baseURL, apiKey
		if spy.block != nil {
			<-spy.block
		}
		return spy.indexers, spy.clients, spy.err
	}}
}

// typeInto types each character of s on the current import row.
func typeInto(t *testing.T, s *settingsModel, svc Services, text string) {
	t.Helper()
	for _, ch := range text {
		pressSettings(t, s, svc, string(ch))
	}
}

// The offers screen ticks entries, and Enter adds the ticked ones: same-URL
// indexers are skipped by the update test, so here every add is fresh. Names
// slug from the service label, clash over existing indexers, land without a
// colour, and a NeedsKey offer marks its empty API key row "enter this".
func TestImportAddsTickedIndexers(t *testing.T) {
	spy := &importSpy{indexers: []arrimport.IndexerOffer{
		{Name: "NZBgeek", URL: "https://api.nzbgeek.info", APIKey: "feedkey", Categories: []int{3030}},
		{Name: "altHUB", URL: "https://api.althub.co.za", Categories: []int{3030}, NeedsKey: true},
	}}
	cfg := config.Default()
	cfg.Indexers = []config.Indexer{{Name: "nzbgeek", Label: "NZBgeek", URL: "https://other.example", APIKey: "k", Categories: []int{3030}}}
	s := newSettings(cfg)
	s.section = secIndexers
	svc := spy.services()

	pressSettings(t, &s, svc, "i")
	if s.imp == nil {
		t.Fatal("i did not open the import form")
	}
	view := settingsView(s, 100, 24)
	for _, want := range []string{"Import", "Kind", "URL", "API key", "Fetch", "prowlarr"} {
		if !strings.Contains(view, want) {
			t.Fatalf("import form lacks %q:\n%s", want, view)
		}
	}
	if got, want := s.hints(), "↑↓ move · enter fetch · esc close"; got != want {
		t.Fatalf("import hints = %q, want %q", got, want)
	}
	// The choice cycles with wrap.
	pressSettings(t, &s, svc, "left")
	if s.imp.kind != "radarr" {
		t.Fatalf("left from prowlarr = %q, want radarr", s.imp.kind)
	}
	pressSettings(t, &s, svc, "right", "right")
	if s.imp.kind != "sonarr" {
		t.Fatalf("kind = %q, want sonarr", s.imp.kind)
	}
	pressSettings(t, &s, svc, "down") // URL row
	typeInto(t, &s, svc, "https://sonarr.test")
	pressSettings(t, &s, svc, "down") // API key row
	typeInto(t, &s, svc, "formkey")
	if view := settingsView(s, 100, 24); strings.Contains(view, "formkey") {
		t.Fatal("the typed API key is rendered")
	}
	pressSettings(t, &s, svc, "down", "enter") // Fetch
	if spy.calls != 1 || spy.kind != "sonarr" || spy.url != "https://sonarr.test" || spy.key != "formkey" {
		t.Fatalf("import seam call = %d (%q %q)", spy.calls, spy.kind, spy.url)
	}
	if !s.imp.offers {
		t.Fatal("the offers list did not arrive")
	}
	view = settingsView(s, 100, 24)
	for _, want := range []string{"[ ] NZBgeek", "https://api.nzbgeek.info", "[ ] altHUB", "key needed"} {
		if !strings.Contains(view, want) {
			t.Fatalf("offers lack %q:\n%s", want, view)
		}
	}
	if got, want := s.hints(), "↑↓ move · space tick · enter add · esc cancel"; got != want {
		t.Fatalf("offers hints = %q, want %q", got, want)
	}
	pressSettings(t, &s, svc, " ", "down", " ", "enter") // tick both, add
	if s.imp != nil {
		t.Fatal("import stayed open after adding")
	}
	if len(s.draft.Indexers) != 3 {
		t.Fatalf("%d indexers, want 3", len(s.draft.Indexers))
	}
	added := s.draft.Indexers[1]
	if added.Name != "nzbgeek-2" || added.Label != "NZBgeek" || added.URL != "https://api.nzbgeek.info" ||
		added.APIKey != "feedkey" || len(added.Categories) != 1 || added.Categories[0] != 3030 || added.Colour != "" {
		t.Fatalf("first added indexer = %+v", added)
	}
	keyed := s.draft.Indexers[2]
	if keyed.Name != "althub" || keyed.Label != "altHUB" || keyed.APIKey != "" {
		t.Fatalf("NeedsKey indexer = %+v", keyed)
	}
	if !s.needSecret[indexerTarget+"althub\x00API key"] {
		t.Fatal("the NeedsKey API key row is not marked")
	}
	if s.section != secIndexers || s.field != 1 || s.open != -1 || s.listFocus {
		t.Fatalf("focus = section %d field %d open %d list %v", s.section, s.field, s.open, s.listFocus)
	}
	// The marked row says "enter this" until the key is filled.
	s.open, s.field = 2, 6 // the open indexer's API key row
	if view := settingsView(s, 100, 24); !strings.Contains(view, "enter this") {
		t.Fatalf("no enter-this marker:\n%s", view)
	}
	pressSettings(t, &s, Services{}, "enter")
	typeInto(t, &s, Services{}, "typed")
	pressSettings(t, &s, Services{}, "enter")
	if s.draft.Indexers[2].APIKey != "typed" {
		t.Fatalf("typed key = %q", s.draft.Indexers[2].APIKey)
	}
	if view := settingsView(s, 100, 24); strings.Contains(view, "enter this") {
		t.Fatalf("the marker survived filling:\n%s", view)
	}
	// The save prompt lists the imported, untested services.
	pressSettings(t, &s, svc, "ctrl+s")
	if s.confirming != confirmSave || !strings.Contains(s.confirmText, "untested: NZBgeek, altHUB") {
		t.Fatalf("save confirmation = %q", s.confirmText)
	}
	s.confirming = confirmNone
}

// An offer whose URL matches an existing indexer (ignoring a trailing /)
// updates that entry instead of adding a second one: the label and
// categories follow the offer, a key only when the offer carries one, and
// the name and colour stay.
func TestImportUpdatesSameURL(t *testing.T) {
	spy := &importSpy{indexers: []arrimport.IndexerOffer{
		{Name: "NZBgeek", URL: "https://api.nzbgeek.info/api/", APIKey: "newfeed", Categories: []int{3030, 7010}},
		{Name: "OldName", URL: "https://alt.example/"},
	}}
	cfg := config.Default()
	cfg.Indexers = []config.Indexer{
		{Name: "nzbgeek", Label: "old label", URL: "https://api.nzbgeek.info/api", APIKey: "oldfeed", Categories: []int{5000}, Colour: "#ff8800"},
		{Name: "alt", Label: "keep", URL: "https://alt.example", APIKey: "altkey", Categories: []int{3030}},
	}
	s := newSettings(cfg)
	s.section = secIndexers
	svc := spy.services()

	pressSettings(t, &s, svc, "i")
	pressSettings(t, &s, svc, "right")                         // sonarr
	pressSettings(t, &s, svc, "down", "down", "down", "enter") // fetch without URL or key
	pressSettings(t, &s, svc, " ", "down", " ", "enter")
	if len(s.draft.Indexers) != 2 {
		t.Fatalf("%d indexers after import, want 2", len(s.draft.Indexers))
	}
	first := s.draft.Indexers[0]
	if first.Name != "nzbgeek" || first.Label != "NZBgeek" || first.APIKey != "newfeed" ||
		first.Colour != "#ff8800" || len(first.Categories) != 2 || first.Categories[1] != 7010 {
		t.Fatalf("updated indexer = %+v", first)
	}
	kept := s.draft.Indexers[1]
	if kept.Label != "OldName" || kept.APIKey != "altkey" ||
		len(kept.Categories) != 1 || kept.Categories[0] != 3030 {
		t.Fatalf("keyless offer changed %+v", kept)
	}
	if s.field != 0 {
		t.Fatalf("focus = field %d, want the first updated indexer", s.field)
	}
}

// A client offer for a filled slot asks before replacing; y replaces
// URL, username and password while Yorkie keeps its category and path
// root, n leaves the slot alone. An empty slot fills without asking.
func TestImportAsksBeforeReplacingClient(t *testing.T) {
	clients := []arrimport.ClientOffer{
		{Kind: "qbittorrent", Name: "QB", URL: "http://192.168.1.5:8080", Username: "admin", Password: "pw"},
		{Kind: "sabnzbd", Name: "SAB", URL: "http://sab:8080", APIKey: "sabkey"},
	}
	run := func(t *testing.T, answer string) *settingsModel {
		t.Helper()
		spy := &importSpy{clients: clients}
		cfg := config.Default()
		cfg.QBittorrentURL = "http://localhost:8080"
		cfg.QBittorrentUsername = "u0"
		cfg.QBittorrentPassword = "p0"
		cfg.QBittorrentCategory = "audiobooks"
		cfg.QBittorrentPathRoot = "/mnt/qb"
		s := newSettings(cfg)
		s.section = secDownloaders
		svc := spy.services()
		pressSettings(t, &s, svc, "i")
		pressSettings(t, &s, svc, "right") // sonarr
		pressSettings(t, &s, svc, "down", "down", "down", "enter")
		pressSettings(t, &s, svc, " ", "down", " ", "enter")
		if s.imp == nil {
			t.Fatal("a filled slot was replaced without asking")
		}
		want := "Replace qBittorrent http://localhost:8080 with http://192.168.1.5:8080? y/n"
		if view := settingsView(s, 100, 24); !strings.Contains(view, want) {
			t.Fatalf("no replace prompt (want %q):\n%s", want, view)
		}
		if got, want := s.hints(), "y replace · n skip · esc close"; got != want {
			t.Fatalf("prompt hints = %q, want %q", got, want)
		}
		if s.draft.QBittorrentURL != "http://localhost:8080" {
			t.Fatal("the draft changed before the answer")
		}
		// The SABnzbd slot is empty, so its offer filled already.
		if s.draft.SABnzbdURL != "http://sab:8080" || s.draft.SABnzbdAPIKey != "sabkey" {
			t.Fatalf("the empty SABnzbd slot = %q %q", s.draft.SABnzbdURL, s.draft.SABnzbdAPIKey)
		}
		pressSettings(t, &s, svc, answer)
		return &s
	}
	if s := run(t, "y"); s.draft.QBittorrentURL != "http://192.168.1.5:8080" ||
		s.draft.QBittorrentUsername != "admin" || s.draft.QBittorrentPassword != "pw" ||
		s.draft.QBittorrentCategory != "audiobooks" || s.draft.QBittorrentPathRoot != "/mnt/qb" {
		t.Fatalf("y answered: qb = %q %q %q %q %q", s.draft.QBittorrentURL, s.draft.QBittorrentUsername,
			s.draft.QBittorrentPassword, s.draft.QBittorrentCategory, s.draft.QBittorrentPathRoot)
	} else if s.imp != nil {
		t.Fatal("import stayed open after the last answer")
	} else if s.section != secDownloaders || s.field != 0 {
		t.Fatalf("focus = section %d field %d, want the qBittorrent URL row", s.section, s.field)
	}
	if s := run(t, "n"); s.draft.QBittorrentURL != "http://localhost:8080" ||
		s.draft.QBittorrentUsername != "u0" || s.imp != nil {
		t.Fatal("n did not leave the qBittorrent slot alone")
	}
}

// The form's API key is fuel for the fetch only: it never reaches the
// draft, a result, or the screen at any width, in any import phase.
func TestImportCredentialsNotKept(t *testing.T) {
	const canary = "canaryKEY42"
	spy := &importSpy{
		indexers: []arrimport.IndexerOffer{{Name: "altHUB", URL: "https://api.althub.co.za", Categories: []int{3030}, NeedsKey: true}},
		clients:  []arrimport.ClientOffer{{Kind: "sabnzbd", Name: "SAB", URL: "http://sab:8080", Username: "u", NeedsSecret: true}},
	}
	cfg := config.Default()
	cfg.SABnzbdURL = "http://old-sab:8080"
	s := newSettings(cfg)
	svc := spy.services()

	check := func(state string) {
		t.Helper()
		if strings.Contains(fmt.Sprintf("%+v", *s.draft), canary) {
			t.Fatalf("%s: the draft holds the form key", state)
		}
		if strings.Contains(fmt.Sprintf("%v", s.results), canary) {
			t.Fatalf("%s: a result holds the form key", state)
		}
		for _, w := range []int{50, 80, 100, 140} {
			if view := settingsView(s, w, 24); strings.Contains(view, canary) {
				t.Fatalf("%s: the form key is rendered at width %d", state, w)
			}
		}
	}

	s.section = secIndexers
	pressSettings(t, &s, svc, "i")
	pressSettings(t, &s, svc, "right", "down")
	typeInto(t, &s, svc, "https://sonarr.test")
	pressSettings(t, &s, svc, "down")
	typeInto(t, &s, svc, canary)
	check("form")
	pressSettings(t, &s, svc, "down", "enter")
	check("offers")
	pressSettings(t, &s, svc, " ", "enter")
	if len(s.draft.Indexers) != 1 || s.draft.Indexers[0].APIKey != "" {
		t.Fatalf("the keyless offer left %+v", s.draft.Indexers)
	}
	check("applied")

	s.section = secDownloaders
	pressSettings(t, &s, svc, "i")              // kind defaults back to prowlarr
	pressSettings(t, &s, svc, "right", "right") // radarr
	pressSettings(t, &s, svc, "down", "down")
	typeInto(t, &s, svc, canary)
	pressSettings(t, &s, svc, "down", "enter")
	pressSettings(t, &s, svc, " ", "enter") // the filled slot queues a prompt
	check("replace prompt")
	pressSettings(t, &s, svc, "y")
	check("replaced")
	if s.imp != nil {
		t.Fatal("import did not close after the last answer")
	}
	if s.draft.SABnzbdURL != "http://sab:8080" || s.draft.SABnzbdAPIKey != "" || s.draft.SABnzbdPassword != "" {
		t.Fatalf("replaced slot = %q key %q pw %q", s.draft.SABnzbdURL, s.draft.SABnzbdAPIKey, s.draft.SABnzbdPassword)
	}
	if !s.needSecret["sabnzbd\x00API key"] || !s.needSecret["sabnzbd\x00Password"] {
		t.Fatal("the NeedsSecret rows are not marked")
	}
	// Import values are gone, not just hidden.
	s.section = secIndexers
	pressSettings(t, &s, svc, "i")
	if s.imp.kind != "prowlarr" || s.imp.url != "" || s.imp.key != "" {
		t.Fatal("the previous import's values survived")
	}
	pressSettings(t, &s, svc, "esc")
}

// Prowlarr serves indexers, so from the Downloaders section the form says
// there is nothing to fetch and Fetch never calls the seam.
func TestImportProwlarrHasNoClients(t *testing.T) {
	spy := &importSpy{}
	s := newSettings(config.Default())
	s.section = secDownloaders
	svc := spy.services()
	pressSettings(t, &s, svc, "i")
	if view := settingsView(s, 100, 24); !strings.Contains(view, "Prowlarr has no download clients to import") {
		t.Fatalf("no prowlarr notice:\n%s", view)
	}
	pressSettings(t, &s, svc, "down", "down", "down", "enter")
	if spy.calls != 0 {
		t.Fatal("the seam ran for a kind with no clients")
	}
	if s.imp == nil {
		t.Fatal("the failed fetch closed the import")
	}
}

// Esc closes the import without touching the draft; i is inert while an
// editor is open and while the list pane has the keys.
func TestImportClosesOnEscWithoutChanges(t *testing.T) {
	spy := &importSpy{}
	svc := spy.services()
	s := newSettings(config.Default())
	s.section = secIndexers
	pressSettings(t, &s, svc, "i")
	pressSettings(t, &s, svc, "down")
	typeInto(t, &s, svc, "https://x.test")
	pressSettings(t, &s, svc, "down")
	typeInto(t, &s, svc, "k")
	if !s.consumesEsc() {
		t.Fatal("esc at rest in the import form belongs to the app")
	}
	pressSettings(t, &s, svc, "esc")
	if s.imp != nil {
		t.Fatal("esc did not close the import")
	}
	if s.dirty() {
		t.Fatal("the import touched the draft")
	}
	if spy.calls != 0 {
		t.Fatal("the seam ran without Fetch")
	}

	// Inside a field editor, i types instead of importing.
	s.section, s.field = secSources, 0
	pressSettings(t, &s, Services{}, "enter")
	pressSettings(t, &s, Services{}, "i")
	pressSettings(t, &s, Services{}, "enter")
	if s.imp != nil {
		t.Fatal("i opened the import inside an editor")
	}
	if s.draft.AbookURL != "i" {
		t.Fatalf("the editor typed %q, want i", s.draft.AbookURL)
	}

	// With the list pane focused, i does nothing.
	s.listFocus = true
	pressSettings(t, &s, svc, "i")
	if s.imp != nil {
		t.Fatal("i opened the import from the list pane")
	}
}

// A failed fetch shows the error wrapped onto at most three lines, keeps
// the form open, and typing still edits the fields.
func TestImportErrorKeepsFormOpen(t *testing.T) {
	long := errors.New(strings.Repeat("unreachable service endpoint ", 8))
	spy := &importSpy{err: long}
	s := newSettings(config.Default())
	s.section = secIndexers
	svc := spy.services()
	pressSettings(t, &s, svc, "i", "right")
	pressSettings(t, &s, svc, "down", "down", "down", "enter")
	if s.imp == nil || s.imp.offers {
		t.Fatal("the error closed the form or opened offers")
	}
	if s.err != long.Error() {
		t.Fatalf("err = %q", s.err)
	}
	if n := len(s.noteLines(60, style{noColor: true})); n > 3 {
		t.Fatalf("%d error lines at width 60, want at most 3", n)
	}
	view := settingsView(s, 60, 24)
	if !strings.Contains(view, "unreachable") {
		t.Fatalf("no error on screen:\n%s", view)
	}
	pressSettings(t, &s, svc, "up", "up") // back on the URL row
	typeInto(t, &s, svc, "x")
	if s.imp.url == "" || !strings.Contains(s.imp.url, "x") {
		t.Fatal("typing stopped working after the error")
	}
}

// While the seam is in flight the form reads "fetching…", and esc still
// closes it.
func TestImportShowsFetching(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	spy := &importSpy{block: release}
	s := newSettings(config.Default())
	s.section = secIndexers
	svc := spy.services()
	pressSettings(t, &s, svc, "i", "right", "down", "down", "down", "enter")
	if view := settingsView(s, 100, 24); !strings.Contains(view, "fetching…") {
		t.Fatalf("no fetching line:\n%s", view)
	}
	pressSettings(t, &s, svc, "enter") // a second Enter does nothing
	pressSettings(t, &s, svc, "esc")
	if s.imp != nil {
		t.Fatal("esc did not close a fetch in flight")
	}
	// The late answer is dropped with the import gone.
	msg := importDoneMsg{id: 1, indexers: []arrimport.IndexerOffer{{Name: "X"}}}
	if s2, _ := s.update(msg, svc); s2.imp != nil {
		t.Fatal("a finished import reopened itself")
	}
}

// Ticking a second client of one kind notes that only the first is used,
// and applying honours that.
func TestImportFirstClientOnlyNote(t *testing.T) {
	spy := &importSpy{clients: []arrimport.ClientOffer{
		{Kind: "qbittorrent", Name: "QB one", URL: "http://one:8080"},
		{Kind: "qbittorrent", Name: "QB two", URL: "http://two:8080"},
	}}
	s := newSettings(config.Default())
	s.section = secDownloaders
	svc := spy.services()
	pressSettings(t, &s, svc, "i", "right", "down", "down", "down", "enter")
	pressSettings(t, &s, svc, " ", "down", " ")
	view := settingsView(s, 100, 24)
	if !strings.Contains(view, "only the first qBittorrent client is used") {
		t.Fatalf("no first-client note:\n%s", view)
	}
	pressSettings(t, &s, svc, "enter")
	if s.imp != nil {
		t.Fatal("import stayed open after filling the empty slot")
	}
	if s.draft.QBittorrentURL != "http://one:8080" {
		t.Fatalf("qb URL = %q, want the first ticked offer", s.draft.QBittorrentURL)
	}
}

// Left and right stay inside the form fields, ctrl+u clears one, and a
// detached visit drops the import with the rest of the transient state.
func TestImportFieldKeysAndDetaching(t *testing.T) {
	spy := &importSpy{}
	svc := spy.services()
	s := newSettings(config.Default())
	s.section = secIndexers
	pressSettings(t, &s, svc, "i", "down")
	typeInto(t, &s, svc, "abc")
	pressSettings(t, &s, svc, "right") // stays on the URL row
	if s.imp.row != 1 {
		t.Fatalf("row = %d after right on a text row", s.imp.row)
	}
	pressSettings(t, &s, svc, "backspace")
	if s.imp.url != "ab" {
		t.Fatalf("url = %q after backspace", s.imp.url)
	}
	pressSettings(t, &s, svc, "ctrl+u")
	if s.imp.url != "" {
		t.Fatalf("url = %q after ctrl+u", s.imp.url)
	}
	s = s.detached()
	if s.imp != nil {
		t.Fatal("detaching kept the import open")
	}
	if s.dirty() {
		t.Fatal("detaching changed the draft")
	}
}

// The import states fit narrow and wide terminals.
func TestImportFitsStates(t *testing.T) {
	spy := &importSpy{
		indexers: []arrimport.IndexerOffer{
			{Name: "a very long indexer name here", URL: "https://a-very-long-indexer-host.example.com/api/t/query", NeedsKey: true},
		},
		clients: []arrimport.ClientOffer{
			{Kind: "sabnzbd", Name: "a long sabnzbd client name", URL: "http://a-long-host.example.internal:8080/sab", NeedsSecret: true},
		},
	}
	svc := spy.services()
	for _, dest := range []int{secIndexers, secDownloaders} {
		s := newSettings(config.Default())
		s.section = dest
		pressSettings(t, &s, svc, "i")
		pressSettings(t, &s, svc, "right") // sonarr answers both sections
		check := func(state string) {
			t.Helper()
			for _, size := range [][2]int{{40, 23}, {60, 23}, {80, 23}, {100, 23}, {140, 30}, {220, 40}} {
				lines := s.view(size[0], size[1], style{noColor: true})
				if len(lines) > size[1] {
					t.Fatalf("%s dest %d at %v: %d lines", state, dest, size, len(lines))
				}
				for _, l := range lines {
					if got := cells(l); got > size[0] {
						t.Fatalf("%s dest %d at %v: %d cells in %q", state, dest, size, got, l)
					}
				}
			}
		}
		check("form")
		pressSettings(t, &s, svc, "down")
		typeInto(t, &s, svc, "https://service.test/with/a/long/path")
		pressSettings(t, &s, svc, "down")
		typeInto(t, &s, svc, "kk")
		check("typed")
		pressSettings(t, &s, svc, "down", "enter")
		if !s.imp.offers {
			t.Fatalf("no offers for dest %d", dest)
		}
		pressSettings(t, &s, svc, " ")
		check("offers")
		if dest == secDownloaders {
			cfg := s.draft
			cfg.SABnzbdURL = "http://old:8080"
			pressSettings(t, &s, svc, "enter") // filled slot: a prompt
			if s.imp == nil || len(s.imp.replace) == 0 {
				t.Fatal("the filled slot did not ask")
			}
			check("replace")
		}
	}
}

// At the app level the import holds its keys: the quit bound types into
// the form instead of leaving, esc closes the import before it leaves the
// screen, and an F-key detaches everything.
func TestImportAppLevelKeys(t *testing.T) {
	spy := &importSpy{}
	cfg := config.Default()
	cfg.Exists = true
	app := NewApp(cfg, true).WithServices(context.Background(), spy.services())
	app = pumpApp(t, app, tea.WindowSizeMsg{Width: 120, Height: 24})
	app = pressApp(t, app, "f5", "tab", "down", "enter", "i")
	if app.settings.imp == nil {
		t.Fatal("i did not open the import on the Settings screen")
	}
	app = pressApp(t, app, "q")
	if app.settings.imp == nil || app.discarding || app.quitting {
		t.Fatal("the quit key left or quit with the import open")
	}
	app = pressApp(t, app, "esc")
	if app.settings.imp != nil {
		t.Fatal("esc did not close the import")
	}
	if app.screen != screenSettings {
		t.Fatalf("esc left Settings too: screen %d", app.screen)
	}
	app = pressApp(t, app, "i", "f2")
	if app.settings.imp != nil {
		t.Fatal("an F-key left the import open")
	}
}

// The setup screen hosts the same model, so its quit guard must cover the
// import too.
func TestSetupImportHoldsQuit(t *testing.T) {
	spy := &importSpy{}
	m, _ := NewSetup(config.Default(), true, spy.services()).
		Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	sm := m.(setupModel)
	sm.settings.section = secIndexers
	m, _ = sm.Update(keyMsg("i"))
	sm = m.(setupModel)
	if sm.settings.imp == nil {
		t.Fatal("i did not open the import in setup")
	}
	m, cmd := sm.Update(keyMsg("q"))
	sm = m.(setupModel)
	if cmd != nil {
		t.Fatal("the quit key fired with the import open")
	}
	if sm.settings.imp == nil || sm.discarding {
		t.Fatal("the quit key left the import")
	}
	m, cmd = sm.Update(keyMsg("ctrl+c"))
	if cmd == nil {
		t.Fatal("ctrl+c stopped working")
	}
}

// The section hints gained the import key.
func TestImportHintsAndEscOwnership(t *testing.T) {
	s := newSettings(config.Default())
	s.section = secIndexers
	if got, want := s.hints(), "↑↓ move · enter edit · a add · x remove · i import · t test · ctrl+s save · esc back"; got != want {
		t.Fatalf("indexer hints = %q, want %q", got, want)
	}
	s.section = secDownloaders
	if got, want := s.hints(), "↑↓ move · enter edit · i import · t test · ctrl+s save · esc back"; got != want {
		t.Fatalf("downloader hints = %q, want %q", got, want)
	}
	if s.consumesEsc() {
		t.Fatal("esc at rest belongs to the app")
	}
	svc := (&importSpy{}).services()
	pressSettings(t, &s, svc, "i")
	if !s.consumesEsc() {
		t.Fatal("esc in the import form belongs to the app")
	}
}

// A fetch is answered through the running program, not a direct model call,
// so App.Update must route importDoneMsg like it routes probeDoneMsg.
func TestImportDoneRoutesThroughApp(t *testing.T) {
	spy := &importSpy{indexers: []arrimport.IndexerOffer{{Name: "NZBgeek", URL: "https://api.nzbgeek.info"}}}
	cfg := config.Default()
	cfg.Exists = true
	app := NewApp(cfg, true).WithServices(context.Background(), spy.services())
	app = pumpApp(t, app, tea.WindowSizeMsg{Width: 120, Height: 24})
	app = pressApp(t, app, "f5", "tab", "down", "enter", "i", "down", "down", "down", "enter")
	if app.settings.imp == nil || !app.settings.imp.offers {
		t.Fatal("App.Update never delivered the offers")
	}
	if !strings.Contains(app.View().Content, "[ ] NZBgeek") {
		t.Fatalf("the app view shows no offers:\n%s", app.View().Content)
	}
}

// Setup shares the model, so it must forward every message the model
// handles: a service test's result and an import's offers both have to
// reach the model through setupModel.Update and show up in the view.
func TestSetupForwardsModelMessages(t *testing.T) {
	svc := (&importSpy{indexers: []arrimport.IndexerOffer{{Name: "NZBgeek", URL: "https://api.nzbgeek.info"}}}).services()
	svc.Probe = func(context.Context, *config.Config, string) error { return nil }
	m := NewSetup(config.Default(), true, svc).(setupModel)
	m = sendSetup(t, m, "t") // the focused abook.link row tests its service
	if res := m.settings.results["abooklink"]; !res.ok {
		t.Fatal("setup never recorded the probe result")
	}
	if !strings.Contains(m.View().Content, "ok") {
		t.Fatalf("the setup view shows no test result:\n%s", m.View().Content)
	}
	m.settings.section = secIndexers
	m = sendSetup(t, m, "i", "down", "down", "down", "enter")
	if m.settings.imp == nil || !m.settings.imp.offers {
		t.Fatal("setup never delivered the offers")
	}
	if view := m.View().Content; !strings.Contains(view, "[ ] NZBgeek") {
		t.Fatalf("the setup view shows no offers:\n%s", view)
	}
}

// A paste while the dialog is open goes to the focused row: whole text
// into the URL, and the API key row keeps its length-only rendering.
func TestImportPastesIntoRows(t *testing.T) {
	cfg := config.Default()
	cfg.Exists = true
	app := NewApp(cfg, true).WithServices(context.Background(), (&importSpy{}).services())
	app = pumpApp(t, app, tea.WindowSizeMsg{Width: 120, Height: 24})
	app = pressApp(t, app, "f5", "tab", "down", "enter", "i", "down")
	app = pumpApp(t, app, tea.PasteMsg{Content: "https://sonarr.test\r\ntrailing"})
	if got, want := app.settings.imp.url, "https://sonarr.testtrailing"; got != want {
		t.Fatalf("pasted url = %q, want %q", got, want)
	}
	app = pressApp(t, app, "down")
	app = pumpApp(t, app, tea.PasteMsg{Content: strings.Repeat("k", 200)})
	if len(app.settings.imp.key) != 120 {
		t.Fatalf("the pasted key kept %d chars, want the 120-cell cap", len(app.settings.imp.key))
	}
	if app.settings.dirty() {
		t.Fatal("the paste touched the draft")
	}
	if view := app.View().Content; strings.Contains(view, "kkkk") || !strings.Contains(view, "120 chars") {
		t.Fatalf("the pasted key was rendered:\n%s", view)
	}
}
