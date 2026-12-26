// ans2svg renders ANSI art (yorkon.ans) as an SVG for the README header.
//
// Usage: go run ./scripts/ans2svg yorkon.ans > docs/yorkie.svg
//
// Every glyph becomes a shape in the art's own colours, never text, over a thin
// black border on a transparent canvas, so the result looks the same everywhere
// and keeps its edges on light and dark backgrounds. Cells are 8×16 units;
// horizontal runs of the same shape merge into one rect to keep the file small.
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	cellWidth  = 8
	cellHeight = 16
)

// cell is one character of the art with the colours it is drawn in. An empty
// bg is transparent.
type cell struct {
	r      rune
	fg, bg string
}

// colours are the standard VGA text colours by SGR foreground code; a
// background code is ten higher.
var colours = map[int]string{
	30: "#000000", 31: "#aa0000", 32: "#00aa00", 33: "#aa5500", 34: "#0000aa", 35: "#aa00aa", 36: "#00aaaa", 37: "#aaaaaa",
	90: "#555555", 91: "#ff5555", 92: "#55ff55", 93: "#ffff55", 94: "#5555ff", 95: "#ff55ff", 96: "#55ffff", 97: "#ffffff",
}

const defaultColour = "#aaaaaa"

// parse turns the escape sequences in ans into a grid, one row per line.
func parse(ans string) [][]cell {
	rows := strings.Split(strings.TrimSuffix(ans, "\n"), "\n")
	grid := make([][]cell, 0, len(rows))
	fg, bg := defaultColour, ""
	for _, row := range rows {
		cells := make([]cell, 0, len(row))
		for i := 0; i < len(row); {
			if row[i] == 0x1b {
				n, params := sgr(row[i:])
				i += n
				for _, param := range params {
					switch code, _ := strconv.Atoi(param); {
					case code == 0:
						fg, bg = defaultColour, ""
					case colours[code] != "":
						fg = colours[code]
					case colours[code-10] != "":
						bg = colours[code-10]
					}
				}
				continue
			}
			r, width := utf8.DecodeRuneInString(row[i:])
			cells = append(cells, cell{r: r, fg: fg, bg: bg})
			i += width
		}
		grid = append(grid, cells)
	}
	return grid
}

// sgr returns the length of the escape sequence at the start of s and its
// parameters.
func sgr(s string) (int, []string) {
	end := strings.IndexByte(s, 'm')
	if !strings.HasPrefix(s, "\x1b[") || end < 0 {
		return 1, nil
	}
	return end + 1, strings.Split(s[2:end], ";")
}

// rect is a coloured area. Its opacity is under 1 for the shade glyphs, which
// let the background through.
type rect struct {
	x, y, width, height int
	fill                string
	opacity             float64
}

// shape returns the part of a cell a glyph paints and its opacity; a glyph
// that paints nothing has no width.
func shape(r rune) rect {
	switch r {
	case '█':
		return rect{width: cellWidth, height: cellHeight, opacity: 1}
	case '▀':
		return rect{width: cellWidth, height: cellHeight / 2, opacity: 1}
	case '▄':
		return rect{y: cellHeight / 2, width: cellWidth, height: cellHeight / 2, opacity: 1}
	case '▌':
		return rect{width: cellWidth / 2, height: cellHeight, opacity: 1}
	case '▐':
		return rect{x: cellWidth / 2, width: cellWidth / 2, height: cellHeight, opacity: 1}
	case '░':
		return rect{width: cellWidth, height: cellHeight, opacity: 0.25}
	case '▒':
		return rect{width: cellWidth, height: cellHeight, opacity: 0.5}
	case '▓':
		return rect{width: cellWidth, height: cellHeight, opacity: 0.75}
	case '─':
		return rect{y: cellHeight/2 - 1, width: cellWidth, height: 2, opacity: 1}
	}
	return rect{}
}

// outline is how far the black border reaches past each shape, in units.
const outline = 1

// rects lists what the grid paints, each cell's background before its glyph.
// A rect that continues the one to its left joins it.
func rects(grid [][]cell) []rect {
	var out []rect
	for y, row := range grid {
		var backs, glyphs []rect
		add := func(to *[]rect, r rect) {
			if n := len(*to); n > 0 {
				last := &(*to)[n-1]
				if last.x+last.width == r.x && last.y == r.y && last.height == r.height &&
					last.fill == r.fill && last.opacity == r.opacity {
					last.width += r.width
					return
				}
			}
			*to = append(*to, r)
		}
		for x, c := range row {
			if c.bg != "" {
				add(&backs, rect{x * cellWidth, y * cellHeight, cellWidth, cellHeight, c.bg, 1})
			}
			if g := shape(c.r); g.width > 0 {
				g.x, g.y, g.fill = g.x+x*cellWidth, g.y+y*cellHeight, c.fg
				add(&glyphs, g)
			}
		}
		out = append(append(out, backs...), glyphs...)
	}
	return out
}

// render draws the grid on a transparent canvas. The border is every shape
// grown by outline units and drawn first in black, so the colours cover the
// seams between neighbouring shapes and only the outer edge shows.
func render(grid [][]cell) string {
	cols := 0
	for _, row := range grid {
		// Trailing blanks would push the art off centre.
		for x, c := range row {
			if c.r != ' ' || c.bg != "" {
				cols = max(cols, x+1)
			}
		}
	}
	shapes := rects(grid)

	var b strings.Builder
	// crispEdges disables anti-aliasing on the abutting rects, which otherwise
	// leaves faint hairline seams at every cell and run boundary. The header
	// declares no width/height and no background of its own: it scales to its
	// container and stays transparent. The viewBox leaves room for the border.
	fmt.Fprintf(&b, "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"%d %d %d %d\" shape-rendering=\"crispEdges\">\n",
		-outline, -outline, cols*cellWidth+2*outline, len(grid)*cellHeight+2*outline)
	b.WriteString("<g fill=\"#000000\">\n")
	for _, r := range shapes {
		fmt.Fprintf(&b, "\t<rect x=\"%d\" y=\"%d\" width=\"%d\" height=\"%d\"/>\n",
			r.x-outline, r.y-outline, r.width+2*outline, r.height+2*outline)
	}
	b.WriteString("</g>\n<g>\n")
	for _, r := range shapes {
		fmt.Fprintf(&b, "\t<rect x=\"%d\" y=\"%d\" width=\"%d\" height=\"%d\" fill=\"%s\"", r.x, r.y, r.width, r.height, r.fill)
		if r.opacity < 1 {
			fmt.Fprintf(&b, " fill-opacity=\"%s\"", strconv.FormatFloat(r.opacity, 'g', -1, 64))
		}
		b.WriteString("/>\n")
	}
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: ans2svg <file.ans>")
		os.Exit(1)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(render(parse(string(data))))
}
