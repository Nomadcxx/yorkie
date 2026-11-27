// Package integration runs both download slices end to end against fake
// sources, downloaders and Audiobookshelf, through the CLI's shared services.
package integration

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/audiobookshelf"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/cli"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/downloader/qbittorrent"
	"github.com/Nomadcxx/yorkie/internal/downloader/sabnzbd"
	"github.com/Nomadcxx/yorkie/internal/nzbsearch"
	"github.com/Nomadcxx/yorkie/internal/queue"
	"github.com/Nomadcxx/yorkie/internal/source/abooklink"
	"github.com/Nomadcxx/yorkie/internal/source/audiobookbay"
	"github.com/Nomadcxx/yorkie/internal/store"
)

const (
	info       = "d6:lengthi1e4:name8:book.mp312:piece lengthi4e6:pieces20:01234567890123456789e"
	torrent    = "d4:info" + info + "e"
	fixtureSum = "9bb994b7c72256a7370facad40fa2e3a71c3ad8c"
	frenchID   = "the-french-revolution-christopher-hibbert"
	searchCode = "Xq7Lm2Pz9Rt4Vw8Ka"
	archivePW  = "example.archive.password"
	nzoID      = "SABnzbd_nzo_pipeline"
	kingID     = "60f60fc22df7583b0e42e96f"
	nzbXML     = `<?xml version="1.0" encoding="iso-8859-1" ?><!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.0//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.0.dtd"><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file poster="p" date="1" subject="[1/2] &quot;` + searchCode + `.par2&quot; (1/1)"><groups><group>alt.binaries.mp3.abooks</group></groups><segments><segment bytes="42" number="1">a@b</segment></segments></file></nzb>`
)

// secrets must never reach command output.
var secrets = []string{"pa#ss", "sab-secret", "abs-secret", archivePW, "downld0", "PHPSESSID", "SMFCookie", "/torrent/", "/usenet/"}

var infoHash = fmt.Sprintf("%x", sha1.Sum([]byte(info)))

