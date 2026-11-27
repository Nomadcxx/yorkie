package tui

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/Nomadcxx/yorkie/internal/config"
)

// settingsModel edits the configuration: a draft against the saved file, a
// per-service test result, and the two-pane form. Task 12 wires it into the
// App; nothing here touches the disk.
type settingsModel struct {
	draft   *config.Config // what the user is editing
	saved   *config.Config // what Save last wrote, or the file at startup
	section int
	field   int
	// listFocus puts the keys on the section pane; the form pane is false.
	listFocus bool
	// open indexes the indexer whose fields are visible, -1 for none.
	open int

	editing *settingsEdit

	results map[string]probeResult // by service target
	pending map[string]int         // target -> in-flight request id
	nextID  int

	err         string
	confirming  int // confirmNone, confirmSave or confirmDelete
	confirmText string
	deleteIdx   int
}

// probeResult is one service test. tested is the draft the probe ran with;
// the result reads stale once those fields change.
type probeResult struct {
	ok     bool
	text   string // "ok" or a failure class
	tested *config.Config
}

// confirmations the screen can be waiting on.
const (
	confirmNone = iota
	confirmSave
	confirmDelete
)

// settingsEdit is an open field editor. before is the draft value to return
// to on cancel; buf only holds text for deferred fields.
type settingsEdit struct {
	f        *settingsField
	ix       int
	deferred bool
	buf      string
	before   string
}

// probeDoneMsg reports a finished service test; id drops superseded results.
type probeDoneMsg struct {
	target string
	id     int
	err    error
	tested *config.Config
}

// settingsSavedMsg reports the outcome of svc.Save, called with a deep copy.
type settingsSavedMsg struct {
	cfg *config.Config
	err error
}

// The column split of the settings screen.
const (
	settingsWide      = 100 // panels side by side from here
	settingsListWidth = 22  // the section list
	settingsStatusMax = 20  // test status column
)

// newSettings starts editing a copy of cfg.
func newSettings(cfg *config.Config) settingsModel {
	if cfg == nil {
		cfg = config.Default()
	}
	return settingsModel{
		draft:   copySettings(cfg),
		saved:   copySettings(cfg),
		open:    -1,
		results: map[string]probeResult{},
		pending: map[string]int{},
	}
}

// dirty reports whether the draft differs from the last saved file.
func (s settingsModel) dirty() bool {
	return !reflect.DeepEqual(s.draft, s.saved)
}

// update drives the model; svc supplies the probe and save seams.
func (s settingsModel) update(msg tea.Msg, svc Services) (settingsModel, tea.Cmd) {
	switch msg := msg.(type) {
	case probeDoneMsg:
		if s.pending[msg.target] != msg.id {
			return s, nil
		}
		delete(s.pending, msg.target)
		res := probeResult{ok: msg.err == nil, tested: msg.tested}
		if msg.err != nil {
			res.text = probeFailureText(msg.err)
		} else {
			res.text = "ok"
		}
		s.results[msg.target] = res
		return s, nil
	case settingsSavedMsg:
		s.confirming = confirmNone
		if msg.err != nil {
			s.err = oneLine.Replace(msg.err.Error())
			return s, nil
		}
		s.saved = msg.cfg
		s.draft = copySettings(msg.cfg)
		s.editing = nil
		s.err = ""
		return s, nil
	case tea.KeyPressMsg:
		return s.key(msg, svc)
	}
	return s, nil
}

// key routes a press, giving prompts and the open editor precedence.
func (s settingsModel) key(msg tea.KeyPressMsg, svc Services) (settingsModel, tea.Cmd) {
	key := msg.String()
	if s.confirming != confirmNone {
		switch key {
		case "y":
			if s.confirming == confirmSave {
				s.confirming = confirmNone
				return s, s.doSave(svc)
			}
			s.confirming = confirmNone
			s.removeIndexer()
		case "n", "esc":
			s.confirming = confirmNone
		}
		return s, nil
	}
	if s.editing != nil {
		return s.editKey(msg, key)
	}
	return s.navKey(msg, key, svc)
}

