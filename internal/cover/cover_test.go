package cover

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/config"
	terminal "github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func serve(t *testing.T, contentType string, body []byte, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("cover request carried credentials")
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testCache(t *testing.T) *Cache {
	c := NewCache(t.TempDir())
	c.allowPrivate = true
	return c
}

func TestCacheFetchesOnceAndReusesFile(t *testing.T) {
	var hits atomic.Int32
	srv := serve(t, "image/png", pngBytes(t, 20, 30), &hits)
	c := testCache(t)
	for range 2 {
		img, err := c.Get(context.Background(), srv.URL+"/cover.png")
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != 20 || b.Dy() != 30 {
			t.Fatalf("bounds = %v", b)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("server hits = %d, want a cache hit", hits.Load())
	}
	fresh := NewCache(c.dir)
	if _, err := fresh.Get(context.Background(), srv.URL+"/cover.png"); err != nil || hits.Load() != 1 {
		t.Fatalf("restart did not reuse the cached file: err=%v hits=%d", err, hits.Load())
	}
}

func TestCacheRejectsUnsafeCovers(t *testing.T) {
	var hits atomic.Int32
	cases := map[string]*httptest.Server{
		"html":      serve(t, "text/html", []byte("<html>"), &hits),
		"mislabel":  serve(t, "image/png", []byte("<html>not an image</html>"), &hits),
		"oversized": serve(t, "image/png", append(pngBytes(t, 1, 1), make([]byte, maxBytes)...), &hits),
		"pixels":    serve(t, "image/png", pngBytes(t, maxSide+1, 1), &hits),
	}
	for name, srv := range cases {
		if _, err := testCache(t).Get(context.Background(), srv.URL+"/c.png"); err == nil {
			t.Errorf("%s cover was accepted", name)
		}
	}
	for _, raw := range []string{"file:///etc/passwd", "https://user:pw@example.com/c.png", "ftp://example.com/c.png", ""} {
		if _, err := testCache(t).Get(context.Background(), raw); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
}

func TestCacheRefusesPrivateAddresses(t *testing.T) {
	var hits atomic.Int32
	srv := serve(t, "image/png", pngBytes(t, 1, 1), &hits)
	if _, err := NewCache(t.TempDir()).Get(context.Background(), srv.URL+"/c.png"); err == nil || hits.Load() != 0 {
		t.Fatalf("loopback cover fetched: err=%v hits=%d", err, hits.Load())
	}
}

func TestDetect(t *testing.T) {
	env := func(vars map[string]string) func(string) string {
		return func(k string) string { return vars[k] }
	}
	cases := []struct {
		protocol config.CoverProtocol
		vars     map[string]string
		want     bool
	}{
		{config.CoverNone, map[string]string{"TERM": "xterm-kitty"}, false},
		{config.CoverKitty, nil, true},
		{config.CoverAuto, map[string]string{"TERM": "xterm-kitty"}, true},
		{config.CoverAuto, map[string]string{"TERM_PROGRAM": "ghostty"}, true},
		{config.CoverAuto, map[string]string{"TERM": "xterm-ghostty"}, true},
		{config.CoverAuto, map[string]string{"TERM": "xterm-ghostty", "TMUX": "/tmp/tmux"}, false},
		{config.CoverAuto, map[string]string{"TERM": "xterm-256color"}, false},
	}
	for _, c := range cases {
		if got := Detect(c.protocol, env(c.vars)); got != c.want {
			t.Errorf("Detect(%s, %v) = %t", c.protocol, c.vars, got)
		}
	}
}

func TestKittyTransmitsVirtualPlacementAndReservesCells(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1200, 1800))
	raw, err := Transmit(img, 7, 12, 9)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\x1b_G", "a=T", "U=1", "i=7", "c=12", "r=9", "q=2", "f=100"} {
		if !strings.Contains(raw, want) {
			t.Errorf("transmission lacks %q", want)
		}
	}
	cells := Placeholder(7, 12, 9)
	rows := strings.Split(cells, "\n")
	if len(rows) != 9 {
		t.Fatalf("rows = %d", len(rows))
	}
	for i, row := range rows {
		if w := terminal.StringWidth(row); w != 12 {
			t.Fatalf("row %d width = %d", i, w)
		}
		if !strings.Contains(row, "\x1b[38;5;7m") {
			t.Fatalf("row %d does not carry the image id", i)
		}
	}
	for i, row := range rows {
		// Every cell carries its row and column so a partial redraw still places it.
		runes := []rune(terminal.Strip(row))
		for col := range 12 {
			if runes[col*3] != kitty.Placeholder || runes[col*3+1] != kitty.Diacritic(i) || runes[col*3+2] != kitty.Diacritic(col) {
				t.Fatalf("row %d cell %d lacks its diacritics", i, col)
			}
		}
	}
	if del := Delete(7); !strings.Contains(del, "a=d") || !strings.Contains(del, "i=7") {
		t.Fatalf("delete = %q", del)
	}
}

