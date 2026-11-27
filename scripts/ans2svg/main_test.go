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
	want := []cell{{r: '█'}, {r: '▓'}}
	for i, c := range want {
		if grid[0][i] != c {
			t.Errorf("cell %d = %+v, want %+v", i, grid[0][i], c)
		}
	}

	out := render(grid)

	// Two white shapes: the full █ and the 0.75-opacity ▓. Nothing else is
	// drawn; in particular the 45 background of the ▓ cell paints no rect.
	if got := strings.Count(out, `<rect`); got != 2 {
		t.Errorf("rects = %d, want 2 in\n%s", got, out)
	}
	if got := strings.Count(out, `fill="#ffffff"`); got != 2 {
		t.Errorf("white shapes = %d, want 2 in\n%s", got, out)
	}
	if got := strings.Count(out, `fill="`); got != strings.Count(out, `fill="#ffffff"`) {
		t.Error("output contains a non-white fill")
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
	// crispEdges belongs on the root svg element, where it inherits to rects.
	tag, _, _ := strings.Cut(out, ">")
	if !strings.HasPrefix(out, "<svg ") || !strings.Contains(tag, `shape-rendering="crispEdges"`) {
		t.Errorf("root svg tag lacks shape-rendering=\"crispEdges\"; opening tag was %q", tag)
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
