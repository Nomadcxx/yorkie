package tui

import "testing"

// Links open with the desktop viewer of each OS: open on macOS, xdg-open
// everywhere else.
func TestOpenerPerPlatform(t *testing.T) {
	if got := opener("darwin"); got != "open" {
		t.Errorf("opener(darwin) = %q, want open", got)
	}
	for _, goos := range []string{"linux", "freebsd", "windows"} {
		if got := opener(goos); got != "xdg-open" {
			t.Errorf("opener(%s) = %q, want xdg-open", goos, got)
		}
	}
}
