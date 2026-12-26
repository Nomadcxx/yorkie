package ansi

import (
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie"
	terminal "github.com/charmbracelet/x/ansi"
)

func TestHeader(t *testing.T) {
	if got := renderANSIText("\x1b[94mY\x1b[2J\x1b]0;bad\x07\r\x1b[0m"); got != "\x1b[94mY\x1b[0m" {
		t.Fatalf("header allowed non-SGR controls: %q", got)
	}
	// The art is 53 cells wide; it needs one cell of padding on each side.
	wide := Header(55, false)
	if strings.Count(wide, "\x1b[") != strings.Count(yorkie.HeaderArt(), "\x1b[") {
		t.Fatal("authored color sequences changed")
	}
	plain := Header(55, true)
	if terminal.Strip(wide) != plain || strings.ContainsRune(plain, '\x1b') {
		t.Fatal("no-color header differs in more than color")
	}
	rows := strings.Split(plain, "\n")
	if len(rows) != 7 {
		t.Fatalf("header has %d rows", len(rows))
	}
	for _, row := range rows {
		if terminal.StringWidth(row) != 54 {
			t.Fatalf("header row width = %d; want 53 plus left padding", terminal.StringWidth(row))
		}
	}
	for _, width := range []int{40, 54} {
		if Header(width, false) != Wordmark {
			t.Fatalf("a %d-column header overflows instead of using the wordmark", width)
		}
	}
	if Header(40, false) != "yorkie" {
		t.Fatal("missing narrow fallback")
	}
}
