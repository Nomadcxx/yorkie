package cover

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/config"
	terminal "github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// maxPixels bounds the transmitted side so a cover stays a small payload.
const maxPixels = 480

// Detect reports whether covers should use Kitty graphics. Auto enables them
// only for terminals known to support Unicode placeholders, and never inside
// tmux, GNU screen or zellij, which do not pass the protocol through.
func Detect(protocol config.CoverProtocol, getenv func(string) string) bool {
	switch protocol {
	case config.CoverKitty:
		return true
	case config.CoverNone:
		return false
	}
	term := getenv("TERM")
	if getenv("TMUX") != "" || getenv("ZELLIJ") != "" || getenv("STY") != "" || strings.HasPrefix(term, "screen") || strings.HasPrefix(term, "tmux") {
		return false
	}
	return term == "xterm-kitty" || term == "xterm-ghostty" || getenv("TERM_PROGRAM") == "ghostty" || getenv("KITTY_WINDOW_ID") != ""
}

// Transmit uploads img as image id with a virtual placement of cols×rows
// cells. The placement appears wherever Placeholder's cells are drawn, so the
// renderer never has to position graphics itself. id must be 1–255.
func Transmit(img image.Image, id, cols, rows int) (string, error) {
	var out strings.Builder
	err := kitty.EncodeGraphics(&out, Shrink(img), &kitty.Options{
		Action: kitty.TransmitAndPut, ID: id, Format: kitty.PNG, Transmission: kitty.Direct,
		Quiet: 2, VirtualPlacement: true, Columns: cols, Rows: rows, Chunk: true,
	})
	if err != nil {
		return "", fmt.Errorf("encode cover: %w", err)
	}
	return out.String(), nil
}

// Placeholder returns rows lines of cols placeholder cells for image id. The
// 256-colour foreground carries the id. Every cell names its row and column,
// so a renderer that redraws part of a line still places it correctly.
func Placeholder(id, cols, rows int) string {
	lines := make([]string, rows)
	for row := range lines {
		var line strings.Builder
		fmt.Fprintf(&line, "\x1b[38;5;%dm", id)
		for col := range cols {
			line.WriteRune(kitty.Placeholder)
			line.WriteRune(kitty.Diacritic(row))
			line.WriteRune(kitty.Diacritic(col))
		}
		line.WriteString("\x1b[39m")
		lines[row] = line.String()
	}
	return strings.Join(lines, "\n")
}

// Delete frees image id and its placements.
func Delete(id int) string {
	return terminal.KittyGraphics(nil, fmt.Sprintf("a=d,d=I,i=%d,q=2", id))
}

// Shrink box-averages img to the transmitted size. It is slow for large
// covers, so callers run it off the UI loop; Transmit repeats it as a no-op.
func Shrink(img image.Image) image.Image {
	limit := maxPixels
	b := img.Bounds()
	step := max((b.Dx()+limit-1)/limit, (b.Dy()+limit-1)/limit, 1)
	if step == 1 {
		return img
	}
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()/step, b.Dy()/step))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			var r, g, bl, a, n uint32
			for dy := range step {
				for dx := range step {
					cr, cg, cb, ca := img.At(b.Min.X+x*step+dx, b.Min.Y+y*step+dy).RGBA()
					r, g, bl, a, n = r+cr, g+cg, bl+cb, a+ca, n+1
				}
			}
			out.Set(x, y, color.RGBA64{uint16(r / n), uint16(g / n), uint16(bl / n), uint16(a / n)})
		}
	}
	return out
}
