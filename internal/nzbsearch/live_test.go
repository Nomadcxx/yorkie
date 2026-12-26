package nzbsearch

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/config"
)

// TestLiveEasyNews signs in to EasyNews and, given a search code on standard
// input, fetches its NZB. It sends nothing to a downloader and never prints
// the code. It runs only with YORKIE_LIVE=1 and YORKIE_LIVE_EASYNEWS=1.
func TestLiveEasyNews(t *testing.T) {
	if os.Getenv("YORKIE_LIVE") != "1" || os.Getenv("YORKIE_LIVE_EASYNEWS") != "1" {
		t.Skip("set YORKIE_LIVE=1 and YORKIE_LIVE_EASYNEWS=1 to use the real EasyNews")
	}
	path := os.Getenv("YORKIE_ENV_FILE")
	if path == "" {
		path = filepath.Join("..", "..", ".env")
	}
	cfg, err := config.LoadEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EasyNewsEnabled() {
		t.Fatal("set EASYNEWS_USERNAME and EASYNEWS_PASSWORD")
	}
	easy, err := NewEasyNews(EasyNewsURL, cfg.EasyNewsUsername, cfg.EasyNewsPassword)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := easy.Check(ctx); err != nil {
		t.Fatalf("sign in: %v", err)
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	code := strings.TrimSpace(line)
	if code == "" {
		t.Log("signed in; no search code given, so no NZB was fetched")
		return
	}
	data, err := easy.find(ctx, code)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	t.Logf("found an NZB of %d bytes with %d files", len(data), len(artifact.NZBSubjects(data)))
}
