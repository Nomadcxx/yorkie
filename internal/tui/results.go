package tui

import (
	"context"
	"fmt"
	"image"
	"maps"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	terminal "github.com/charmbracelet/x/ansi"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/cover"
	"github.com/Nomadcxx/yorkie/internal/downloader"
)

// CoverID is the single Kitty image slot; a new cover replaces the old one.
// The program's caller deletes it on exit.
const CoverID = 42

type resultsModel struct {
	title      string
	query      string
	categories []catalog.Category
	request    int
	cancel     context.CancelFunc
	loading    bool
	err        string

	entries  []catalog.Entry
	sources  map[string]catalog.SourceStatus
	cursor   int
	selected string
	offset   int

	// detail focuses the details view; opening holds a pending Open.
	detail  bool
	opening string
	scroll  int

	// confirm is the entry a pending download prompt names.
	confirm *catalog.Entry
	// previous is what became of an earlier send of the confirm entry.
	previous   downloader.Previous
	submitting map[string]bool

	cover     coverState
	coverWant string
	// fetches holds covers in flight (true) or failed this session (false).
	fetches map[string]bool
}

type coverState struct {
	key  string
	img  image.Image
	sent string // key and cell size of the last transmission
}

type discoveryMsg struct {
	request   int
	discovery catalog.Discovery
	done      bool
	err       error
	next      <-chan discoveryMsg
}

type openedMsg struct {
	key   string
	entry catalog.Entry
	err   error
}

type coverDueMsg struct{ key string }

type coverMsg struct {
	key string
	img image.Image
	err error
}

func (r resultsModel) current() (catalog.Entry, bool) {
	if r.cursor < 0 || r.cursor >= len(r.entries) {
		return catalog.Entry{}, false
	}
	return r.entries[r.cursor], true
}

// setEntries replaces the rows and keeps the selected identity when present.
// A streamed snapshot may lack the selection because another source answered
// first; the identity is then kept until the final snapshot.
func (r *resultsModel) setEntries(entries []catalog.Entry, final bool) {
	slices.SortStableFunc(entries, func(a, b catalog.Entry) int {
		switch {
		case a.PublishedAt == nil && b.PublishedAt == nil:
			return 0
		case a.PublishedAt == nil:
			return 1
		case b.PublishedAt == nil:
			return -1
		}
		return b.PublishedAt.Compare(*a.PublishedAt)
	})
	r.entries = entries
	i := slices.IndexFunc(entries, func(e catalog.Entry) bool { return e.Key() == r.selected })
	found := i >= 0
	if found {
		r.cursor = i
	}
	r.cursor = min(max(r.cursor, 0), max(len(entries)-1, 0))
	if found || final || r.selected == "" {
		r.selected = ""
		if e, ok := r.current(); ok {
			r.selected = e.Key()
		}
	}
}

func (r *resultsModel) move(delta int) {
	if len(r.entries) == 0 {
		return
	}
	r.cursor = min(max(r.cursor+delta, 0), len(r.entries)-1)
	r.selected = r.entries[r.cursor].Key()
	r.scroll = 0
}

func (r *resultsModel) replace(updated catalog.Entry) {
	for i := range r.entries {
		if r.entries[i].Identity == updated.Identity {
			r.entries[i] = updated
		}
	}
}

func discoverCmd(ctx context.Context, svc Catalog, request int, text string, categories []catalog.Category) tea.Cmd {
	ch := make(chan discoveryMsg, 4)
	send := func(msg discoveryMsg) {
		select {
		case ch <- msg:
		case <-ctx.Done():
		}
	}
	go func() {
		defer close(ch)
		final, err := svc.Discover(ctx, text, categories, func(d catalog.Discovery) {
			send(discoveryMsg{request: request, discovery: d})
		})
		send(discoveryMsg{request: request, discovery: final, done: true, err: err})
	}()
	return waitDiscovery(ch)
}

func waitDiscovery(ch <-chan discoveryMsg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		msg.next = ch
		return msg
	}
}

func openCmd(ctx context.Context, svc Catalog, e catalog.Entry) tea.Cmd {
	return func() tea.Msg {
		detail, err := svc.Open(ctx, e.Identity)
		return openedMsg{key: e.Key(), entry: detail, err: err}
	}
}

