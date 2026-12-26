package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/cover"
)

var transmit = cover.Transmit

// wideLayout shows the list and preview side by side.
func (m App) wideLayout() bool { return m.width >= 100 }

// listWidth is the list panel's share of a wide Results screen.
func (m App) listWidth() int { return m.width * 9 / 20 }

// previewWidth is the text width inside the details panel: its border and
// padding take two cells each side, and a wide layout a gap after the list.
func (m App) previewWidth() int {
	width := m.width
	if m.wideLayout() {
		width -= m.listWidth() + 1
	}
	return max(width-4, 1)
}

// coverBox is the cover's cell size in the preview, or zero without Kitty.
func (m App) coverBox() (int, int) {
	if !m.svc.Kitty {
		return 0, 0
	}
	cols := min(max(m.previewWidth()/3, 10), 28)
	return cols, (cols + 1) / 2
}

var categoryNames = map[catalog.Category]string{
	catalog.History: "History", catalog.Lecture: "Lecture", catalog.SciFi: "SciFi",
	catalog.PostApocalyptic: "Post-apocalyptic", catalog.Political: "Political", catalog.Science: "Science",
	catalog.Philosophy: "Philosophy", catalog.GeneralFiction: "General Fiction", catalog.ActionAdventure: "Action & Adventure",
}

// detailLines renders the selected entry: cover and metadata, then the
// description, scrolled by the detail offset.
func (m *App) detailLines(width, height int) []string {
	st := m.style()
	e, ok := m.results.current()
	switch {
	case !ok && m.results.loading:
		return []string{st.dim("Loading…")}
	case !ok:
		return []string{st.dim("Nothing selected")}
	}
	cols, rows := m.coverBox()
	beside := cols > 0 && e.CoverURL != "" && width > cols+20
	textWidth := width
	if beside {
		textWidth = width - cols - 2
	}
	var meta []string
	for _, line := range wrapLines(e.Title, textWidth, 3) {
		meta = append(meta, st.sgr(st.p.title, line))
	}
	add := func(label, value string) {
		if value != "" {
			meta = append(meta, st.sgr(st.p.label, label+" ")+value)
		}
	}
	add("Author", e.Author)
	add("Narrator", e.Narrator)
	add("Source", st.source(e.Source, m.displayName(e.Source))+" "+st.dim(e.SourceID))
	add("Format", e.Format)
	if e.SizeBytes > 0 {
		add("Size", bytesText(e.SizeBytes))
	}
	if e.PublishedAt != nil {
		add("Posted", e.PublishedAt.Format(time.DateOnly))
	}
	var categories []string
	for _, c := range e.Categories {
		categories = append(categories, categoryNames[c])
	}
	add("Category", strings.Join(categories, ", "))
	switch {
	case m.results.submitting[e.Key()]:
		add("Status", st.warn("sending…"))
	case e.DownloadedAt != nil:
		add("Status", st.good("downloaded "+e.DownloadedAt.Local().Format(time.DateOnly)))
	case e.IsNew():
		add("Status", st.accent("new"))
	}
	meta = append(meta, m.grabSteps(e.Key(), textWidth)...)

	var top []string
	if beside {
		art := strings.Split(strings.Repeat(strings.Repeat(" ", cols)+"\n", rows-1)+strings.Repeat(" ", cols), "\n")
		if m.coverReady() {
			art = strings.Split(cover.Placeholder(CoverID, cols, rows), "\n")
		}
		for i := range max(len(art), len(meta)) {
			left, right := strings.Repeat(" ", cols), ""
			if i < len(art) {
				left = art[i]
			}
			if i < len(meta) {
				right = fit(meta[i], width-cols-2)
			}
			top = append(top, left+"  "+right)
		}
	} else {
		for _, line := range meta {
			top = append(top, fit(line, width))
		}
		if e.CoverURL != "" {
			top = append(top, fit(st.dim("Cover ")+e.CoverURL, width), st.dim("c opens the cover, o the source page"))
		}
	}

	var body []string
	switch {
	case m.results.opening == e.Key():
		body = []string{st.dim("Loading details…")}
	case e.DetailsFetchedAt == nil:
		body = []string{st.dim("Press enter for the description")}
	case e.Description == "":
		body = []string{st.dim("No description")}
	default:
		body = wrap(e.Description, width)
	}
	space := max(height-len(top)-1, 1)
	m.results.scroll = min(m.results.scroll, max(len(body)-space, 0))
	body = body[m.results.scroll:min(len(body), m.results.scroll+space)]
	if len(body) > 0 && m.results.scroll > 0 {
		body[0] = st.dim(fmt.Sprintf("↑ %d more", m.results.scroll))
	}
	return append(append(top, ""), body...)
}