// editKey handles presses while a field editor is open.
func (s settingsModel) editKey(msg tea.KeyPressMsg, key string) (settingsModel, tea.Cmd) {
	e := s.editing
	current := func() string {
		if e.deferred {
			return e.buf
		}
		return e.f.value(s.draft, e.ix)
	}
	write := func(v string) {
		if e.deferred {
			e.buf = v
			return
		}
		_ = e.f.store(s.draft, e.ix, v)
	}
	switch key {
	case "enter":
		if e.f.check != nil {
			if err := e.f.check(current()); err != nil {
				s.err = err.Error()
				return s, nil
			}
		}
		if e.deferred {
			_ = e.f.store(s.draft, e.ix, e.buf)
		}
		s.editing = nil
		s.err = ""
	case "esc":
		if !e.deferred {
			_ = e.f.store(s.draft, e.ix, e.before)
		}
		s.editing = nil
		s.err = ""
	case "backspace":
		v := []rune(current())
		if len(v) > 0 {
			write(string(v[:len(v)-1]))
		}
	case "ctrl+u":
		write("")
	default:
		if ch := printable(msg, key); ch != "" && cells(current())+cells(ch) <= 120 {
			write(current() + ch)
		}
	}
	return s, nil
}

// printable returns the text of a typing press, empty for navigation and
// chords.
func printable(msg tea.KeyPressMsg, key string) string {
	switch key {
	case "up", "down", "left", "right", "enter", "esc", "tab", "backspace", "delete":
		return ""
	}
	if strings.HasPrefix(key, "ctrl+") {
		return ""
	}
	return msg.Text
}

// navKey moves the cursor, opens editors and runs the section commands.
func (s settingsModel) navKey(msg tea.KeyPressMsg, key string, svc Services) (settingsModel, tea.Cmd) {
	rows := s.rows()
	if len(rows) > 0 && s.field >= len(rows) {
		s.field = len(rows) - 1
	}
	var cur settingsRow
	if len(rows) > 0 {
		cur = rows[s.field]
	}
	if s.listFocus {
		switch key {
		case "up":
			s.section = max(s.section-1, 0)
			s.field = 0
		case "down":
			s.section = min(s.section+1, len(settingsSections)-1)
			s.field = 0
		case "enter", "space", "tab":
			s.listFocus = false
		case "ctrl+s":
			return s.save(svc)
		}
		return s, nil
	}
	switch key {
	case "up":
		s.field = max(s.field-1, 0)
	case "down":
		s.field = min(s.field+1, len(rows)-1)
	case "tab":
		s.listFocus = true
	case "left", "right":
		if cur.f != nil && cur.f.kind == fieldChoice {
			s.cycleChoice(cur, key == "right")
		}
	case "space", "enter":
		switch {
		case cur.f != nil && cur.f.kind == fieldChoice:
			s.cycleChoice(cur, true)
		case cur.list && key == "enter":
			s.open = cur.ix
			s.field = cur.ix + 1
		case cur.f != nil && key == "enter":
			s.beginEdit(cur, "")
		}
	case "t":
		if cur.target != "" {
			return s.testTarget(cur.target, svc)
		}
	case "a":
		if s.section == secIndexers {
			s.addIndexer()
		}
	case "x":
		if s.section == secIndexers && cur.ix >= 0 {
			s.confirming = confirmDelete
			s.deleteIdx = cur.ix
			s.confirmText = s.indexerLabel(cur.ix)
		}
	case "ctrl+s":
		return s.save(svc)
	case "ctrl+u":
		if cur.f != nil && cur.f.kind == fieldSecret {
			_ = cur.f.store(s.draft, cur.ix, "")
		}
	case "esc":
		if s.section == secIndexers && s.open >= 0 {
			s.field = s.open
			s.open = -1
		} else if s.err != "" {
			s.err = ""
		}
	default:
		if ch := printable(msg, key); ch != "" && ch != " " && cur.f != nil && !cur.list && cur.f.kind != fieldChoice {
			s.beginEdit(cur, ch)
		}
	}
	return s, nil
}

// cycleChoice moves a choice field one option over, wrapping.
func (s *settingsModel) cycleChoice(r settingsRow, forward bool) {
	opts := r.f.opts
	at := max(slices.Index(opts, r.f.value(s.draft, r.ix)), 0)
	step := 1
	if !forward {
		step = -1
	}
	next := opts[(at+step+len(opts))%len(opts)]
	if err := r.f.store(s.draft, r.ix, next); err != nil {
		s.err = err.Error()
	}
}

