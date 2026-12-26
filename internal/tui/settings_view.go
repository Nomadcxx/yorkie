package tui

import (
	"fmt"
	"strings"
)

// abookAPIKeyNote sits under the abook.link API key row whenever a URL is set
// without a key, including configs upgraded from the old forum login.
const abookAPIKeyNote = `abook.link needs a "Look up and unlock" key from your forum Security page.`

// The column split of the settings screen.
const (
	settingsWide      = 100 // panels side by side from here
	settingsListWidth = 22  // the section list
	settingsStatusMax = 20  // test status column
)

// settingsRow is one line of the form: a field, an indexer in the list, or
// the empty-section placeholder.
type settingsRow struct {
	label  string
	f      *settingsField
	ix     int // indexer index, -1 for plain fields
	list   bool
	empty  bool
	target string
}

// rows builds the form for the current section.
func (s settingsModel) rows() []settingsRow {
	if s.section != secIndexers {
		out := make([]settingsRow, 0, len(settingsSections[s.section].fields))
		for i := range settingsSections[s.section].fields {
			f := &settingsSections[s.section].fields[i]
			out = append(out, settingsRow{label: f.label, f: f, ix: -1, target: f.target})
		}
		return out
	}
	var out []settingsRow
	for i, ix := range s.draft.Indexers {
		target := indexerTarget + ix.Name
		parts := []string{ixLabel(ix)}
		if ix.Name != ix.Label {
			parts = append(parts, ix.Name)
		}
		if ix.URL != "" {
			parts = append(parts, ix.URL)
		}
		out = append(out, settingsRow{label: strings.Join(parts, " · "), ix: i, list: true, target: target})
		if s.open != i {
			continue
		}
		for j := range indexerFields {
			f := &indexerFields[j]
			out = append(out, settingsRow{label: "  " + f.label, f: f, ix: i, target: target})
		}
	}
	if len(out) == 0 {
		out = append(out, settingsRow{label: "no indexers · a adds one", ix: -1, empty: true})
	}
	return out
}

// view renders the screen in at most height lines of at most width cells.
func (s settingsModel) view(width, height int, st style) []string {
	if width < 12 {
		width = 12
	}
	if height < 3 {
		height = 3
	}
	// Prompts and errors sit under the panels, wrapped, and the panels give
	// up a line for each.
	notes := s.noteLines(width, st)
	for len(notes) > 0 && height-len(notes) < 3 {
		notes = notes[:len(notes)-1]
	}
	pane := height - len(notes)
	// The Theme section previews the draft colours if there is room for
	// the boxes and a usable form above them.
	var preview []string
	if s.section == secTheme && !s.listFocus {
		preview = s.themePreview(width, st)
		if pane-len(preview) < 10 {
			preview = nil
		}
	}
	pane -= len(preview)
	// The import dialog replaces the section form under its own title.
	name := settingsSections[s.section].name
	if s.imp != nil {
		name = "Import"
	}
	var out []string
	if width >= settingsWide {
		lw := settingsListWidth
		rw := width - lw - 1
		left := st.panel("Settings", s.listLines(lw-2, st), lw, pane, s.listFocus, st.p.list)
		right := st.panel(name, s.formPane(rw-2, pane-2, st), rw, pane, !s.listFocus, st.p.details)
		for i := range left {
			out = append(out, left[i]+" "+right[i])
		}
	} else if s.listFocus {
		out = st.panel("Settings", s.listLines(width-2, st), width, pane, true, st.p.list)
	} else {
		out = st.panel(name, s.formPane(width-2, pane-2, st), width, pane, true, st.p.details)
	}
	out = append(out, preview...)
	return append(out, notes...)
}

