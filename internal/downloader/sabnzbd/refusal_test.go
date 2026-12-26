package sabnzbd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/downloader"
)

func TestRefusalReasonAndUTF8Upload(t *testing.T) {
	for reply, want := range map[string]string{
		`"malformed NZB XML"`:        "SABnzbd refused the NZB (malformed NZB XML); nothing was sent",
		`"bad password open-sesame"`: "SABnzbd refused the NZB; nothing was sent",
		`null`:                       "SABnzbd refused the NZB; nothing was sent",
		`{"code":1}`:                 "SABnzbd refused the NZB; nothing was sent",
	} {
		var sent string
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if file, _, err := r.FormFile("name"); err == nil {
				b, _ := io.ReadAll(file)
				sent = string(b)
			}
			fmt.Fprintf(w, `{"status":false,"error":%s}`, reply)
		}))
		c, err := New(s.URL, "the-key", "", "", "audio")
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Add(context.Background(), artifact.Artifact{Filename: "b.nzb", Password: "open-sesame", Bytes: []byte(`<?xml version="1.0" encoding="iso-8859-1"?><nzb/>`)})
		if !errors.Is(err, downloader.ErrRejected) || err.Error() != want {
			t.Errorf("%s: got %v, want %q", reply, err, want)
		}
		if !strings.Contains(sent, `encoding="UTF-8"`) {
			t.Errorf("uploaded %q", sent)
		}
		s.Close()
	}
}
