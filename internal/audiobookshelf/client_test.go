package audiobookshelf

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// With several book libraries the error must point at the config.toml key and
// the Settings row that disambiguate them, not only at the environment
// variable.
func TestBookLibraryErrorNamesTheConfigKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"libraries":[{"id":"one","mediaType":"book"},{"id":"two","mediaType":"book"}]}`))
	}))
	defer srv.Close()

	client, err := New(srv.URL, "abs-key", "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = client.Check(context.Background())
	if err == nil {
		t.Fatal("Check succeeded with two book libraries")
	}
	if !strings.Contains(err.Error(), "library.audiobookshelf.library_id") {
		t.Errorf("error = %q, want it to name library.audiobookshelf.library_id", err)
	}
	if strings.Contains(err.Error(), "set AUDIOBOOKSHELF_LIBRARY_ID to select") {
		t.Errorf("error = %q, still phrased around the environment variable alone", err)
	}
}