// scheduleCover waits briefly so scrolling through a list does not fetch
// every cover it passes.
func (m App) scheduleCover() (App, tea.Cmd) {
	e, ok := m.results.current()
	if !m.svc.Kitty || m.svc.Covers == nil || !ok || e.CoverURL == "" || m.results.cover.key == e.Key() {
		cmd := m.transmitCover()
		return m, cmd
	}
	m.results.coverWant = e.Key()
	key := e.Key()
	return m, tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return coverDueMsg{key} })
}

func (m *App) fetchCover(key string) tea.Cmd {
	r := &m.results
	e, ok := r.current()
	if _, busy := r.fetches[key]; busy || !ok || e.Key() != key || r.coverWant != key {
		return nil
	}
	if r.fetches == nil {
		r.fetches = map[string]bool{}
	}
	r.fetches[key] = true
	ctx, covers, url := m.ctx, m.svc.Covers, e.CoverURL
	return func() tea.Msg {
		img, err := covers.Get(ctx, url)
		if err == nil {
			img = cover.Shrink(img)
		}
		return coverMsg{key: key, img: img, err: err}
	}
}

// transmitCover sends the current cover when its cell box changed.
func (m *App) transmitCover() tea.Cmd {
	e, ok := m.results.current()
	cols, rows := m.coverBox()
	c := &m.results.cover
	if !ok || c.img == nil || c.key != e.Key() || cols == 0 {
		return nil
	}
	sent := fmt.Sprintf("%s %dx%d", c.key, cols, rows)
	if c.sent == sent {
		return nil
	}
	raw, err := transmit(c.img, CoverID, cols, rows)
	if err != nil {
		return nil
	}
	c.sent = sent
	return tea.Raw(raw)
}

func (m App) coverReady() bool {
	e, ok := m.results.current()
	cols, rows := m.coverBox()
	return ok && m.results.cover.sent == fmt.Sprintf("%s %dx%d", e.Key(), cols, rows)
}

type openedURLMsg struct{ err error }

func (m App) updateResults(msg tea.KeyPressMsg) (App, tea.Cmd) {
	r := &m.results
	key := msg.String()
	action := m.keys.action(key)
	if e, ok := r.current(); ok && (key == "enter" || action == "download" || action == "open_source" || action == "open_cover") {
		// Acting on the cursor row makes it the selection, so a later
		// snapshot cannot move the cursor away from what the user acted on.
		r.selected = e.Key()
	}
	if r.detail {
		switch key {
		case "esc", "backspace":
			r.detail = false
			return m, nil
		case "up", "k":
			r.scroll = max(r.scroll-1, 0)
			return m, nil
		case "down", "j":
			r.scroll++
			return m, nil
		case "pgup":
			r.scroll = max(r.scroll-10, 0)
			return m, nil
		case "pgdown", "space":
			r.scroll += 10
			return m, nil
		}
	}
	switch key {
	case "esc":
		m.screen = screenHome
		return m, nil
	case "up", "k":
		r.move(-1)
	case "down", "j":
		r.move(1)
	case "pgup":
		r.move(-10)
	case "pgdown":
		r.move(10)
	case "home", "g":
		r.move(-len(r.entries))
	case "end", "G":
		r.move(len(r.entries))
	case "enter":
		e, ok := r.current()
		if !ok {
			return m, nil
		}
		r.detail, r.scroll = true, 0
		if e.DetailsFetchedAt == nil && r.opening != e.Key() && m.svc.Catalog != nil {
			r.opening = e.Key()
			return m, openCmd(m.ctx, m.svc.Catalog, e)
		}
		return m, nil
	default:
		switch action {
		case "download":
			return m.askDownload()
		case "refresh":
			return m.discover(r.query, r.categories)
		case "open_source", "open_cover":
			e, ok := r.current()
			target := e.SourceURL
			if action == "open_cover" {
				target = e.CoverURL
			}
			if !ok || target == "" || m.svc.Open == nil {
				return m.notify("Nothing to open")
			}
			open := m.svc.Open
			return m, func() tea.Msg { return openedURLMsg{err: open(target)} }
		default:
			return m, nil
		}
	}
	return m.scheduleCover()
}

