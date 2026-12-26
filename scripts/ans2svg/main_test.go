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
	want := []cell{{r: '█', fg: "#aa5500"}, {r: '▓', fg: "#aa5500", bg: "#aa00aa"}}
	for i, c := range want {
		if grid[0][i] != c {
			t.Errorf("cell %d = %+v, want %+v", i, grid[0][i], c)
		}
	}

	out := render(grid)
	art, black := layer(t, out, `<g>`), layer(t, out, `<g fill="#000000">`)

	// Three shapes, the full █, the ▓ cell's background and the 0.75-opacity
	// ▓ over it, each under a black border one unit wider on every side.
	if got := strings.Count(out, `<rect`); got != 6 {
		t.Errorf("rects = %d, want 6 in\n%s", got, out)
	}
	for _, want := range []string{`<rect x="0" y="0" width="8" height="16" fill="#aa5500"/>`,
		`<rect x="8" y="0" width="8" height="16" fill="#aa00aa"/>`, `<rect x="8" y="0" width="8" height="16" fill="#aa5500" fill-opacity="0.75"/>`} {
		if !strings.Contains(art, want) {
			t.Errorf("art layer lacks %s in\n%s", want, out)
		}
	}
	for _, want := range []string{`<rect x="-1" y="-1" width="10" height="18"/>`, `<rect x="7" y="-1" width="10" height="18"/>`} {
		if !strings.Contains(black, want) {
			t.Errorf("border layer lacks %s in\n%s", want, out)
		}
	}
	if strings.Index(out, `<g fill="#000000">`) > strings.Index(out, `<g>`) {
		t.Error("the border is drawn over the glyphs")
	}
	if strings.Index(art, "#aa00aa") > strings.Index(art, "fill-opacity") {
		t.Error("a background is drawn over its glyph")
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
	if !strings.Contains(layer(t, out, `<g>`), `<rect x="0" y="7" width="24" height="2" fill="#ffffff"/>`) {
		t.Errorf("no merged middle bar in\n%s", out)
	}
	if !strings.Contains(layer(t, out, `<g fill="#000000">`), `<rect x="-1" y="6" width="26" height="4"/>`) {
		t.Errorf("no border around the bar in\n%s", out)
	}
}

// Half blocks fill their own half of the cell, and trailing blanks do not
// widen the canvas.
func TestHalfBlocks(t *testing.T) {
	out := render(parse("\x1b[36m▐▌ \x1b[0m\n"))
	if !strings.Contains(out, `<rect x="4" y="0" width="8" height="16" fill="#00aaaa"/>`) || !strings.Contains(out, `viewBox="-1 -1 18 18"`) {
		t.Errorf("wrong half blocks in\n%s", out)
	}
}

// layer returns the body of the <g> group that starts with open.
func layer(t *testing.T, out, open string) string {
	t.Helper()
	_, body, ok := strings.Cut(out, open)
	body, _, closed := strings.Cut(body, "</g>")
	if !ok || !closed {
		t.Fatalf("no %s layer in\n%s", open, out)
	}
	return body
}
