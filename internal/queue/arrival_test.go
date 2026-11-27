package queue_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/audiobookshelf"
	"github.com/Nomadcxx/yorkie/internal/downloader/qbittorrent"
	"github.com/Nomadcxx/yorkie/internal/downloader/sabnzbd"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

func TestArrivalConfirmsOnlyPlayableExactPathAfterCompletion(t *testing.T) {
	var phase, libraryReads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("arrival polling issued a mutation")
			w.WriteHeader(405)
			return
		}
		stage := phase.Load()
		switch r.URL.Path {
		case "/qbit/api/v2/torrents/info":
			if r.URL.Query().Get("category") != "AUDIOBOOK" {
				t.Error("torrent category filter was lost")
			}
			state, progress, completed := "downloading", 0.5, -1
			if stage > 0 {
				state, progress, completed = "uploading", 1, 100
			}
			fmt.Fprintf(w, `[{"hash":"q1","name":"Example","category":"AUDIOBOOK","state":%q,"progress":%v,"completion_on":%d,"content_path":"/torrent/Example"}]`, state, progress, completed)
		case "/sab/api":
			if r.URL.Query().Get("apikey") != "test-sab-secret" {
				t.Error("SAB API key was missing")
			}
			if r.URL.Query().Get("mode") == "queue" {
				fmt.Fprint(w, `{"queue":{"slots":[]}}`)
			} else if stage > 0 {
				fmt.Fprint(w, `{"history":{"slots":[{"nzo_id":"s1","name":"Lecture","category":"audio","status":"Completed","storage":"/usenet/Lecture/Disc 1/Lecture.m4b"}]}}`)
			} else {
				fmt.Fprint(w, `{"history":{"slots":[]}}`)
			}
		case "/abs/api/libraries":
			libraryReads.Add(1)
			if r.Header.Get("Authorization") != "Bearer test-abs-secret" {
				t.Error("Audiobookshelf bearer authentication was missing")
			}
			fmt.Fprint(w, `{"libraries":[{"id":"books","mediaType":"book"},{"id":"pods","mediaType":"podcast"}]}`)
		case "/abs/api/libraries/books/items":
			libraryReads.Add(1)
			if r.Header.Get("Authorization") != "Bearer test-abs-secret" || r.URL.Query().Get("minified") != "1" {
				t.Error("Audiobookshelf request lacked authentication or minified mode")
			}
			switch stage {
			case 1:
				fmt.Fprint(w, `{"total":5,"results":[{"id":"wrong","path":"/books/Other Example","isMissing":false,"isInvalid":false,"media":{"numTracks":1}},{"id":"ebook","path":"/books/Example","isMissing":false,"isInvalid":false,"media":{"numTracks":0}},{"id":"missing","path":"/books/Example","isMissing":true,"isInvalid":false,"media":{"numTracks":2}},{"id":"invalid","path":"/books/Lecture/Disc 1/Lecture.m4b","isMissing":false,"isInvalid":true,"media":{"numTracks":1}},{"id":"book-2","path":"/books/Lecture","isMissing":false,"isInvalid":false,"media":{"numTracks":1}}]}`)
			case 2:
				w.WriteHeader(503)
				fmt.Fprint(w, "do not expose test-abs-secret")
			default:
				fmt.Fprint(w, `{"total":2,"results":[{"id":"book-1","path":"/books/Example","isMissing":false,"isInvalid":false,"media":{"numTracks":2}},{"id":"book-2","path":"/books/Lecture","isMissing":false,"isInvalid":false,"media":{"numTracks":1}}]}`)
			}
		case "/abs/api/items/book-2":
			if r.Header.Get("Authorization") != "Bearer test-abs-secret" || r.URL.Query().Get("expanded") != "1" {
				t.Error("Audiobookshelf track lookup lacked authentication or expanded mode")
			}
			track := "Other.m4b"
			if stage == 3 {
				track = "Lecture.m4b"
			}
			fmt.Fprintf(w, `{"id":"book-2","isMissing":false,"isInvalid":false,"media":{"tracks":[{"metadata":{"path":"/books/Lecture/Disc 1/%s"}}]}}`, track)
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()

	qbit, err := qbittorrent.New(server.URL+"/qbit", "", "", "AUDIOBOOK")
	if err != nil {
		t.Fatal(err)
	}
	sab, err := sabnzbd.New(server.URL+"/sab", "test-sab-secret", "", "", "audio")
	if err != nil {
		t.Fatal(err)
	}
	abs, err := audiobookshelf.New(server.URL+"/abs", "test-abs-secret", "")
	if err != nil {
		t.Fatal(err)
	}
	svc := queue.New(abs, "/books", queue.Backend{Name: "qbittorrent", Reader: qbit, PathRoot: "/torrent"}, queue.Backend{Name: "sabnzbd", Reader: sab, PathRoot: "/usenet"})
	ctx := context.Background()
	initial := svc.Refresh(ctx)
	if len(initial.Items) != 1 || libraryReads.Load() != 0 {
		t.Fatalf("checked the library before completion: %+v", initial)
	}
	for stage, availability := range []queue.LibraryStatus{queue.LibraryPending, queue.LibraryUnverified, queue.LibraryAvailable} {
		phase.Store(int32(stage + 1))
		got := svc.Refresh(ctx)
		if len(got.Items) != 2 {
			t.Fatalf("stage %d: %+v", stage+1, got)
		}
		for _, item := range got.Items {
			if !item.Complete || item.LibraryStatus != availability || (item.LibraryItemID != "") != (availability == queue.LibraryAvailable) {
				t.Fatalf("stage %d: unexpected status: %+v", stage+1, item)
			}
		}
		raw, err := json.Marshal(got)
		if err != nil || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "/torrent") || strings.Contains(string(raw), "/usenet") {
			t.Fatal("queue JSON exposed sensitive request or storage data")
		}
	}
}
