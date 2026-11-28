package ansi

import (
	"strings"
	"testing"

	terminal "github.com/charmbracelet/x/ansi"
)

func TestHeader(t *testing.T) {
	if got := renderANSIText("\x1b[94mY\x1b[2J\x1b]0;bad\x07\r\x1b[0m"); got != "\x1b[94mY\x1b[0m" {
		t.Fatalf("header allowed non-SGR controls: %q", got)
	}
	// The art is 74 cells wide; it needs one cell of padding on each side.
	wide := Header(76, false)
	if strings.Count(wide, "\x1b[") != 77 {
		t.Fatal("authored color sequences changed")
	}
	plain := Header(76, true)
	if terminal.Strip(wide) != plain || strings.ContainsRune(plain, '\x1b') {
		t.Fatal("no-color header differs in more than color")
	}
	rows := strings.Split(plain, "\n")
	if len(rows) != 3 {
		t.Fatalf("header has %d rows", len(rows))
	}
	for _, row := range rows {
		if terminal.StringWidth(row) != 75 {
			t.Fatalf("header row width = %d; want 74 plus left padding", terminal.StringWidth(row))
		}
	}
	for _, width := range []int{60, 75} {
		if Header(width, false) != Wordmark {
			t.Fatalf("a %d-column header overflows instead of using the wordmark", width)
		}
	}
	if Header(40, false) != "yorkie" {
		t.Fatal("missing narrow fallback")
	}
}