// beginEdit opens the editor for a field row, seeding it with the pressed
// character. Secrets start from nothing so stored values never reach the
// screen.
func (s *settingsModel) beginEdit(r settingsRow, ch string) {
	f := r.f
	if f.locked != nil && f.locked(s.draft, s.saved, r.ix) {
		return
	}
	e := &settingsEdit{f: f, ix: r.ix, deferred: f.deferred}
	e.before = f.value(s.draft, r.ix)
	switch {
	case f.deferred:
		e.buf = e.before + ch
	case f.kind == fieldSecret:
		_ = f.store(s.draft, r.ix, ch)
	case ch != "":
		_ = f.store(s.draft, r.ix, e.before+ch)
	}
	s.editing = e
	s.err = ""
}

// addIndexer appends a unique, open, audiobook-ready indexer.
func (s *settingsModel) addIndexer() {
	name := "indexer"
	for n := 2; s.hasName(name); n++ {
		name = fmt.Sprintf("indexer-%d", n)
	}
	s.draft.Indexers = append(s.draft.Indexers, config.Indexer{Name: name, Categories: []int{3030}})
	s.open = len(s.draft.Indexers) - 1
	s.field = s.open + 1
}

func (s settingsModel) hasName(name string) bool {
	return slices.ContainsFunc(s.draft.Indexers, func(ix config.Indexer) bool { return ix.Name == name })
}

// removeIndexer deletes the confirmed indexer.
func (s *settingsModel) removeIndexer() {
	i := s.deleteIdx
	s.deleteIdx = -1
	if i < 0 || i >= len(s.draft.Indexers) {
		return
	}
	s.draft.Indexers = append(s.draft.Indexers[:i], s.draft.Indexers[i+1:]...)
	switch {
	case s.open == i:
		s.open = -1
	case s.open > i:
		s.open--
	}
	if s.field > i {
		s.field--
	}
	s.field = max(s.field, 0)
}

// testTarget runs svc.Probe on a deep copy of the draft.
func (s settingsModel) testTarget(target string, svc Services) (settingsModel, tea.Cmd) {
	if svc.Probe == nil {
		return s, nil
	}
	if _, busy := s.pending[target]; busy {
		return s, nil
	}
	s.nextID++
	id := s.nextID
	cp := copySettings(s.draft)
	s.pending[target] = id
	return s, func() tea.Msg {
		return probeDoneMsg{target: target, id: id, tested: cp, err: svc.Probe(context.Background(), cp, target)}
	}
}

// save validates the draft, then asks about services that changed without a
// passing test.
func (s settingsModel) save(svc Services) (settingsModel, tea.Cmd) {
	s.err = ""
	if err := s.draft.Validate(); err != nil {
		s.err = err.Error()
		return s, nil
	}
	var failed, untested []string
	for _, target := range s.targets() {
		if serviceSnapshot(s.draft, target) == serviceSnapshot(s.saved, target) {
			continue
		}
		res, ok := s.results[target]
		if ok && res.tested != nil && serviceSnapshot(res.tested, target) == serviceSnapshot(s.draft, target) {
			if !res.ok {
				failed = append(failed, s.serviceLabel(target))
			}
			continue
		}
		untested = append(untested, s.serviceLabel(target))
	}
	if len(failed)+len(untested) > 0 {
		var parts []string
		if len(failed) > 0 {
			parts = append(parts, strings.Join(failed, ", ")+" failed")
		}
		if len(untested) > 0 {
			parts = append(parts, strings.Join(untested, ", ")+" untested")
		}
		s.confirming = confirmSave
		s.confirmText = strings.Join(parts, ", ") + " — save anyway? y/n"
		return s, nil
	}
	return s, s.doSave(svc)
}

// doSave hands svc.Save a copy it may fill in place; the result becomes the
// saved config.
func (s settingsModel) doSave(svc Services) tea.Cmd {
	if svc.Save == nil {
		return nil
	}
	cp := copySettings(s.draft)
	return func() tea.Msg {
		return settingsSavedMsg{cfg: cp, err: svc.Save(cp)}
	}
}

// targets lists every testable service the draft mentions.
func (s settingsModel) targets() []string {
	out := []string{"abooklink", "audiobookbay", "qbittorrent", "sabnzbd", "audiobookshelf"}
	for _, ix := range s.draft.Indexers {
		out = append(out, indexerTarget+ix.Name)
	}
	return out
}

// serviceLabel names a service the way the screen does.
func (s settingsModel) serviceLabel(target string) string {
	if name, ok := strings.CutPrefix(target, indexerTarget); ok {
		return s.indexerLabelByName(name)
	}
	if n, ok := serviceNames[target]; ok {
		return n
	}
	return target
}

