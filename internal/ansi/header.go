package ansi

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Nomadcxx/yorkie"
	terminal "github.com/charmbracelet/x/ansi"
)

var header = renderANSIText(strings.TrimSuffix(yorkie.HeaderArt(), "\n"))

// Wordmark replaces the header where the art does not fit.
const Wordmark = "yorkie"

func Header(width int, noColor bool) string {
	art := header
	if noColor {
		art = terminal.Strip(art)
	}
	rows := strings.Split(art, "\n")
	blockWidth := 0
	for _, row := range rows {
		blockWidth = max(blockWidth, terminal.StringWidth(row))
	}
	// The art needs a cell of margin on each side.
	if width < blockWidth+2 {
		return Wordmark
	}
	padding := strings.Repeat(" ", max(0, (width-blockWidth)/2))
	return padding + strings.Join(rows, "\n"+padding)
}

func renderANSIText(art string) string {
	var out strings.Builder
	var state byte
	for len(art) > 0 {
		seq, width, n, next := terminal.DecodeSequence(art, state, nil)
		if n == 0 {
			break
		}
		state = next
		art = art[n:]
		if seq == "\n" || (width > 0 && utf8.ValidString(seq) && strings.IndexFunc(seq, unicode.IsControl) == -1) {
			out.WriteString(seq)
			continue
		}
		params, csi := strings.CutPrefix(seq, "\x1b[")
		params, sgr := strings.CutSuffix(params, "m")
		if csi && sgr && strings.Trim(params, "0123456789;:") == "" {
			out.WriteString(seq)
		}
	}
	return out.String()
}
