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

// TestLiveNZBKing does the same for NZBKing, with YORKIE_LIVE_NZBKING=1.
func TestLiveNZBKing(t *testing.T) {
	cfg := liveConfig(t, "YORKIE_LIVE_NZBKING")
	king, err := NewNZBKing(NZBKingURL, cfg.NZBKingUsername, cfg.NZBKingPassword)
	if err != nil {
		t.Fatal(err)
	}
	liveFind(t, king.Check, king.find)
}

// TestLiveEasyNews signs in to EasyNews and, given a search code on standard
// input, fetches its NZB. It sends nothing to a downloader and never prints
// the code. It runs only with YORKIE_LIVE=1 and YORKIE_LIVE_EASYNEWS=1.
func TestLiveEasyNews(t *testing.T) {
	cfg := liveConfig(t, "YORKIE_LIVE_EASYNEWS")
	easy, err := NewEasyNews(EasyNewsURL, cfg.EasyNewsUsername, cfg.EasyNewsPassword)
	if err != nil {
		t.Fatal(err)
	}
	liveFind(t, easy.Check, easy.find)
}

func liveConfig(t *testing.T, flag string) *config.Config {
	t.Helper()
	if os.Getenv("YORKIE_LIVE") != "1" || os.Getenv(flag) != "1" {
		t.Skipf("set YORKIE_LIVE=1 and %s=1 to use the real service", flag)
	}
	path := os.Getenv("YORKIE_ENV_FILE")
	if path == "" {
		path = filepath.Join("..", "..", ".env")
	}
	cfg, err := config.LoadEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func liveFind(t *testing.T, check func(context.Context) error, find func(context.Context, string) ([]byte, error)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := check(ctx); err != nil {
		t.Fatalf("sign in: %v", err)
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	code := strings.TrimSpace(line)
	if code == "" {
		t.Log("signed in; no search code given, so no NZB was fetched")
		return
	}
	data, err := find(ctx, code)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	t.Logf("found an NZB of %d bytes with %d files", len(data), len(artifact.NZBSubjects(data)))
}