func fixture(t *testing.T, pkg, name, base string) string {
	data, err := os.ReadFile(filepath.Join("..", "source", pkg, "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "{{BASE}}", base)
}

// world is one fake network: AudioBookBay at the root, abook.link under
// /book, NZBKing search at /search/, qBittorrent, SABnzbd and Audiobookshelf.
type world struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	// complete flips the downloaders to finished jobs; indexed makes
	// Audiobookshelf list them.
	complete, indexed atomic.Bool
	paused            atomic.Bool
	added             []string
	controls          []string
	thanks            atomic.Int32
	unlocked          atomic.Bool
}

func newWorld(t *testing.T) *world {
	w := &world{t: t}
	w.server = httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(w.server.Close)
	return w
}

func (w *world) record(list *[]string, value string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	*list = append(*list, value)
}

func (w *world) serve(rw http.ResponseWriter, r *http.Request) {
	t, base := w.t, w.server.URL
	switch p := r.URL.Path; {
	// AudioBookBay
	case p == "/audio-books/type/history/":
		fmt.Fprint(rw, fixture(t, "audiobookbay", "listing.html", base))
	case p == "/abss/"+frenchID+"/":
		fmt.Fprint(rw, strings.ReplaceAll(fixture(t, "audiobookbay", "detail.html", base), fixtureSum, infoHash))
	case p == "/member/login.php":
		if r.ParseForm() != nil || r.Form.Get("username") != "member" || r.Form.Get("password") != "pa#ss" {
			t.Error("AudioBookBay login did not post the member form")
		}
		http.SetCookie(rw, &http.Cookie{Name: "PHPSESSID", Value: "member", Path: "/"})
		http.Redirect(rw, r, "/member/users/", http.StatusFound)
	case p == "/downld0":
		if c, err := r.Cookie("PHPSESSID"); err != nil || c.Value != "member" {
			fmt.Fprint(rw, "<meta http-equiv='Refresh' content='0; url=/member/login.php?r='>")
			return
		}
		rw.Header().Set("Content-Type", "application/x-bittorrent")
		fmt.Fprint(rw, torrent)

	// abook.link
	case p == "/book/index.php":
		w.forum(rw, r)

	// NZBKing; NZBIndex is the unused fallback
	case p == "/search/":
		if r.URL.Query().Get("q") != searchCode {
			t.Errorf("NZBKing query %q", r.URL.Query().Get("q"))
		}
		fmt.Fprintf(rw, `<html><form id=nzblist><div class='search-result'><div class='search-select'><input type="checkbox" name="nzb" value=%q></div><div class='search-subject'>[1/2] &quot;%s.par2&quot;<br><a href="/nzb:%s/">NZB</a></div></div></form></html>`, kingID, searchCode, kingID)
	case p == "/nzb:"+kingID+"/":
		rw.Header().Set("Content-Type", "application/x-nzb")
		fmt.Fprint(rw, nzbXML)

	case strings.HasPrefix(p, "/qbit/api/v2/"):
		w.qbit(rw, r, strings.TrimPrefix(p, "/qbit/api/v2/"))
	case p == "/sab/api":
		w.sab(rw, r)
	case strings.HasPrefix(p, "/abs/api/"):
		w.abs(rw, r, strings.TrimPrefix(p, "/abs/api/"))
	default:
		http.NotFound(rw, r)
	}
}

func (w *world) forum(rw http.ResponseWriter, r *http.Request) {
	t, base := w.t, w.server.URL+"/book"
	q, _ := url.ParseQuery(strings.ReplaceAll(r.URL.RawQuery, ";", "&"))
	login := `<form action="` + base + `/index.php?PHPSESSID=abc&amp;action=login2" name="frmLogin" method="post"><input type="text" name="user"><input type="password" name="passwrd"><input type="hidden" name="hash_passwrd" value=""><input type="hidden" name="c2a995a7" value="test-token"></form>`
	switch q.Get("action") {
	case "login":
		fmt.Fprint(rw, login)
		return
	case "login2":
		http.SetCookie(rw, &http.Cookie{Name: "SMFCookie", Value: "ok", Path: "/book"})
		http.Redirect(rw, r, "?action=login2;sa=check", http.StatusFound)
		return
	}
	if c, err := r.Cookie("SMFCookie"); err != nil || c.Value != "ok" {
		fmt.Fprint(rw, login)
		return
	}
	switch {
	case strings.HasPrefix(q.Get("board"), "34."):
		fmt.Fprint(rw, fixture(t, "abooklink", "board.html", base))
	case q.Get("action") == "thank":
		w.thanks.Add(1)
		w.unlocked.Store(true)
		http.Redirect(rw, r, "?topic=124760.0", http.StatusFound)
	case q.Get("topic") == "124760.0":
		name := "topic.html"
		if w.unlocked.Load() {
			name = "topic_unlocked.html"
		}
		fmt.Fprint(rw, fixture(t, "abooklink", name, base))
	default:
		http.NotFound(rw, r)
	}
}

func (w *world) qbit(rw http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "app/version":
		fmt.Fprint(rw, "v5.0.2")
	case "torrents/info":
		if r.URL.Query().Get("category") != "AUDIOBOOK" {
			w.t.Error("qBittorrent queue read outside AUDIOBOOK")
		}
		w.mu.Lock()
		added := len(w.added) > 0
		w.mu.Unlock()
		if !added {
			fmt.Fprint(rw, "[]")
			return
		}
		state, progress, done := "downloading", 0.4, -1
		switch {
		case w.complete.Load():
			state, progress, done = "uploading", 1, 100
		case w.paused.Load():
			state = "stoppedDL"
		}
		fmt.Fprintf(rw, `[{"hash":%q,"name":"The French Revolution","category":"AUDIOBOOK","state":%q,"progress":%v,"size":1000,"completed":400,"dlspeed":2048,"upspeed":0,"eta":30,"completion_on":%d,"content_path":"/torrent/The French Revolution"}]`, infoHash, state, progress, done)
	case "torrents/add":
		file, _, err := r.FormFile("torrents")
		if err != nil || r.FormValue("category") != "AUDIOBOOK" {
			w.t.Error("torrent upload lacked the file or the AUDIOBOOK category")
			rw.WriteHeader(http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(file)
		if string(data) != torrent {
			w.t.Error("qBittorrent received a different torrent")
		}
		w.record(&w.added, "qbittorrent:"+r.FormValue("category"))
		fmt.Fprint(rw, "Ok.")
	case "torrents/stop", "torrents/start":
		if r.FormValue("hashes") != infoHash {
			w.t.Errorf("control targeted %q", r.FormValue("hashes"))
		}
		w.paused.Store(route == "torrents/stop")
		w.record(&w.controls, route+" "+r.FormValue("hashes"))
	default:
		http.NotFound(rw, r)
	}
}

func (w *world) sab(rw http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("apikey") != "sab-secret" || q.Get("cat") != "audio" {
		w.t.Error("SABnzbd request lacked the API key or the audio category")
	}
	w.mu.Lock()
	added := len(w.added) > 0
	w.mu.Unlock()
	switch q.Get("mode") {
	case "addfile":
		file, _, err := r.FormFile("name")
		data := []byte{}
		if err == nil {
			data, _ = io.ReadAll(file)
		}
		if string(data) != nzbXML || q.Get("password") != archivePW {
			w.t.Error("SABnzbd received a different NZB or password")
		}
		w.record(&w.added, "sabnzbd:"+q.Get("cat"))
		fmt.Fprintf(rw, `{"status":true,"nzo_ids":[%q]}`, nzoID)
	case "queue":
		if name := q.Get("name"); name != "" {
			if q.Get("value") != nzoID {
				w.t.Errorf("control targeted %q", q.Get("value"))
			}
			w.paused.Store(name == "pause")
			w.record(&w.controls, name+" "+q.Get("value"))
			fmt.Fprint(rw, `{"status":true}`)
			return
		}
		if !added || w.complete.Load() {
			fmt.Fprint(rw, `{"queue":{"slots":[]}}`)
			return
		}
		status := "Downloading"
		if w.paused.Load() {
			status = "Paused"
		}
		fmt.Fprintf(rw, `{"queue":{"kbpersec":"512","slots":[{"nzo_id":%q,"filename":"Osman's Dream","cat":"audio","status":%q,"percentage":"40","mb":"857","mbleft":"514","timeleft":"0:10:00"}]}}`, nzoID, status)
	case "history":
		if !added || !w.complete.Load() {
			fmt.Fprint(rw, `{"history":{"slots":[]}}`)
			return
		}
		fmt.Fprintf(rw, `{"history":{"slots":[{"nzo_id":%q,"name":"Osman's Dream","category":"audio","status":"Completed","storage":"/usenet/Osman's Dream"}]}}`, nzoID)
	default:
		http.NotFound(rw, r)
	}
}

func (w *world) abs(rw http.ResponseWriter, r *http.Request, route string) {
	if r.Header.Get("Authorization") != "Bearer abs-secret" {
		w.t.Error("Audiobookshelf request lacked the bearer key")
	}
	switch route {
	case "libraries":
		fmt.Fprint(rw, `{"libraries":[{"id":"books","mediaType":"book"}]}`)
	case "libraries/books/items":
		if !w.indexed.Load() {
			fmt.Fprint(rw, `{"total":0,"results":[]}`)
			return
		}
		fmt.Fprint(rw, `{"total":2,"results":[{"id":"li-torrent","path":"/books/The French Revolution","isMissing":false,"isInvalid":false,"media":{"numTracks":3}},{"id":"li-nzb","path":"/books/Osman's Dream","isMissing":false,"isInvalid":false,"media":{"numTracks":1}}]}`)
	default:
		http.NotFound(rw, r)
	}
}

// services mirrors cmd/yorkie/services.go over the fake network.
func (w *world) services(t *testing.T) cli.Services {
	ctx := context.Background()
	base := w.server.URL
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "yorkie.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	bay, err := audiobookbay.New(base+"/", "member", "pa#ss")
	if err != nil {
		t.Fatal(err)
	}
	bay.Pace(0)
	finder, err := nzbsearch.New(base+"/king/", base+"/")
	if err != nil {
		t.Fatal(err)
	}
	abook, err := abooklink.New(base+"/book", "tester", "pa#ss", finder)
	if err != nil {
		t.Fatal(err)
	}
	qbit, err := qbittorrent.New(base+"/qbit", "", "", "AUDIOBOOK")
	if err != nil {
		t.Fatal(err)
	}
	sab, err := sabnzbd.New(base+"/sab", "sab-secret", "", "", "audio")
	if err != nil {
		t.Fatal(err)
	}
	abs, err := audiobookshelf.New(base+"/abs", "abs-secret", "")
	if err != nil {
		t.Fatal(err)
	}
	q := queue.New(abs, "/books",
		queue.Backend{Name: "qbittorrent", Scope: base + "/qbit AUDIOBOOK", PathRoot: "/torrent", Reader: qbit},
		queue.Backend{Name: "sabnzbd", Scope: base + "/sab audio", PathRoot: "/usenet", Reader: sab})
	q.UseStore(db)
	return cli.Services{
		DB:      db,
		Catalog: catalog.NewService(db, bay, abook),
		Dispatcher: downloader.NewDispatcher(db,
			downloader.Target{Name: "qbittorrent", Category: "AUDIOBOOK", Scope: base + "/qbit", Client: qbit},
			downloader.Target{Name: "sabnzbd", Category: "audio", Scope: base + "/sab", Client: sab},
			bay, abook),
		Queue:    q,
		Controls: map[string]queue.Controller{"qbittorrent": qbit, "sabnzbd": sab},
	}
}

// run executes one CLI command and decodes its JSON into out.
func run(t *testing.T, svc cli.Services, out any, args ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := cli.Run(context.Background(), args, svc, &stdout, &stderr); code != 0 {
		t.Fatalf("yorkie %s: exit %d: %s", strings.Join(args, " "), code, stderr.String())
	}
	for _, secret := range secrets {
		if strings.Contains(stdout.String()+stderr.String(), secret) {
			t.Fatalf("yorkie %s leaked %q", strings.Join(args, " "), secret)
		}
	}
	if out != nil {
		if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
			t.Fatalf("yorkie %s: invalid JSON: %v\n%s", strings.Join(args, " "), err, stdout.String())
		}
	}
}

func findItem(t *testing.T, s queue.Snapshot, backend, id string) queue.Item {
	t.Helper()
	for _, item := range s.Items {
		if item.Backend == backend && item.ID == id {
			return item
		}
	}
	t.Fatalf("%s:%s missing from queue %+v", backend, id, s)
	return queue.Item{}
}

// pipeline drives one entry from discovery to a confirmed library item.
func pipeline(t *testing.T, w *world, key, backend, remoteID, category, pausedState string, controls []string) {
	svc := w.services(t)
	var latest catalog.Discovery
	run(t, svc, &latest, "latest", "--json", "history")
	found := false
	for _, e := range latest.Entries {
		found = found || e.Key() == key
	}
	if !found {
		t.Fatalf("%s missing from latest: %+v", key, latest)
	}

	var entry catalog.Entry
	run(t, svc, &entry, "details", "--json", key)
	if entry.Description == "" || entry.CoverURL == "" || entry.SeenAt == nil {
		t.Fatalf("details incomplete: %+v", entry)
	}
	if w.thanks.Load() != 0 {
		t.Fatal("discovery or details thanked the topic")
	}

	var receipt downloader.Receipt
	run(t, svc, &receipt, "download", "--yes", "--json", key)
	if receipt.Backend != backend || receipt.RemoteID != remoteID || receipt.Category != category {
		t.Fatalf("receipt = %+v", receipt)
	}
	if got := strings.Join(w.added, ","); got != backend+":"+category {
		t.Fatalf("submissions = %s", got)
	}

	var snapshot queue.Snapshot
	run(t, svc, &snapshot, "queue", "--json")
	if item := findItem(t, snapshot, backend, remoteID); item.State != queue.Downloading || item.Complete {
		t.Fatalf("new job = %+v", item)
	}

	run(t, svc, nil, "pause", "--json", backend+":"+remoteID)
	run(t, svc, &snapshot, "queue", "--json")
	if item := findItem(t, snapshot, backend, remoteID); item.State != pausedState {
		t.Fatalf("paused job = %+v", item)
	}
	run(t, svc, nil, "resume", "--json", backend+":"+remoteID)
	if got := strings.Join(w.controls, ","); got != strings.Join(controls, ",") {
		t.Fatalf("controls = %s", got)
	}

	w.complete.Store(true)
	run(t, svc, &snapshot, "queue", "--json")
	if item := findItem(t, snapshot, backend, remoteID); !item.Complete || item.LibraryStatus != queue.LibraryPending {
		t.Fatalf("completed job before indexing = %+v", item)
	}
	w.indexed.Store(true)
	run(t, svc, &snapshot, "queue", "--json")
	if item := findItem(t, snapshot, backend, remoteID); item.LibraryStatus != queue.LibraryAvailable || item.LibraryItemID == "" {
		t.Fatalf("indexed job = %+v", item)
	}

	run(t, svc, &entry, "details", "--json", key)
	if entry.DownloadedAt == nil {
		t.Fatal("entry was not marked downloaded")
	}
}

func TestTorrentPipeline(t *testing.T) {
	w := newWorld(t)
	pipeline(t, w, "audiobookbay:"+frenchID, "qbittorrent", infoHash, "AUDIOBOOK", queue.Paused,
		[]string{"torrents/stop " + infoHash, "torrents/start " + infoHash})
}

func TestNZBPipeline(t *testing.T) {
	w := newWorld(t)
	pipeline(t, w, "abooklink:124760", "sabnzbd", nzoID, "audio", queue.Paused,
		[]string{"pause " + nzoID, "resume " + nzoID})
	if w.thanks.Load() != 1 {
		t.Fatalf("thanks = %d, want exactly one on the confirmed download", w.thanks.Load())
	}
}
