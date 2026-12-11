package tui

import (
	"slices"
	"testing"
)

// Links open with the desktop viewer of each OS: open on macOS, the URL
// protocol handler on Windows, xdg-open everywhere else.
func TestOpenerPerPlatform(t *testing.T) {
	for _, tt := range []struct {
		goos string
		want []string
	}{
		{"darwin", []string{"open"}},
		{"windows", []string{"rundll32", "url.dll,FileProtocolHandler"}},
		{"linux", []string{"xdg-open"}},
		{"freebsd", []string{"xdg-open"}},
	} {
		if got := opener(tt.goos); !slices.Equal(got, tt.want) {
			t.Errorf("opener(%s) = %q, want %q", tt.goos, got, tt.want)
		}
	}
}
