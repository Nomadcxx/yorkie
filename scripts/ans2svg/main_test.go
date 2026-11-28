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
	white, black := layer(t, out, "#ffffff"), layer(t, out, "#000000")

	// Two white shapes, the full █ and the 0.75-opacity ▓, each under a black
	// border one unit wider on every side. Nothing else is drawn; in
	// particular the 45 background of the ▓ cell paints no rect.
	if got := strings.Count(out, `<rect`); got != 4 {
		t.Errorf("rects = %d, want 4 in\n%s", got, out)
	}
	for _, want := range []string{`<rect x="0" y="0" width="8" height="16"/>`, `<rect x="8" y="0" width="8" height="16" fill-opacity="0.75"/>`} {
		if !strings.Contains(white, want) {
			t.Errorf("white layer lacks %s in\n%s", want, out)
		}
	}
	for _, want := range []string{`<rect x="-1" y="-1" width="10" height="18"/>`, `<rect x="7" y="-1" width="10" height="18"/>`} {
		if !strings.Contains(black, want) {
			t.Errorf("border layer lacks %s in\n%s", want, out)
		}
	}
	if strings.Index(out, `fill="#000000"`) > strings.Index(out, `fill="#ffffff"`) {
		t.Error("the border is drawn over the glyphs")
	}
	if got := strings.Count(out, `fill="`); got != 2 {
		t.Errorf("fills = %d, want one per layer in\n%s", got, out)
	}
	if strings.Contains(out, `style="background`) {
		t.Error("root svg sets a background style")
	}
	// The canvas is 18×18 with the border; no shape may cover all of it.
	if strings.Contains(out, `width="18" height="18"`) {
		t.Error("output has a full-size background rect")
	}
	if !strings.Contains(out, `viewBox="-1 -1 18 18"`) {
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

// ─ draws a two-unit bar through the middle of its cell, merged across a run.
func TestBoxDrawingBar(t *testing.T) {
	out := render(parse("\x1b[0;97m───\x1b[0m\n"))
	if !strings.Contains(layer(t, out, "#ffffff"), `<rect x="0" y="7" width="24" height="2"/>`) {
		t.Errorf("no merged middle bar in\n%s", out)
	}
	if !strings.Contains(layer(t, out, "#000000"), `<rect x="-1" y="6" width="26" height="4"/>`) {
		t.Errorf("no border around the bar in\n%s", out)
	}
}

// layer returns the body of the <g> group filled with colour.
func layer(t *testing.T, out, colour string) string {
	t.Helper()
	_, body, ok := strings.Cut(out, `<g fill="`+colour+`">`)
	body, _, closed := strings.Cut(body, "</g>")
	if !ok || !closed {
		t.Fatalf("no %s layer in\n%s", colour, out)
	}
	return body
}
