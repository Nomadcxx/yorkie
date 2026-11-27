package tui

import (
	"testing"

	terminal "github.com/charmbracelet/x/ansi"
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