// M1: one Cache reuses its connections instead of leaking a transport per fetch.
func TestCacheReusesConnections(t *testing.T) {
	var conns atomic.Int32
	body := pngBytes(t, 4, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(body)
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	c := testCache(t)
	for _, name := range []string{"/a.png", "/b.png"} {
		if _, err := c.Get(context.Background(), srv.URL+name); err != nil {
			t.Fatal(err)
		}
	}
	if conns.Load() != 1 {
		t.Fatalf("connections = %d, want one reused", conns.Load())
	}
}

// M4: a pixel budget bounds decode memory while keeping large square covers.
func TestCacheBoundsDecodedPixels(t *testing.T) {
	var hits atomic.Int32
	big := serve(t, "image/png", pngBytes(t, 3001, 3001), &hits)
	if _, err := testCache(t).Get(context.Background(), big.URL+"/c.png"); err == nil {
		t.Fatal("a 3001×3001 cover was accepted")
	}
	square := serve(t, "image/png", pngBytes(t, 2400, 2400), &hits)
	if _, err := testCache(t).Get(context.Background(), square.URL+"/c.png"); err != nil {
		t.Fatalf("a 2400×2400 cover was refused: %v", err)
	}
}

// M5: embedded and reserved addresses never count as public.
func TestPublicAddresses(t *testing.T) {
	for raw, want := range map[string]bool{
		"93.184.216.34":        true,
		"2606:2800:220:1::1":   true,
		"10.0.0.1":             false,
		"100.64.0.1":           false,
		"127.0.0.1":            false,
		"169.254.1.1":          false,
		"0.1.2.3":              false,
		"198.18.0.1":           false,
		"240.0.0.1":            false,
		"255.255.255.255":      false,
		"192.0.2.1":            false,
		"::1":                  false,
		"fd00::1":              false,
		"fe80::1":              false,
		"::ffff:10.0.0.1":      false,
		"::ffff:93.184.216.34": true,
		"::10.0.0.1":           false,
		"64:ff9b::a00:1":       false,
		"64:ff9b::5db8:d822":   true,
		"64:ff9b:1::a00:1":     false,
		"2002:a00:1::1":        false,
		"2002:5db8:d822::1":    true,
		"2001:0:4136:e378::1":  false,
	} {
		if got := public(netip.MustParseAddr(raw)); got != want {
			t.Errorf("public(%s) = %t, want %t", raw, got, want)
		}
	}
}

// M6: auto-detection stays off inside terminal multiplexers.
func TestDetectInsideMultiplexers(t *testing.T) {
	for _, vars := range []map[string]string{
		{"TERM_PROGRAM": "ghostty", "ZELLIJ": "0"},
		{"KITTY_WINDOW_ID": "1", "STY": "123.pts-0"},
		{"KITTY_WINDOW_ID": "1", "TERM": "screen-256color"},
		{"TERM_PROGRAM": "ghostty", "TERM": "tmux-256color"},
	} {
		if Detect(config.CoverAuto, func(k string) string { return vars[k] }) {
			t.Errorf("Detect(auto, %v) = true inside a multiplexer", vars)
		}
	}
}
