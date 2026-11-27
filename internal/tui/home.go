package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/ansi"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	terminal "github.com/charmbracelet/x/ansi"
)

// homeCategories is Home's checkbox grid, three to a row.
var homeCategories = [...]catalog.Category{
	catalog.SciFi, catalog.History, catalog.Lecture, catalog.Political, catalog.Science, catalog.PostApocalyptic,
	catalog.Philosophy, catalog.GeneralFiction, catalog.ActionAdventure,
}

// Home's focus order: the search box, each category, then the two buttons.
const (
	focusSearch       = 0
	focusSearchButton = len(homeCategories) + 1
	focusBrowseButton = len(homeCategories) + 2
	homeFocusCount    = len(homeCategories) + 3
)

// homeColumns is how many categories share a row: three, or two when three
// would cut their names short.
func homeColumns(width int) int {
	if width < 3*24+2 {
		return 2
	}
	return 3
}

// homeRows lays the focus targets out as drawn, for the arrow keys.
func homeRows(columns int) [][]int {
	rows := [][]int{{focusSearch}}
	for i := 0; i < len(homeCategories); i += columns {
		var row []int
		for j := i; j < min(i+columns, len(homeCategories)); j++ {
			row = append(row, j+1)
		}
		rows = append(rows, row)
	}
	return append(rows, []int{focusSearchButton, focusBrowseButton})
}

type homeModel struct {
	newCounts map[catalog.Category]int
	sources   map[string]catalog.SourceStatus
	focus     int
	// ticked follows homeCategories and lasts for the session.
	ticked [len(homeCategories)]bool
}

type homeMsg struct {
	newCounts map[catalog.Category]int
	sources   map[string]catalog.SourceStatus
}

func homeCmd(ctx context.Context, svc Catalog) tea.Cmd {
	if svc == nil {
		return nil
	}
	return func() tea.Msg {
		out := homeMsg{newCounts: map[catalog.Category]int{}}
		for _, category := range catalog.Categories {
			entries, err := svc.Listed(ctx, category)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if e.IsNew() {
					out.newCounts[category]++
				}
			}
		}
		out.sources, _ = svc.Statuses(ctx)
		return out
	}
}

func (h homeModel) tickedCategories() []catalog.Category {
	var out []catalog.Category
	for i, ticked := range h.ticked {
		if ticked {
			out = append(out, homeCategories[i])
		}
	}
	return out
}

// homeMove follows an arrow key through rows, keeping the column where the
// next row has one.
func homeMove(rows [][]int, focus int, key string) int {
	row, col := 0, 0
	for r, targets := range rows {
		if c := slices.Index(targets, focus); c >= 0 {
			row, col = r, c
		}
	}
	switch key {
	case "up":
		row--
	case "down":
		row++
	case "left":
		col--
	case "right":
		col++
	}
	row = min(max(row, 0), len(rows)-1)
	col = min(max(col, 0), len(rows[row])-1)
	return rows[row][col]
}

func (m App) updateHome(msg tea.KeyPressMsg) (App, tea.Cmd) {
	h := &m.home
	key := msg.String()
	switch key {
	case "tab":
		h.focus = (h.focus + 1) % homeFocusCount
		return m, nil
	case "shift+tab":
		h.focus = (h.focus + homeFocusCount - 1) % homeFocusCount
		return m, nil
	case "up", "down", "left", "right":
		h.focus = homeMove(homeRows(homeColumns(m.width)), h.focus, key)
		return m, nil
	case "enter":
		return m.homeEnter()
	}
	if h.focus == focusSearch {
		switch key {
		case "esc":
			m.input = ""
		case "backspace":
			if r := []rune(m.input); len(r) > 0 {
				m.input = string(r[:len(r)-1])
			}
		default:
			m.addInput(msg.Text)
		}
		return m, nil
	}
	switch key {
	case "space":
		if h.focus > focusSearch && h.focus < focusSearchButton {
			h.ticked[h.focus-1] = !h.ticked[h.focus-1]
		}
	default:
		switch m.keys.action(key) {
		case "search":
			h.focus = focusSearch
		case "quit":
			return m.askQuit()
		}
	}
	return m, nil
}

// homeEnter searches from the search box or Search button, and browses the
// ticked categories from anywhere else, including an empty search box.
func (m App) homeEnter() (App, tea.Cmd) {
	text := strings.TrimSpace(m.input)
	if m.home.focus == focusSearchButton || (m.home.focus == focusSearch && text != "") {
		if text == "" {
			return m.notify("Type what to search for first")
		}
		return m.discover(text, nil)
	}
	categories := m.home.tickedCategories()
	if len(categories) == 0 {
		return m.notify("Tick a category with space to browse it")
	}
	return m.discover("", categories)
}

// searchBox is the search input boxed width cells wide, shared by Home and
// Results. A focused box shows the cursor and keeps the end of long input.
func (m App) searchBox(width int, focused bool) []string {
	st := m.style()
	query := m.input
	inner := width - 4
	if focused {
		query += "█"
	}
	if cells(query) > inner {
		query = "…" + terminal.TruncateLeft(query, cells(query)-inner+1, "")
	}
	if m.input == "" {
		query += st.dim("Search your sources")
	}
	return st.box("", []string{" " + query}, width, focused, st.p.list)
}

// homeLines centres the landing page: header, search box, the category grid,
// the buttons and source health.
func (m App) homeLines(width, height int) []string {
	st := m.style()
	h := m.home
	columns := homeColumns(width)
	cellWidth := min(28, max((width-2)/columns, 8))
	boxWidth := columns * cellWidth

	block := m.searchBox(boxWidth, h.focus == focusSearch)

	focusMark := func(focused bool) string {
		if focused {
			return st.accent("▸ ")
		}
		return "  "
	}
	block = append(block, "")
	for _, row := range homeRows(columns)[1 : len(homeRows(columns))-1] {
		line := ""
		for _, target := range row {
			i := target - 1
			category := homeCategories[i]
			mark := "[ ]"
			if h.ticked[i] {
				mark = st.accent("[✓]")
			}
			label := categoryNames[category]
			if h.focus == i+1 {
				label = st.selected(label)
			}
			count := ""
			if n := h.newCounts[category]; n > 0 {
				count = " " + st.accent(fmt.Sprint(n))
			}
			line += fit(focusMark(h.focus == i+1)+mark+" "+label+count, cellWidth)
		}
		block = append(block, line)
	}
	button := func(label string, focused bool) string {
		label = "[ " + label + " ]"
		if focused {
			label = st.selected(label)
		}
		return focusMark(focused) + label
	}
	block = append(block, "", center(button("Search", h.focus == focusSearchButton)+"    "+button("Browse", h.focus == focusBrowseButton), boxWidth))

	var health []string
	for _, name := range slices.Sorted(maps.Keys(h.sources)) {
		state := st.good("ok")
		if err := h.sources[name].Error; err != "" {
			state = st.bad(err)
		}
		health = append(health, m.displayName(name)+" "+state)
	}
	if len(health) > 0 {
		block = append(block, "", center(strings.Join(health, st.dim(" · ")), boxWidth))
	}

	indent := strings.Repeat(" ", max((width-boxWidth)/2, 0))
	for i := range block {
		block[i] = indent + block[i]
	}
	header := splitLines(ansi.Header(width, m.noColor))
	if len(header)+1+len(block) > height {
		header = []string{center(ansi.Wordmark, width)}
	}
	lines := append(append(header, ""), block...)
	top := make([]string, max((height-len(lines))/2, 0))
	return append(top, lines...)
}
