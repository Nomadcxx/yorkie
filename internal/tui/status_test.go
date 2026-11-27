package tui

import (
	"context"
	"strings"
	"testing"

	terminal "github.com/charmbracelet/x/ansi"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
)

func TestFormatting(t *testing.T) {
	cases := map[string]string{
		bytesText(0):               "0 B",
		bytesText(1536):            "1.5 KiB",
		bytesText(500 << 20):       "500 MiB",
		bytesText(3 << 30):         "3.0 GiB",
		etaText(59):                "59s",
		etaText(125):               "2m05s",
		etaText(3*3600 + 60):       "3h01m",
		etaText(-1):                "",
		etaText(8640000):           "∞",
		progressBar(0.5, 10, true): "[■■■■■·····]",
		progressBar(1.5, 4, true):  "[■■■■]",
		progressBar(-1, 4, true):   "[····]",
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
	if st := a.style(); !strings.Contains(st.source("audiobookbay", "x"), "\x1b["+sourceColours["audiobookbay"]+"m") {
		t.Errorf("built-in colour lost: %q", st.source("audiobookbay", "x"))
	}
}
