// ans2svg renders ANSI art (yorkie1.ans) as an SVG for the README header.
//
// Usage: go run ./scripts/ans2svg yorkie1.ans > docs/yorkie.svg
//
// Every glyph becomes a plain white shape with a black border, never text,
// drawn on a transparent canvas, so the result looks the same everywhere and
// keeps its edges on light and dark backgrounds. Cells are 8×16 units;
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

// cell is one character of the art. Colours are not kept: the header is
// white on transparent, so the parser consumes the SGR sequences that set
// them and discards their parameters.
type cell struct {
	r rune
}

// parse turns the escape sequences in ans into a grid, one row per line.
// Only the SGR (colour) sequences used by the art are skipped; every other
// byte is part of a glyph.
func parse(ans string) [][]cell {
	rows := strings.Split(strings.TrimSuffix(ans, "\n"), "\n")
	grid := make([][]cell, 0, len(rows))
	for _, row := range rows {
		cells := make([]cell, 0, len(row))
		for i := 0; i < len(row); {
			if row[i] == 0x1b {
				i += skipSGR(row[i:])
				continue
			}
			r, width := utf8.DecodeRuneInString(row[i:])
			cells = append(cells, cell{r: r})
			i += width
		}
		grid = append(grid, cells)
	}
	return grid
}

// skipSGR returns the length of the escape sequence at the start of s. The
// colours it selects are ignored, but the bytes must not be mistaken for
// glyphs.
func skipSGR(s string) int {
	end := strings.IndexByte(s, 'm')
	if !strings.HasPrefix(s, "\x1b[") || end < 0 {
		return 1
	}
	return end + 1
}

// shape returns the vertical slice of a cell that a glyph paints and its fill
// opacity, or ok == false for glyphs that draw nothing (spaces). ░▒▓ shade the
// full cell at 0.25, 0.5 and 0.75; █ fills it, ▀ and ▄ fill half of it and ─
// draws a two-unit bar through its middle.
func shape(r rune) (yOff, height int, opacity float64, ok bool) {
	switch r {
	case '█':
		return 0, cellHeight, 1, true
	case '▀':
		return 0, cellHeight / 2, 1, true
	case '▄':
		return cellHeight / 2, cellHeight / 2, 1, true
	case '░':
		return 0, cellHeight, 0.25, true
	case '▒':
		return 0, cellHeight, 0.5, true
	case '▓':
		return 0, cellHeight, 0.75, true
	case '─':
		return cellHeight/2 - 1, 2, 1, true
	default:
		return 0, 0, 0, false
	}
}

// outline is how far the black border reaches past each glyph, in units.
const outline = 1

// run is a horizontal stretch of cells that paint the same shape.
type run struct {
	x, y, width, height int
	opacity             float64
}

// runs merges each row's neighbouring cells of the same shape into one run.
func runs(grid [][]cell) []run {
	var out []run
	for y, row := range grid {
		for x := 0; x < len(row); {
			yOff, height, opacity, ok := shape(row[x].r)
			end := x + 1
			if ok {
				for end < len(row) {
					nOff, nHeight, nOpacity, nOk := shape(row[end].r)
					if !nOk || nOff != yOff || nHeight != height || nOpacity != opacity {
						break
					}
					end++
				}
				out = append(out, run{x * cellWidth, y*cellHeight + yOff, (end - x) * cellWidth, height, opacity})
			}
			x = end
		}
	}
	return out
}

// render draws the grid as white shapes with a black border on a transparent
// canvas. Whatever foreground or background an SGR sequence selected, glyphs
// are #ffffff and nothing is drawn for a cell's background. The border is
// every shape grown by outline units and drawn first in black, so the white
// covers the seams between neighbouring shapes and only the outer edge shows.
func render(grid [][]cell) string {
	rows := len(grid)
	cols := 0
	for _, row := range grid {
		if len(row) > cols {
			cols = len(row)
		}
	}
	shapes := runs(grid)

	var b strings.Builder
	// crispEdges disables anti-aliasing on the abutting rects, which otherwise
	// leaves faint hairline seams at every cell and run boundary. The header
	// declares no width/height and no background of its own: it scales to its
	// container and stays transparent. The viewBox leaves room for the border.
	fmt.Fprintf(&b, "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"%d %d %d %d\" shape-rendering=\"crispEdges\">\n",
		-outline, -outline, cols*cellWidth+2*outline, rows*cellHeight+2*outline)
	b.WriteString("<g fill=\"#000000\">\n")
	for _, r := range shapes {
		fmt.Fprintf(&b, "\t<rect x=\"%d\" y=\"%d\" width=\"%d\" height=\"%d\"/>\n",
			r.x-outline, r.y-outline, r.width+2*outline, r.height+2*outline)
	}
	b.WriteString("</g>\n<g fill=\"#ffffff\">\n")
	for _, r := range shapes {
		fmt.Fprintf(&b, "\t<rect x=\"%d\" y=\"%d\" width=\"%d\" height=\"%d\"", r.x, r.y, r.width, r.height)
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
