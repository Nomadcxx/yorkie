package tui

import (
	"fmt"
	"math"
	"strings"

	terminal "github.com/charmbracelet/x/ansi"
)

// Yorkie's colours are fixed values from the xterm 256-colour cube rather than
// the terminal's 16-colour palette, which themes often repaint as
// near-identical pastels. Bubble Tea re-encodes them for the terminal, exactly
// on 256-colour ones.
const (
	tealSGR      = "38;2;95;215;215"    // 80: accent, list panel
	tealMutedSGR = "38;2;95;135;135"    // 66
	violetSGR    = "38;2;175;135;255"   // 141: details panel
	violetMuted  = "38;2;135;95;175"    // 97
	greySGR      = "38;2;138;138;138"   // 245
	headerSGR    = "38;2;95;175;175"    // 73: column headers
	labelSGR     = "38;2;175;135;215"   // 140: detail labels
	bookSGR      = "1;38;2;215;175;255" // 183: the book title in details
	goodSGR      = "38;2;135;215;135"   // 114
	warnSGR      = "38;2;215;175;95"    // 179
	badSGR       = "38;2;255;95;95"     // 203
	selectedSGR  = "38;2;0;0;0;48;2;95;215;215"
)

// hue is a panel's border colour when focused and when not.
type hue struct{ on, off string }

var (
	listHue   = hue{tealSGR, tealMutedSGR}
	detailHue = hue{violetSGR, violetMuted}
	// sourceColours tell the sources apart in the list and details.
	sourceColours = map[string]string{
		"audiobookbay": "38;2;255;175;95",  // 215: orange
		"abooklink":    "38;2;135;175;255", // 111: blue
		"althub":       "38;2;215;215;95",  // 185: yellow
		"nzbgeek":      "38;2;255;135;175", // 211: pink
		"dognzb":       "38;2;175;215;95",  // 149: green
	}
)

// style applies Yorkie's colours, or nothing under NO_COLOR.
type style struct {
	noColor bool
	// sources are the configured sources, whose colours win over the
	// built-in ones.
	sources []SourceInfo
}

func (s style) sgr(code, text string) string {
	if s.noColor || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s style) accent(t string) string   { return s.sgr("1;"+tealSGR, t) }
func (s style) dim(t string) string      { return s.sgr(greySGR, t) }
func (s style) good(t string) string     { return s.sgr(goodSGR, t) }
func (s style) warn(t string) string     { return s.sgr(warnSGR, t) }
func (s style) bad(t string) string      { return s.sgr(badSGR, t) }
func (s style) selected(t string) string { return s.sgr(selectedSGR, t) }

// source colours text by the source it names: a configured source in its
// configured colour, a built-in one in its fixed hue.
func (s style) source(name, t string) string {
	for _, src := range s.sources {
		if src.Name != name {
			continue
		}
		if rgb, err := src.Colour.RGB(); err == nil {
			return s.sgr(fmt.Sprintf("38;2;%d;%d;%d", rgb[0], rgb[1], rgb[2]), t)
		}
		break
	}
	if code, ok := sourceColours[name]; ok {
		return s.sgr(code, t)
	}
	return t
}

func cells(s string) int { return terminal.StringWidth(s) }

// box frames lines in a rounded border width cells wide, with title set into
// the top edge, in the hue's focused or muted colour. A focused box is
// double-lined under NO_COLOR.
func (s style) box(title string, lines []string, width int, focused bool, h hue) []string {
	inner := max(width-2, 1)
	glyphs := []string{"╭", "╮", "╰", "╯", "─", "│"}
	if focused && s.noColor {
		glyphs = []string{"╔", "╗", "╚", "╝", "═", "║"}
	}
	colour := h.off
	if focused {
		colour = h.on
	}
	edge := func(t string) string { return s.sgr(colour, t) }
	top, used := edge(glyphs[0]+glyphs[4]), 1
	if title != "" {
		title = terminal.Truncate(" "+title+" ", max(inner-2, 0), "…")
		top += s.sgr("1;"+colour, title)
		used += cells(title)
	}
	out := []string{top + edge(strings.Repeat(glyphs[4], max(inner-used, 0))+glyphs[1])}
	for _, line := range lines {
		out = append(out, edge(glyphs[5])+fit(line, inner)+edge(glyphs[5]))
	}
	return append(out, edge(glyphs[2]+strings.Repeat(glyphs[4], inner)+glyphs[3]))
}

// panel is a box height lines tall, filled with blank lines or cut to fit.
func (s style) panel(title string, lines []string, width, height int, focused bool, h hue) []string {
	inside := make([]string, max(height-2, 0))
	copy(inside, lines)
	return s.box(title, inside, width, focused, h)
}

// center pads s on the left to sit in the middle of width cells.
func center(s string, width int) string {
	return strings.Repeat(" ", max((width-cells(s))/2, 0)) + s
}

var displayNames = map[string]string{"audiobookbay": "AudioBookBay", "abooklink": "abook.link", "althub": "altHUB", "nzbgeek": "NZBgeek", "dognzb": "DOGnzb", "qbittorrent": "qBittorrent", "sabnzbd": "SABnzbd"}

// displayName is a source or downloader as the user knows it.
func (m App) displayName(name string) string {
	for _, src := range m.svc.Sources {
		if src.Name == name && src.Label != "" {
			return src.Label
		}
	}
	if d, ok := displayNames[name]; ok {
		return d
	}
	return name
}

var oneLine = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// fit truncates or pads s to exactly width display cells on one line.
func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = terminal.Truncate(oneLine.Replace(s), width, "…")
	return s + strings.Repeat(" ", max(0, width-terminal.StringWidth(s)))
}

// wrapLines wraps text to at most limit lines, ending the last in "…" when
// text remains.
func wrapLines(text string, width, limit int) []string {
	lines := wrap(text, width)
	if len(lines) > limit {
		lines = append(lines[:limit-1], terminal.Truncate(strings.Join(lines[limit-1:], " "), width, "…"))
	}
	return lines
}

// wrap word-wraps text to width and returns its lines.
func wrap(text string, width int) []string {
	if width < 1 {
		return nil
	}
	return strings.Split(terminal.Wrap(text, width, ""), "\n")
}

func bytesText(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	unit := -1
	for value >= 1024 && unit < 4 {
		value /= 1024
		unit++
	}
	format := "%.0f %s"
	if value < 10 {
		format = "%.1f %s"
	}
	return fmt.Sprintf(format, value, []string{"KiB", "MiB", "GiB", "TiB", "PiB"}[unit])
}

func speedText(bps *int64) string {
	if bps == nil || *bps <= 0 {
		return ""
	}
	return bytesText(*bps) + "/s"
}

func etaText(seconds int64) string {
	switch {
	case seconds < 0:
		return ""
	case seconds >= 100*24*3600:
		return "∞"
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	default:
		return fmt.Sprintf("%dh%02dm", seconds/3600, seconds%3600/60)
	}
}

func progressBar(fraction float64, width int, noColor bool) string {
	if math.IsNaN(fraction) {
		fraction = 0
	}
	filled := int(math.Round(min(max(fraction, 0), 1) * float64(width)))
	bar := strings.Repeat("■", filled)
	if !noColor && bar != "" {
		bar = "\x1b[" + tealSGR + "m" + bar + "\x1b[0m"
	}
	return "[" + bar + strings.Repeat("·", width-filled) + "]"
}
