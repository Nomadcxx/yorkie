// ans2svg renders ANSI art (yorkie.ans) as an SVG for the README header.
//
// Usage: go run ./scripts/ans2svg yorkie.ans > docs/yorkie.svg
//
// Every glyph becomes a plain white shape, never text, drawn on a fully
// transparent canvas, so the result looks the same everywhere and reads as
// white art on GitHub's dark theme. Cells are 8×16 units; horizontal runs of
// the same shape merge into one rect to keep the file small.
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
// full cell at 0.25, 0.5 and 0.75; █ fills it and ▀ and ▄ fill half of it.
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
	default:
		return 0, 0, 0, false
	}
}

// render draws the grid as an SVG of white shapes on a transparent canvas.
// The only colour drawn is white: whatever foreground or background an SGR
// sequence selected, every glyph is #ffffff and nothing is ever drawn for a
// cell's background.
func render(grid [][]cell) string {
	rows := len(grid)
	cols := 0
	for _, row := range grid {
		if len(row) > cols {
			cols = len(row)
		}
	}

	var b strings.Builder
	// crispEdges disables anti-aliasing on the abutting rects, which otherwise
	// leaves faint hairline seams at every cell and run boundary. The header
	// declares no width/height and no background of its own: it scales to its
	// container and stays fully transparent.
	fmt.Fprintf(&b, "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 %d %d\" shape-rendering=\"crispEdges\">\n",
		cols*cellWidth, rows*cellHeight)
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
				fmt.Fprintf(&b, "\t<rect x=\"%d\" y=\"%d\" width=\"%d\" height=\"%d\" fill=\"%s\"",
					x*cellWidth, y*cellHeight+yOff, (end-x)*cellWidth, height, "#ffffff")
				if opacity < 1 {
					fmt.Fprintf(&b, " fill-opacity=\"%s\"",
						strconv.FormatFloat(opacity, 'g', -1, 64))
				}
				b.WriteString("/>\n")
			}
			x = end
		}
	}
	b.WriteString("</svg>\n")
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
