package tui

import (
	"fmt"
	"math"
	"strings"

	terminal "github.com/charmbracelet/x/ansi"

	"github.com/Nomadcxx/yorkie/internal/config"
)

// greySGR is the mid-grey of secondary text (xterm 245). It is not themed.
const greySGR = "38;2;138;138;138"

// hue is a panel's border colour when focused and when not.
type hue struct{ on, off string }

// palette is Yorkie's colours as SGR bodies, rendered from a config.Theme.
// They are truecolour values rather than the terminal's 16-colour palette,
// which themes often repaint as near-identical pastels. Bubble Tea
// re-encodes them for the terminal, exactly on 256-colour ones.
type palette struct {
	// list and details are the two panels' border hues.
	list, details hue
	// title carries its bold prefix; selected is black text on the accent
	// background; grey is fixed.
	accent, header, label, title, good, warn, bad, grey, selected string
	// sources colour source labels by name, configured ones included.
	sources map[string]string
}

// newPalette renders a theme into SGR bodies. sources are the configured
// sources, whose colours win over the theme's; a source colour that does not
// parse is ignored. A theme colour that does not parse is an error:
// config.Validate rules those out, so callers fall back to the default theme.
func newPalette(t config.Theme, sources []SourceInfo) (palette, error) {
	colour := func(c config.Colour) (string, error) {
		rgb, err := c.RGB()
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("38;2;%d;%d;%d", rgb[0], rgb[1], rgb[2]), nil
	}
	p := palette{grey: greySGR}
	for _, f := range []struct {
		c   config.Colour
		dst *string
	}{
		{t.List[0], &p.list.on}, {t.List[1], &p.list.off},
		{t.Details[0], &p.details.on}, {t.Details[1], &p.details.off},
		{t.Header, &p.header}, {t.Label, &p.label}, {t.Title, &p.title},
		{t.Good, &p.good}, {t.Warn, &p.warn}, {t.Bad, &p.bad},
	} {
		var err error
		if *f.dst, err = colour(f.c); err != nil {
			return palette{}, err
		}
	}
	accent, err := t.Accent.RGB()
	if err != nil {
		return palette{}, err
	}
	p.accent = fmt.Sprintf("38;2;%d;%d;%d", accent[0], accent[1], accent[2])
	p.selected = fmt.Sprintf("38;2;0;0;0;48;2;%d;%d;%d", accent[0], accent[1], accent[2])
	p.title = "1;" + p.title
	p.sources = make(map[string]string, len(t.Sources)+len(sources))
	for name, c := range t.Sources {
		code, err := colour(c)
		if err != nil {
			return palette{}, err
		}
		p.sources[name] = code
	}
	for _, src := range sources {
		if src.Colour == "" {
			continue
		}
		if code, err := colour(src.Colour); err == nil {
			p.sources[src.Name] = code
		}
	}
	return p, nil
}

// style applies a palette, or nothing under NO_COLOR.
type style struct {
	noColor bool
	p       palette
}

func (s style) sgr(code, text string) string {
	if s.noColor || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s style) accent(t string) string   { return s.sgr("1;"+s.p.accent, t) }
func (s style) dim(t string) string      { return s.sgr(s.p.grey, t) }
func (s style) good(t string) string     { return s.sgr(s.p.good, t) }
func (s style) warn(t string) string     { return s.sgr(s.p.warn, t) }
func (s style) bad(t string) string      { return s.sgr(s.p.bad, t) }
func (s style) selected(t string) string { return s.sgr(s.p.selected, t) }

// source colours text by the source it names, in the palette's colour for it.
func (s style) source(name, t string) string {
	if code, ok := s.p.sources[name]; ok {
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

var displayNames = map[string]string{"audiobookbay": "AudioBookBay", "abooklink": "abook.link", "easynews": "EasyNews", "althub": "altHUB", "nzbgeek": "NZBgeek", "dognzb": "DOGnzb", "qbittorrent": "qBittorrent", "sabnzbd": "SABnzbd"}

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

// progressBar draws a width-cell bar filled to fraction in the accent colour,
// plain when the terminal has no colour or the row is selected.
func (s style) progressBar(fraction float64, width int, plain bool) string {
	if math.IsNaN(fraction) {
		fraction = 0
	}
	filled := int(math.Round(min(max(fraction, 0), 1) * float64(width)))
	bar := strings.Repeat("■", filled)
	if !s.noColor && !plain && bar != "" {
		bar = "\x1b[" + s.p.accent + "m" + bar + "\x1b[0m"
	}
	return "[" + bar + strings.Repeat("·", width-filled) + "]"
}