func marker(e catalog.Entry, st style) string {
	switch {
	case e.DownloadedAt != nil:
		return st.good("✓")
	case e.IsNew():
		return st.accent("•")
	default:
		return " "
	}
}

// listColumns are the list's fixed columns after the title: the source and
// size, with the format and date when shown.
type listColumns struct{ format, date bool }

// rest is the columns after the source.
func (c listColumns) rest(format, size, date string) string {
	row := ""
	if c.format {
		row += " " + fit(format, 6)
	}
	row += " " + fit(size, 8)
	if c.date {
		row += " " + fit(date, 10)
	}
	return row
}

func (c listColumns) facts(e catalog.Entry) string {
	size, date := "", ""
	if e.SizeBytes > 0 {
		size = bytesText(e.SizeBytes)
	}
	if e.PublishedAt != nil {
		date = e.PublishedAt.Format("2006-01-02")
	}
	return c.rest(e.Format, size, date)
}

// sourceLabel is the source's short tag in the list column. A configured
// source uses its own tag, or the first cells of its label.
func (m App) sourceLabel(name string) string {
	for _, src := range m.svc.Sources {
		if src.Name != name {
			continue
		}
		switch {
		case src.Short != "":
			return src.Short
		case src.Label != "":
			return terminal.Truncate(src.Label, 6, "")
		}
		return name
	}
	switch name {
	case "audiobookbay":
		return "ABB"
	case "abooklink":
		return "abook"
	case "nzbgeek":
		return "geek"
	case "dognzb":
		return "dog"
	case "althub":
		return "altHUB"
	}
	return name
}

// heading titles the list panel.
func (r resultsModel) heading() string {
	switch {
	case r.loading:
		return r.title + " · searching…"
	case r.err != "":
		return r.title
	}
	return fmt.Sprintf("%s · %d entries", r.title, len(r.entries))
}

// listLines renders the list panel's inside, width cells wide with a cell of
// padding each side: the column header, source warnings and the rows, with
// the selection kept in view.
func (m *App) listLines(width, height int) []string {
	r := &m.results
	st := m.style()
	content := max(width-2, 1)
	// The wide preview shows the format, so the list leaves it out there.
	columns := listColumns{format: !m.wideLayout(), date: width >= 88}
	// Each row: cursor, marker, title, then the six-cell source and the rest.
	titleWidth := func(rest string) int { return content - 11 - cells(rest) }
	rest := columns.rest("Format", "Size", "Date")
	lines := []string{
		" " + st.sgr(st.p.header, "    "+fit("Title", titleWidth(rest))+" "+fit("Source", 6)+rest),
		" " + st.sgr(st.p.list.off, strings.Repeat("─", content)),
	}
	if r.err != "" {
		lines = append(lines, " "+st.bad(r.err))
	}
	for _, name := range slices.Sorted(maps.Keys(r.sources)) {
		if status := r.sources[name]; status.Error != "" {
			lines = append(lines, " "+st.warn(fmt.Sprintf("%s unavailable: %s", m.displayName(name), status.Error)))
		}
	}
	rows := max(height-len(lines), 1)
	if r.cursor < r.offset {
		r.offset = r.cursor
	}
	if r.cursor >= r.offset+rows {
		r.offset = r.cursor - rows + 1
	}
	r.offset = min(r.offset, max(len(r.entries)-rows, 0))
	if len(r.entries) == 0 && !r.loading {
		lines = append(lines, " "+st.dim("No entries"))
	}
	for i := r.offset; i < min(len(r.entries), r.offset+rows); i++ {
		e := r.entries[i]
		prefix := "  "
		if i == r.cursor {
			prefix = "› "
		}
		rest := columns.facts(e)
		title, source := fit(e.Title, titleWidth(rest)), fit(m.sourceLabel(e.Source), 6)
		row := " " + prefix + marker(e, st) + " " + title + " " + st.source(e.Source, source) + st.dim(rest)
		if i == r.cursor && !m.noColor {
			row = st.selected(" " + prefix + marker(e, style{noColor: true, p: st.p}) + " " + title + " " + source + rest + " ")
		}
		lines = append(lines, row)
	}
	return lines
}

// detailTitle names the details panel after the entry's source.
func (m App) detailTitle() string {
	if e, ok := m.results.current(); ok {
		return m.displayName(e.Source)
	}
	return "Details"
}
