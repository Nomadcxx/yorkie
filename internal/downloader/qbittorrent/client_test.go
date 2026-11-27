package qbittorrent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

func TestClientScopesTorrentOperations(t *testing.T) {
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const other = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	for _, tc := range []struct {
		version, pause, resume string
	}{
		{"v4.6.7", "pause", "resume"},
		{"v5.1.4", "stop", "start"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			var loginCount, addCount, controls atomic.Int32
			var paused atomic.Bool
			var origin atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Referer") != origin.Load() {
					t.Error("missing origin referer")
				}
				route := strings.TrimPrefix(r.URL.Path, "/reverse/api/v2/")
				if route == "auth/login" {
					loginCount.Add(1)
					if r.Method != http.MethodPost || r.FormValue("username") != "test" || r.FormValue("password") != "password" {
						t.Error("unexpected login request")
					}
					http.SetCookie(w, &http.Cookie{Name: "SID", Value: "session", Path: "/"})
					fmt.Fprint(w, "Ok.")
					return
				}
				if cookie, err := r.Cookie("SID"); err != nil || cookie.Value != "session" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				switch route {
				case "app/version":
					fmt.Fprint(w, tc.version)
				case "app/webapiVersion":
					fmt.Fprint(w, "2.11.4")
				case "torrents/categories":
					fmt.Fprint(w, `{"AUDIOBOOK":{"name":"AUDIOBOOK","savePath":"/books"}}`)
				case "torrents/info":
					if r.URL.Query().Get("category") != "AUDIOBOOK" {
						t.Error("missing category scope")
					}
					state := "stalledDL"
					if paused.Load() {
						state = "stoppedDL"
					}
					fmt.Fprintf(w, `[{"hash":%q,"name":"Book","category":"AUDIOBOOK","state":%q,"progress":0.5,"size":200,"completed":100,"dlspeed":10,"upspeed":1,"eta":10,"content_path":"/books/Book"},{"hash":%q,"category":"outside","state":"downloading"}]`, hash, state, other)
				case "torrents/add":
					call := addCount.Add(1)
					file, header, err := r.FormFile("torrents")
					if r.Method != http.MethodPost || r.FormValue("category") != "AUDIOBOOK" || err != nil {
						t.Error("missing multipart file and category")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					defer file.Close()
					data, err := io.ReadAll(file)
					if err != nil || string(data) != "torrent bytes" || header.Filename != "Book.torrent" {
						t.Error("incorrect uploaded artifact")
					}
					switch call {
					case 1:
						fmt.Fprint(w, "Ok.")
					case 2:
						fmt.Fprint(w, "Fails.")
					default:
						w.WriteHeader(http.StatusBadGateway)
					}
				case "torrents/" + tc.pause, "torrents/" + tc.resume:
					controls.Add(1)
					if r.Method != http.MethodPost || r.FormValue("hashes") != hash {
						t.Error("control requested more than the selected hash")
					}
					paused.Store(route == "torrents/"+tc.pause)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			origin.Store(server.URL)

			ctx := context.Background()
			client, err := New(server.URL+"/reverse", "test", "password", "AUDIOBOOK")
			if err != nil {
				t.Fatal(err)
			}
			if err := client.Check(ctx); err != nil {
				t.Fatal(err)
			}
			items, err := client.Items(ctx)
			if err != nil || len(items) != 1 {
				t.Fatalf("expected one category item, got %v, %v", items, err)
			}
			item := items[0]
			if item.State != queue.Downloading || item.Category != "AUDIOBOOK" || item.Progress == nil || *item.Progress != .5 ||
				item.BytesTotal == nil || *item.BytesTotal != 200 || item.BytesDone == nil || *item.BytesDone != 100 ||
				item.DownloadBPS == nil || *item.DownloadBPS != 10 || item.UploadBPS == nil || *item.UploadBPS != 1 ||
				item.ETASeconds == nil || *item.ETASeconds != 10 || item.FinalPath != "/books/Book" {
				t.Fatalf("unexpected normalized item %+v", item)
			}
			if exists, err := client.Lookup(ctx, other); exists || err != nil {
				t.Fatalf("lookup escaped category scope: %t, %v", exists, err)
			}
			if err := client.Pause(ctx, other); err == nil || controls.Load() != 0 {
				t.Fatal("allowed a control outside the configured category")
			}
			if err := client.Pause(ctx, hash); err != nil {
				t.Fatal(err)
			}
			if err := client.Resume(ctx, hash); err != nil {
				t.Fatal(err)
			}
			if controls.Load() != 2 {
				t.Fatalf("got %d controls, want 2", controls.Load())
			}
			add := func() (string, error) {
				return client.Add(ctx, artifact.Artifact{Kind: catalog.KindTorrent, Filename: "Book.torrent", Bytes: []byte("torrent bytes"), InfoHash: hash})
			}
			if id, err := add(); id != hash || err != nil {
				t.Fatalf("submission ID %q, error %v", id, err)
			}
			if _, err := add(); !errors.Is(err, downloader.ErrRejected) {
				t.Fatalf("wanted explicit rejection, got %v", err)
			}
			if _, err := add(); err == nil || errors.Is(err, downloader.ErrRejected) {
				t.Fatalf("wanted ambiguous upload error, got %v", err)
			}
			if loginCount.Load() != 1 || addCount.Load() != 3 {
				t.Fatalf("unexpected login or upload replay (login=%d, add=%d)", loginCount.Load(), addCount.Load())
			}
		})
	}
}
