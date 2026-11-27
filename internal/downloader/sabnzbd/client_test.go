package sabnzbd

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

func TestClientScopesNZBOperations(t *testing.T) {
	const id = "3918f973-5c64-4fae-8a0d-01fa116af034"
	var uploadCount, controls atomic.Int32
	var paused atomic.Bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		user, password, auth := r.BasicAuth()
		if r.URL.Path != "/reverse/api" || q.Get("apikey") != "test-key" || !auth ||
			user != "proxy-user" || password != "proxy-password" || strings.Contains(r.URL.RawQuery, "proxy-password") {
			t.Error("request lost proxy authentication or API path")
		}
		switch q.Get("mode") {
		case "version":
			fmt.Fprint(w, `{"version":"5.1.3"}`)
		case "get_cats":
			fmt.Fprint(w, `{"categories":["audio"]}`)
		case "queue":
			if q.Get("cat") != "audio" {
				t.Error("request lost category scope")
			}
			if action := q.Get("name"); action != "" {
				if r.Method != http.MethodPost || q.Get("value") != id || (action != "pause" && action != "resume") {
					t.Error("unexpected control target")
				}
				controls.Add(1)
				paused.Store(action == "pause")
				fmt.Fprintf(w, `{"status":true,"nzo_ids":[%q]}`, id)
				return
			}
			state := "Downloading"
			if paused.Load() {
				state = "Paused"
			}
			fmt.Fprintf(w, `{"queue":{"kbpersec":"5.5","slots":[{"nzo_id":%q,"filename":"Book","cat":"audio","status":%q,"percentage":"75","mb":"2.00","mbleft":"0.50","timeleft":"1:02:03"},{"nzo_id":"unrelated","cat":"movies","status":"Downloading"}]}}`, id, state)
		case "history":
			fmt.Fprint(w, `{"history":{"slots":[{"nzo_id":"finished","name":"Other book","category":"audio","status":"Completed","storage":"/books/Other","bytes":1024},{"nzo_id":"failed","name":"Fail","category":"audio","status":"Failed","fail_message":"unexpected key test-key"}]}}`)
		case "addfile":
			call := uploadCount.Add(1)
			f, header, err := r.FormFile("name")
			if err != nil || r.Method != http.MethodPost || q.Get("cat") != "audio" || q.Get("password") != "archive-pass" {
				t.Error("missing multipart file and category")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer f.Close()
			data, err := io.ReadAll(f)
			if err != nil || string(data) != "<nzb/>" || header.Filename != "Book.nzb" {
				t.Error("incorrect uploaded artifact")
			}
			switch call {
			case 1:
				fmt.Fprintf(w, `{"status":true,"nzo_ids":[%q]}`, id)
			case 2:
				fmt.Fprint(w, `{"status":false,"error":"rejected test-key"}`)
			default:
				fmt.Fprint(w, `{"status":true,"nzo_ids":[]}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	client, err := New(server.URL+"/reverse", "test-key", "proxy-user", "proxy-password", "audio")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Check(ctx); err != nil {
		t.Fatal(err)
	}
	items, err := client.Items(ctx)
	if err != nil || len(items) != 3 {
		t.Fatalf("expected three category items, got %v, %v", items, err)
	}
	for _, item := range items {
		switch item.ID {
		case id:
			if item.State != queue.Downloading || item.Title != "Book" || item.Category != "audio" ||
				item.Progress == nil || *item.Progress != .75 || item.BytesTotal == nil || *item.BytesTotal != 2<<20 ||
				item.BytesDone == nil || *item.BytesDone != 3<<19 || item.ETASeconds == nil || *item.ETASeconds != 3723 ||
				item.DownloadBPS != nil {
				t.Fatalf("unexpected active item %+v", item)
			}
		case "finished":
			if !item.Complete || item.State != queue.Completed || item.FinalPath != "/books/Other" ||
				item.Progress == nil || *item.Progress != 1 || item.BytesDone == nil || *item.BytesDone != 1024 {
				t.Fatalf("unexpected completed item %+v", item)
			}
		case "failed":
			if item.State != queue.Failed || item.Error == "" || strings.Contains(item.Error, "test-key") {
				t.Fatalf("unsafe failed item %+v", item)
			}
		default:
			t.Fatalf("unexpected job %q", item.ID)
		}
	}
	for _, invalid := range []string{"all", "unrelated", "finished", "x," + id} {
		if err := client.Resume(ctx, invalid); err == nil || controls.Load() != 0 {
			t.Fatalf("allowed bad control %q (%v)", invalid, err)
		}
	}
	if err := client.Pause(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := client.Resume(ctx, id); err != nil {
		t.Fatal(err)
	}
	if controls.Load() != 2 {
		t.Fatalf("got %d controls, want 2", controls.Load())
	}
	add := func() (string, error) {
		return client.Add(ctx, artifact.Artifact{Kind: catalog.KindNZB, Filename: "Book.nzb", Bytes: []byte("<nzb/>"), Password: "archive-pass"})
	}
	if got, err := add(); got != id || err != nil {
		t.Fatalf("submission ID %q, error %v", got, err)
	}
	if _, err := add(); !errors.Is(err, downloader.ErrRejected) || strings.Contains(err.Error(), "test-key") {
		t.Fatalf("wanted safe explicit rejection, got %v", err)
	}
	if _, err := add(); err == nil || errors.Is(err, downloader.ErrRejected) {
		t.Fatalf("wanted ambiguous upload error, got %v", err)
	}
	if uploadCount.Load() != 3 {
		t.Fatalf("unexpected upload replay (%d calls)", uploadCount.Load())
	}
}