// noteLines wraps the confirmation prompt, or the last error, onto at most
// three styled lines so nothing important hides behind a clip.
func (s settingsModel) noteLines(width int, st style) []string {
	var text string
	paint := st.warn
	switch {
	case s.imp != nil && len(s.imp.replace) > 0:
		// A pending replace answer leads, like the other prompts.
		text = s.replacePrompt()
	case s.confirming == confirmSave:
		text = s.confirmText
	case s.confirming == confirmDelete:
		text = "Remove " + s.confirmText + "? y/n"
	default:
		switch {
		case s.err != "":
			text, paint = s.err, st.bad
		case s.welcome != "" && s.capture == nil:
			// The first-run note rests under the panels.
			text, paint = s.welcome, st.dim
		default:
			return nil
		}
	}
	var out []string
	for _, line := range wrapLines(text, width, 3) {
		out = append(out, fit(paint(line), width))
	}
	return out
}

// themePreview draws the two panel hues as the draft's theme would render
// them: sample list rows in the list box and a title and label line in the
// details box. It returns nil when the terminal is too narrow for two
// readable boxes, and falls back to the palette in use when a draft colour
// does not parse.
func (s settingsModel) themePreview(width int, st style) []string {
	const previewMin = 56 // two boxes of at least (4+8) cells plus labels
	if width < previewMin {
		return nil
	}
	p, err := newPalette(s.draft.Theme, nil)
	if err != nil {
		p = st.p
	}
	pst := style{noColor: st.noColor, p: p}
	lw := width / 2
	rw := width - lw - 1
	list := pst.box("List", []string{
		" Dune — Frank Herbert",
		pst.dim(" Hyperion — Dan Simmons"),
	}, lw, false, p.list)
	details := pst.box("Details", []string{
		pst.sgr(p.title, " Dune — Frank Herbert"),
		pst.sgr(p.label, " abook.link · AudiobookBay · unabridged"),
	}, rw, false, p.details)
	var out []string
	for i := range list {
		out = append(out, fit(list[i]+" "+details[i], width))
	}
	return out
}

// listLines renders the section names.
func (s settingsModel) listLines(width int, st style) []string {
	var out []string
	for i, sec := range settingsSections {
		name := sec.name
		if i == secIndexers && len(s.draft.Indexers) > 0 {
			name += fmt.Sprintf(" %d", len(s.draft.Indexers))
		}
		if i == s.section {
			out = append(out, st.accent("▸ ")+name)
		} else {
			out = append(out, "  "+name)
		}
	}
	return out
}

// formLines renders the section's rows from the current scroll offset.
func (s settingsModel) formLines(width, avail int, st style) []string {
	if avail < 1 {
		avail = 1
	}
	rows := s.rows()
	if len(rows) > 0 && s.field >= len(rows) {
		s.field = len(rows) - 1
	}
	labelW := 0
	for _, r := range rows {
		if r.f != nil {
			labelW = max(labelW, cells(r.label))
		}
	}
	labelW = min(labelW, max(width-12, 4))

	var lines []string
	cursorLine := 0
	for i, r := range rows {
		if i == s.field && !s.listFocus {
			cursorLine = len(lines)
		}
		lines = append(lines, s.rowLine(r, i == s.field && !s.listFocus, labelW, width, st))
		if res, bad := s.failedResult(r.target); bad {
			lines = append(lines, st.bad(fit("    "+res.text, width)))
		}
		if r.target == "abooklink" && r.f != nil && r.f.label == "API key" &&
			strings.TrimSpace(s.draft.AbookURL) != "" && s.draft.AbookAPIKey == "" {
			for _, line := range wrapLines(abookAPIKeyNote, max(width-2, 8), 3) {
				lines = append(lines, st.dim(fit("  "+line, width)))
			}
		}
		if r.f != nil && r.f.label == "EasyNews password" {
			lines = append(lines, st.dim(fit("  finds older abook.link posts", width)))
		}
	}
	from := 0
	if cursorLine >= avail {
		from = cursorLine - avail + 1
	}
	if from > len(lines) {
		from = len(lines)
	}
	return lines[from:]
}

