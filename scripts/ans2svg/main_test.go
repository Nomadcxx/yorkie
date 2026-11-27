package main

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func TestParseAndRender(t *testing.T) {
	grid := parse("\x1b[0;33m█\x1b[0;33;45m▓\x1b[0m\n")
	if len(grid) != 1 {
		t.Fatalf("parse returned %d rows, want 1", len(grid))
	}
	if len(grid[0]) != 2 {
		t.Fatalf("parse returned %d cells, want 2", len(grid[0]))
	}
	want := []cell{{r: '█', fg: 33, bg: -1}, {r: '▓', fg: 33, bg: 45}}
	for i, c := range want {
		if grid[0][i] != c {
			t.Errorf("cell %d = %+v, want %+v", i, grid[0][i], c)
		}
	}

	out := render(grid)

	// One background rect for the ▓ cell's magenta background, nothing else.
	if got := strings.Count(out, `fill="#b4469c"`); got != 1 {
		t.Errorf("background rects = %d, want 1 in\n%s", got, out)
	}
	// Two yellow foreground shapes: the full █ and the 0.75-opacity ▓.
	if got := strings.Count(out, `fill="#e5b400"`); got != 2 {
		t.Errorf("foreground shapes = %d, want 2 in\n%s", got, out)
	}
	if got := strings.Count(out, `fill-opacity="0.75"`); got != 1 {
		t.Errorf("0.75-opacity shapes = %d, want 1 in\n%s", got, out)
	}
	if strings.Contains(out, `style="background`) {
		t.Error("root svg sets a background style")
	}
	// The canvas is 16×16 here; no shape may cover all of it.
	if strings.Contains(out, `width="16" height="16"`) {
		t.Error("output has a full-size background rect")
	}
	if !strings.Contains(out, `viewBox="0 0 16 16"`) {
		t.Errorf("viewBox missing or wrong in\n%s", out)
	}
	if !strings.Contains(out, `shape-rendering="crispEdges"`) {
		t.Error("root svg lacks shape-rendering=\"crispEdges\"; " +
			"anti-aliased abutting rects would show hairline seams")
	}

	dec := xml.NewDecoder(strings.NewReader(out))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("output is not valid XML: %v\n%s", err, out)
		}
	}
}