func (s settingsModel) indexerLabel(i int) string {
	if i >= 0 && i < len(s.draft.Indexers) {
		return ixLabel(s.draft.Indexers[i])
	}
	return "indexer"
}

func (s settingsModel) indexerLabelByName(name string) string {
	for _, ix := range s.draft.Indexers {
		if ix.Name == name {
			return ixLabel(ix)
		}
	}
	return name
}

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

// hints is the footer line for the current state, for Task 12 to render.
func (s settingsModel) hints() string {
	switch {
	case s.confirming == confirmSave:
		return "y save · n cancel"
	case s.confirming == confirmDelete:
		return "y remove · n cancel"
	case s.editing != nil:
		if s.editing.f.kind == fieldSecret {
			return "type new value · enter save · esc cancel · ctrl+u clear"
		}
		return "enter save · esc cancel"
	case s.listFocus:
		return "↑↓ move · enter open · tab form · ctrl+s save · esc back"
	case s.section == secIndexers:
		return "↑↓ move · enter edit · a add · x remove · t test · ctrl+s save · esc back"
	default:
		return "↑↓ move · enter edit · t test · ctrl+s save · esc back"
	}
}

// consumesEsc reports whether esc belongs to the model rather than to
// leaving the screen.
func (s settingsModel) consumesEsc() bool {
	return s.editing != nil || s.confirming != confirmNone || s.err != "" ||
		(s.section == secIndexers && s.open >= 0 && !s.listFocus)
}

// view renders the screen in at most height lines of at most width cells.
func (s settingsModel) view(width, height int, st style) []string {
	if width < 12 {
		width = 12
	}
	if height < 3 {
		height = 3
	}
	note := s.note(st)
	pane := height
	if note != "" {
		pane--
	}
	var out []string
	if width >= settingsWide {
		lw := settingsListWidth
		rw := width - lw - 1
		left := st.panel("Settings", s.listLines(lw-2, st), lw, pane, s.listFocus, st.p.list)
		right := st.panel(settingsSections[s.section].name, s.formLines(rw-2, pane-2, st), rw, pane, !s.listFocus, st.p.details)
		for i := range left {
			out = append(out, left[i]+" "+right[i])
		}
	} else if s.listFocus {
		out = st.panel("Settings", s.listLines(width-2, st), width, pane, true, st.p.list)
	} else {
		out = st.panel(settingsSections[s.section].name, s.formLines(width-2, pane-2, st), width, pane, true, st.p.details)
	}
	if note != "" {
		out = append(out, fit(note, width))
	}
	if len(out) > height {
		out = out[:height]
	}
	return out
}

// note is the line under the panels: a prompt first, then the last error.
func (s settingsModel) note(st style) string {
	switch s.confirming {
	case confirmSave:
		return st.warn(s.confirmText)
	case confirmDelete:
		return st.warn("Remove " + s.confirmText + "? y/n")
	}
	if s.err != "" {
		return st.bad(s.err)
	}
	return ""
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
	// Indexer list and placeholder rows carry no field: the label is the
	// whole line, so it uses the value slot with no label column.
	label, value := r.label, ""
	if r.f != nil {
		value = s.rowValue(r, st)
	}
	if r.list || r.empty {
		label = ""
		value = oneLine.Replace(r.label)
		if r.empty {
			value = st.dim(value)
		}
	}
	room := width - 2
	pad := min(labelW, max(room-6, 4))
	if label == "" {
		pad = 0
	}
	valueW := room - pad - 1
	if status != "" {
		statusW := min(cells(status), settingsStatusMax)
		if valueW-statusW-1 < 6 {
			status = ""
		} else {
			valueW -= statusW + 1
		}
	}
	if valueW < 4 {
		valueW = 4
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

// rowValue renders the field's current state; secrets show a length only.
func (s settingsModel) rowValue(r settingsRow, st style) string {
	f := r.f
	v := f.value(s.draft, r.ix)
	if e := s.editing; e != nil && e.f == f && e.ix == r.ix {
		if e.deferred {
			v = e.buf
		}
		if f.kind == fieldSecret {
			return st.accent(fmt.Sprintf("%d chars█", len([]rune(v))))
		}
		return st.accent(v + "█")
	}
	switch f.kind {
	case fieldSecret:
		if v == "" {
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