// rowLine renders one form line: cursor, label, value and test status.
func (s settingsModel) rowLine(r settingsRow, focused bool, labelW, width int, st style) string {
	marker := "  "
	if focused {
		marker = st.accent("▸ ")
	}
	status, statusStyle := s.columnStatus(r.target, st)
	room := width - 2
	pad := min(labelW, max(room-6, 4))
	label := r.label
	// Indexer list and placeholder rows carry no field: their label is the
	// whole line, so they use the value slot with no label column.
	if r.f == nil || r.list || r.empty {
		label = ""
		pad = 0
	}
	valueW := room - pad - 1
	if status != "" {
		statusW := min(cells(status), settingsStatusMax)
		if valueW-statusW-1 < 6 {
			status, statusStyle = "", nil
		} else {
			valueW -= statusW + 1
		}
	}
	if valueW < 4 {
		valueW = 4
	}
	var value string
	switch {
	case r.f != nil:
		value = s.rowValue(r, valueW, st)
	case r.empty:
		value = st.dim(oneLine.Replace(r.label))
	default:
		value = oneLine.Replace(r.label)
	}
	line := marker + fit(label, pad)
	if label != "" {
		line += " "
	}
	line += fit(value, valueW)
	if status != "" {
		line += " " + statusStyle(fit(status, min(cells(status), settingsStatusMax)))
	}
	return fit(line, width)
}

// rowValue renders the field's current state within valueW cells; secrets
// show a length only, and an open editor keeps its cursor on screen.
func (s settingsModel) rowValue(r settingsRow, valueW int, st style) string {
	f := r.f
	v := f.value(s.draft, r.ix)
	if e := s.capture; e != nil && e.f == f && e.ix == r.ix {
		return st.accent("press a key…")
	}
	if e := s.editing; e != nil && e.f == f && e.ix == r.ix {
		if e.deferred {
			v = e.buf
		}
		if f.kind == fieldSecret {
			return st.accent(fmt.Sprintf("%d chars█", len([]rune(v))))
		}
		return st.accent(clipTail(v+"█", valueW))
	}
	if o, ok := s.envLocked(r); ok {
		return st.dim("from $" + o.Var)
	}
	switch f.kind {
	case fieldSecret:
		if v == "" {
			if s.needSecret[r.target+"\x00"+f.label] {
				return st.warn("enter this")
			}
			return st.dim("not set")
		}
		return fmt.Sprintf("set · %d chars", len([]rune(v)))
	case fieldChoice:
		return v
	default:
		if v == "" {
			return st.dim("not set")
		}
		if f.locked != nil && f.locked(s.draft, s.saved, r.ix) {
			return v + st.dim(" · stored")
		}
		return v
	}
}

// clipTail trims from the front so the end, where the cursor sits, stays
// visible, marking the cut with a leading "…".
func clipTail(s string, width int) string {
	if width <= 0 || cells(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	r := []rune(s)
	for len(r) > 0 && cells(string(r)) > width-1 {
		r = r[1:]
	}
	return "…" + string(r)
}

// columnStatus returns the short test state for a row's service.
func (s settingsModel) columnStatus(target string, st style) (string, func(string) string) {
	if target == "" {
		return "", nil
	}
	if _, busy := s.pending[target]; busy {
		return "testing…", st.warn
	}
	if res, bad := s.failedResult(target); bad {
		return "failed", st.bad
	} else if res.ok {
		return "ok", st.good
	}
	return "untested", st.dim
}

// failedResult reports a fresh failing result, whose text earns its own line.
func (s settingsModel) failedResult(target string) (probeResult, bool) {
	if target == "" {
		return probeResult{}, false
	}
	res, ok := s.results[target]
	if !ok || res.tested == nil {
		return probeResult{}, false
	}
	if serviceSnapshot(res.tested, target) != serviceSnapshot(s.draft, target) {
		return probeResult{}, false
	}
	return res, !res.ok
}
