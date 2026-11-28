package queue

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/audiobookshelf"
)

type completedBook struct{}

func (completedBook) Items(context.Context) ([]Item, error) {
	return []Item{{ID: "book", Complete: true, FinalPath: "/books/book.m4b"}}, nil
}

func TestLibraryConfirmationExpires(t *testing.T) {
	var offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"total":1,"results":[{"id":"book","path":"/books/book.m4b","isMissing":false,"isInvalid":false,"media":{"numTracks":1}}]}`)
	}))
	defer server.Close()
	library, err := audiobookshelf.New(server.URL, "example", "library")
	if err != nil {
		t.Fatal(err)
	}
	svc := New(library, "", Backend{Name: "qbittorrent", Reader: completedBook{}})
	ctx, now := context.Background(), time.Now()
	if got := svc.refreshAt(ctx, now); got.Items[0].LibraryStatus != LibraryAvailable {
		t.Fatalf("initial confirmation: %+v", got)
	}
	offline.Store(true)
	if got := svc.refreshAt(ctx, now.Add(time.Second)); got.Items[0].LibraryStatus != LibraryAvailable || got.LibraryError != "" {
		t.Fatalf("fresh confirmation: %+v", got)
	}
	if got := svc.refreshAt(ctx, now.Add(10*time.Minute)); got.Items[0].LibraryStatus != LibraryUnverified || got.Items[0].LibraryItemID != "" || got.LibraryError == "" {
		t.Fatalf("expired confirmation: %+v", got)
	}
}
