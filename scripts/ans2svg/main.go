// ans2svg renders ANSI art (yorkie.ans) as an SVG for the README header.
//
// Usage: go run ./scripts/ans2svg yorkie.ans > docs/yorkie.svg
//
// Every glyph becomes a plain shape, never text, so the result looks the
// same everywhere. Cells are 8×16 units; horizontal runs of the same shape
// and colour merge into one rect to keep the file small.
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

// cell is one character of the art with its SGR colour numbers; -1 means the
// terminal default.
type cell struct {
	r  rune
	fg int
	bg int
}

// color maps the two SGR numbers of yorkie.ans to hex values chosen to read
// on GitHub's light and dark themes. Unknown numbers return "" and are not
// drawn.
func color(sgr int) string {
	switch sgr {
	case 33:
		return "#e5b400"
	case 45:
		return "#b4469c"
	default:
		return ""
	}
}

// parse turns the escape sequences in ans into a grid, one row per line.
// Only the SGR (colour) sequences used by the art are interpreted; every
// other byte is part of a glyph.
func parse(ans string) [][]cell {
	rows := strings.Split(strings.TrimSuffix(ans, "\n"), "\n")
	grid := make([][]cell, 0, len(rows))
	for _, row := range rows {
		fg, bg := -1, -1
		cells := make([]cell, 0, len(row))
		for i := 0; i < len(row); {
			if row[i] == 0x1b {
				var n int
				fg, bg, n = applySGR(row[i:], fg, bg)
				i += n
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

// applySGR reads the escape sequence at the start of s, applies its colour
// codes to fg and bg and returns the new pair and the length of the sequence.
func applySGR(s string, fg, bg int) (int, int, int) {
	end := strings.IndexByte(s, 'm')
	if !strings.HasPrefix(s, "\x1b[") || end < 0 {
		return fg, bg, 1
	}
	params := s[len("\x1b["):end]
	if params == "" {
		params = "0"
	}
	for _, p := range strings.Split(params, ";") {
		code, err := strconv.Atoi(p)
		if err != nil {
			continue
		}
		switch {
		case code == 0:
			fg, bg = -1, -1
		case code >= 30 && code <= 37:
			fg = code
		case code >= 40 && code <= 47:
			bg = code
		}
	}
	return fg, bg, end + 1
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

// render draws the grid as an SVG: all background rects first, then the glyph
// shapes on top, so translucent glyphs always sit above their cell's
// background. The root svg carries no background of its own.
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
	// declares no width/height and no background style: it scales to its
	// container and stays transparent.
	fmt.Fprintf(&b, "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 %d %d\" shape-rendering=\"crispEdges\">\n",
		cols*cellWidth, rows*cellHeight)
	for y, row := range grid {
		for x := 0; x < len(row); {
			bg := row[x].bg
			end := x + 1
			if bg != -1 && color(bg) != "" {
				for end < len(row) && row[end].bg == bg {
					end++
				}
				fmt.Fprintf(&b, "\t<rect x=\"%d\" y=\"%d\" width=\"%d\" height=\"%d\" fill=\"%s\"/>\n",
					x*cellWidth, y*cellHeight, (end-x)*cellWidth, cellHeight, color(bg))
			}
			x = end
		}
	}
	for y, row := range grid {
		for x := 0; x < len(row); {
			c := row[x]
			yOff, height, opacity, ok := shape(c.r)
			fg := color(c.fg)
			end := x + 1
			if ok && fg != "" {
				for end < len(row) {
					n := row[end]
					nOff, nHeight, nOpacity, nOk := shape(n.r)
					if !nOk || n.fg != c.fg || nOff != yOff || nHeight != height || nOpacity != opacity {
						break
					}
					end++
				}
				fmt.Fprintf(&b, "\t<rect x=\"%d\" y=\"%d\" width=\"%d\" height=\"%d\" fill=\"%s\"",
					x*cellWidth, y*cellHeight+yOff, (end-x)*cellWidth, height, fg)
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
