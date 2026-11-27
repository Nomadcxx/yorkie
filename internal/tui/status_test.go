package tui

import (
	"context"
	"strings"
	"testing"

	terminal "github.com/charmbracelet/x/ansi"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
)

// The default theme renders today's fixed colours, byte for byte.
func TestDefaultPaletteMatchesToday(t *testing.T) {
	p, err := newPalette(config.Default().Theme, nil)
	if err != nil {
		t.Fatalf("newPalette(default theme): %v", err)
	}
	for _, c := range []struct{ name, got, want string }{
		{"list focused", p.list.on, "38;2;95;215;215"},          // 80
		{"list unfocused", p.list.off, "38;2;95;135;135"},       // 66
		{"details focused", p.details.on, "38;2;175;135;255"},   // 141
		{"details unfocused", p.details.off, "38;2;135;95;175"}, // 97
		{"accent", p.accent, "38;2;95;215;215"},                 // 80
		{"header", p.header, "38;2;95;175;175"},                 // 73
		{"label", p.label, "38;2;175;135;215"},                  // 140
		{"title", p.title, "1;38;2;215;175;255"},                // 183
		{"good", p.good, "38;2;135;215;135"},                    // 114
		{"warn", p.warn, "38;2;215;175;95"},                     // 179
		{"bad", p.bad, "38;2;255;95;95"},                        // 203
		{"grey", p.grey, "38;2;138;138;138"},                    // 245
		{"selected", p.selected, "38;2;0;0;0;48;2;95;215;215"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	for name, want := range map[string]string{
		"audiobookbay": "38;2;255;175;95",  // 215: orange
		"abooklink":    "38;2;135;175;255", // 111: blue
		"althub":       "38;2;215;215;95",  // 185: yellow
		"nzbgeek":      "38;2;255;135;175", // 211: pink
		"dognzb":       "38;2;175;215;95",  // 149: green
	} {
		if p.sources[name] != want {
			t.Errorf("sources[%q] = %q, want %q", name, p.sources[name], want)
		}
	}
}

// A theme colour reaches the panel it styles.
func TestThemeOverride(t *testing.T) {
	cfg := config.Default()
	cfg.Theme.Details = [2]config.Colour{"#112233", "#445566"}
	p, err := newPalette(cfg.Theme, nil)
	if err != nil {
		t.Fatalf("newPalette: %v", err)
	}
	if p.details.on != "38;2;17;34;51" || p.details.off != "38;2;68;85;102" {
		t.Fatalf("details hue = %q, %q", p.details.on, p.details.off)
	}
	a := NewApp(cfg, false)
	a.width, a.height = 120, 30
	a.screen = screenResults
	a.results.detail = true
	a.results.entries = []catalog.Entry{{Identity: catalog.Identity{Source: "audiobookbay"}, Title: "Dune"}}
	view := a.View().Content
	if !strings.Contains(view, "\x1b[38;2;17;34;51m") {
		t.Fatalf("the focused details border lacks the theme colour:\n%s", view)
	}
	if strings.Contains(view, "38;2;175;135;255") {
		t.Errorf("the default details colour survived:\n%s", view)
	}
}

// Under NO_COLOR no theme colour reaches the screen.
func TestNoColorIgnoresTheme(t *testing.T) {
	a := NewApp(config.Default(), true)
	a.width, a.height = 120, 30
	a.screen = screenResults
	a.results.entries = []catalog.Entry{{Identity: catalog.Identity{Source: "audiobookbay"}, Title: "Dune"}}
	st := a.style()
	if got := st.accent("a") + st.good("g") + st.selected("s") + st.dim("d") + st.source("audiobookbay", "x"); strings.Contains(got, "\x1b[38") {
		t.Errorf("NO_COLOR emitted colour: %q", got)
	}
	for _, line := range strings.Split(a.View().Content, "\n") {
		if strings.Contains(line, "\x1b[38") {
			t.Fatalf("the NO_COLOR view contains colour: %q", line)
		}
	}
}

func TestFormatting(t *testing.T) {
	plain := style{noColor: true}
	cases := map[string]string{
		bytesText(0):                      "0 B",
		bytesText(1536):                   "1.5 KiB",
		bytesText(500 << 20):              "500 MiB",
		bytesText(3 << 30):                "3.0 GiB",
		etaText(59):                       "59s",
		etaText(125):                      "2m05s",
		etaText(3*3600 + 60):              "3h01m",
		etaText(-1):                       "",
		etaText(8640000):                  "∞",
		plain.progressBar(0.5, 10, false): "[■■■■■·····]",
		plain.progressBar(1.5, 4, false):  "[■■■■]",
		plain.progressBar(-1, 4, false):   "[····]",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if w := terminal.StringWidth(fit("a long title here", 6)); w != 6 {
		t.Fatalf("fit width = %d", w)
	}
}

// A configured indexer shows its label in the list column, coloured from its
// configured colour, while unconfigured sources keep the built-in ones.
func TestIndexerLabelsAndColours(t *testing.T) {
	a := NewApp(&config.Config{}, false).WithServices(context.Background(), Services{
		Sources: []SourceInfo{{Name: "myidx", Label: "My Indexer", Colour: "#ff8800"}},
	})
	a.results.entries = []catalog.Entry{
		{Identity: catalog.Identity{Source: "myidx"}, Title: "Dune"},
		{Identity: catalog.Identity{Source: "audiobookbay"}, Title: "Calm"},
	}
	a.results.cursor = 1 // so the first row is not the selected one
	view := strings.Join(a.listLines(90, 8), "\n")
	if !strings.Contains(view, "\x1b[38;2;255;136;0mMy Ind\x1b[0m") {
		t.Fatalf("list rows:\n%s", view)
	}
	if got := a.displayName("myidx"); got != "My Indexer" {
		t.Errorf("displayName(myidx) = %q", got)
	}
	if got := a.displayName("audiobookbay"); got != "AudioBookBay" {
		t.Errorf("displayName(audiobookbay) = %q", got)
	}
	if got := a.sourceLabel("nzbgeek"); got != "geek" {
		t.Errorf("sourceLabel(nzbgeek) = %q", got)
	}
	if got := a.sourceLabel("audiobookbay"); got != "ABB" {
		t.Errorf("sourceLabel(audiobookbay) = %q", got)
	}
	if st := a.style(); !strings.Contains(st.source("audiobookbay", "x"), "\x1b[38;2;255;175;95m") {
		t.Errorf("built-in colour lost: %q", st.source("audiobookbay", "x"))
	}
}
