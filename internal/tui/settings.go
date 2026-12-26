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
	// capture is the armed press-to-capture editor of a key row. It uses
	// the same slot shape as an edit: no field is being typed into.
	capture *settingsEdit
	// imp is the open import dialog: its form fields and offers live here
	// and nowhere else, so nothing of it reaches the draft.
	imp *importState

	results    map[string]probeResult // by service target
	pending    map[string]int         // target -> in-flight request id
	needSecret map[string]bool        // target\x00label rows left empty by an import
	nextID     int

	err string
	// errRow puts err under the focused row instead of under the panels.
	errRow      bool
	confirming  int // confirmNone, confirmSave, confirmDelete or confirmRevert
	confirmText string
	// saveTargets are the services the save prompt named; saveAfter saves
	// once the tests it started have all come back.
	saveTargets []string
	saveAfter   bool
	// welcome is the first-run note under the panels, cleared on a save.
	welcome   string
	deleteIdx int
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
	confirmRevert
)

// editMax caps typed and pasted text, in cells.
const editMax = 512

// settingsEdit is an open field editor. before is the draft value to return
// to on cancel; buf only holds text for deferred fields. A secret editor
// always starts from an empty value and stays fresh until something is
// typed, so committing an untouched one changes nothing.
type settingsEdit struct {
	f        *settingsField
	ix       int
	deferred bool
	buf      string
	before   string
	fresh    bool // a secret editor nothing has been typed into
	at       int  // cursor, in runes from the start
}

// current is the text the editor holds: the buffer of a deferred field,
// otherwise the draft value, which typing writes to as it goes.
func (e *settingsEdit) current(c *config.Config) string {
	if e.deferred {
		return e.buf
	}
	return e.f.value(c, e.ix)
}

// write puts text into the editor and marks a fresh secret as taken over.
func (e *settingsEdit) write(c *config.Config, v string) {
	if e.deferred {
		e.buf = v
		return
	}
	e.fresh = false
	_ = e.f.store(c, e.ix, v)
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

// newSettings starts editing a copy of cfg.
func newSettings(cfg *config.Config) settingsModel {
	if cfg == nil {
		cfg = config.Default()
	}
	return settingsModel{
		draft:      copySettings(cfg),
		saved:      copySettings(cfg),
		open:       -1,
		results:    map[string]probeResult{},
		pending:    map[string]int{},
		needSecret: map[string]bool{},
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
		if s.saveAfter && len(s.pending) == 0 {
			s.saveAfter = false
			return s.save(svc)
		}
		return s, nil
	case settingsSavedMsg:
		s.confirming = confirmNone
		if msg.err != nil {
			s.noteErr(oneLine.Replace(msg.err.Error()))
			return s, nil
		}
		s.saved = msg.cfg
		s.draft = copySettings(msg.cfg)
		s.editing = nil
		s.capture = nil
		s.err = ""
		return s, nil
	case importDoneMsg:
		return s.importDone(msg), nil
	case tea.PasteMsg:
		return s.paste(msg.Content), nil
	case tea.KeyPressMsg:
		return s.key(msg, svc)
	}
	return s, nil
}

// key routes a press, giving prompts and the open editor precedence.
func (s settingsModel) key(msg tea.KeyPressMsg, svc Services) (settingsModel, tea.Cmd) {
	key := msg.String()
	s.saveAfter = false // a key press takes over from a waiting save
	if s.confirming != confirmNone {
		switch key {
		case "y":
			asked := s.confirming
			s.confirming = confirmNone
			switch asked {
			case confirmSave:
				return s, s.doSave(svc)
			case confirmDelete:
				s.removeIndexer()
			case confirmRevert:
				s.revert()
			}
		case "t":
			if s.confirming == confirmSave && svc.Probe != nil {
				return s.testThenSave(svc)
			}
		case "n", "esc":
			s.confirming = confirmNone
		}
		return s, nil
	}
	if s.editing != nil {
		return s.editKey(msg, key, svc)
	}
	if s.imp != nil {
		return s.impKey(msg, key, svc)
	}
	if s.capture != nil {
		return s.captureKey(msg, key)
	}
	return s.navKey(key, svc)
}

// captureKey binds a key row to the pressed key. Fixed keys and keys
// already bound to another action are refused with a message, and the
// capture stays armed; esc cancels it.
func (s settingsModel) captureKey(msg tea.KeyPressMsg, key string) (settingsModel, tea.Cmd) {
	if key == "esc" {
		s.capture = nil
		s.err = ""
		return s, nil
	}
	if slices.Contains(config.FixedKeys, key) {
		s.rowErr(key + " can't be rebound")
		return s, nil
	}
	alias := s.draft.Keys.CoverAlias()
	for _, r := range s.rows() {
		if r.f == nil || r.f == s.capture.f || r.f.kind != fieldKey {
			continue
		}
		other := r.f.value(s.draft, r.ix)
		if other == key || (r.f.label == "Open cover" && alias != "" && alias == key) {
			s.rowErr(key + " is taken by " + r.f.label)
			return s, nil
		}
	}
	_ = s.capture.f.store(s.draft, s.capture.ix, key)
	s.capture = nil
	s.err = ""
	return s, nil
}

// detached clears what the model owns when an F-key leaves the screen: an
// open editor commits its buffer to the draft, a capture disarms and a
// prompt cancels unanswered.
func (s settingsModel) detached() settingsModel {
	if e := s.editing; e != nil {
		// Leaving closes the editor exactly like Enter: a deferred editor
		// commits its buffer, an untouched secret editor restores the value
		// beginEdit cleared, a typed one keeps what was typed.
		switch {
		case e.deferred:
			_ = e.f.store(s.draft, e.ix, e.buf)
		case e.fresh:
			_ = e.f.store(s.draft, e.ix, e.before)
		}
		s.editing = nil
	}
	s.capture = nil
	s.closeImport()
	s.confirming, s.confirmText, s.deleteIdx = confirmNone, "", 0
	s.err = ""
	return s
}

// rowErr shows a problem under the focused row; noteErr under the panels.
func (s *settingsModel) rowErr(text string)  { s.err, s.errRow = text, true }
func (s *settingsModel) noteErr(text string) { s.err, s.errRow = text, false }

// commit closes the editor and keeps its value. A value its field refuses
// leaves the editor open with the reason under it.
func (s *settingsModel) commit() bool {
	e := s.editing
	v := e.current(s.draft)
	if e.f.kind != fieldSecret {
		v = strings.TrimSpace(v)
	}
	if e.f.check != nil {
		if err := e.f.check(v); err != nil {
			s.rowErr(err.Error())
			return false
		}
	}
	if e.fresh {
		v = e.before // an untouched secret keeps its value
	}
	_ = e.f.store(s.draft, e.ix, v)
	s.editing = nil
	s.err = ""
	return true
}

// insert puts text in at the cursor, or refuses it whole when it is too
// long: a silently shortened key would look saved and never work.
func (s *settingsModel) insert(text string) {
	e := s.editing
	r := []rune(e.current(s.draft))
	if cells(string(r))+cells(text) > editMax {
		s.rowErr(fmt.Sprintf("Too long: the limit is %d characters", editMax))
		return
	}
	at := min(e.at, len(r))
	add := []rune(text)
	e.write(s.draft, string(slices.Concat(r[:at], add, r[at:])))
	e.at = at + len(add)
	s.err = ""
}

// editKey handles presses while a field editor is open.
func (s settingsModel) editKey(msg tea.KeyPressMsg, key string, svc Services) (settingsModel, tea.Cmd) {
	e := s.editing
	r := []rune(e.current(s.draft))
	at := min(e.at, len(r))
	// remove deletes the runes from a up to b and leaves the cursor at a.
	remove := func(a, b int) {
		if a < b {
			e.write(s.draft, string(slices.Concat(r[:a], r[b:])))
			e.at = a
			s.err = ""
		}
	}
	// A secret shows only its length, so its cursor stays at the end.
	secret := e.f.kind == fieldSecret
	switch key {
	case "enter":
		s.commit()
	case "ctrl+s":
		if s.commit() {
			return s.save(svc)
		}
	case "up", "shift+tab":
		if s.commit() {
			s.field = max(s.field-1, 0)
		}
	case "down":
		if s.commit() {
			s.field = min(s.field+1, len(s.rows())-1)
		}
	case "tab":
		// Tab fills a form in one pass: keep this value, edit the next.
		if rows := s.rows(); s.commit() && s.field < len(rows)-1 {
			s.field++
			if next := rows[s.field]; next.editable() && !s.lockedRow(next) {
				s.beginEdit(next)
			}
		}
	case "esc":
		if !e.deferred {
			_ = e.f.store(s.draft, e.ix, e.before)
		}
		s.editing = nil
		s.err = ""
	case "left":
		if !secret {
			e.at = max(at-1, 0)
		}
	case "right":
		e.at = min(at+1, len(r))
	case "home", "ctrl+a":
		if !secret {
			e.at = 0
		}
	case "end", "ctrl+e":
		e.at = len(r)
	case "backspace":
		remove(max(at-1, 0), at)
	case "delete":
		remove(at, min(at+1, len(r)))
	case "ctrl+u":
		e.write(s.draft, "")
		e.at = 0
		s.err = ""
	default:
		if ch := printable(msg, key); ch != "" {
			s.insert(ch)
		}
	}
	return s, nil
}

// paste inserts bracketed-paste text at the cursor of the open editor. On a
// row at rest it opens the editor and replaces the value, as pasting over a
// selected field would; esc brings the old one back. Line breaks are
// stripped; a pasted secret stays hidden behind its length. With the import
// dialog open the text goes to the focused import row instead.
func (s settingsModel) paste(text string) settingsModel {
	text = strings.NewReplacer("\r", "", "\n", "").Replace(text)
	if text == "" || s.confirming != confirmNone || s.capture != nil {
		return s
	}
	if s.imp != nil {
		return s.pasteImport(text)
	}
	if s.editing == nil {
		if s.listFocus {
			return s
		}
		rows := s.rows()
		if s.field >= len(rows) || !rows[s.field].editable() {
			return s
		}
		s.beginEdit(rows[s.field])
		if s.editing == nil {
			return s // a locked field
		}
		if s.editing.f.kind != fieldSecret {
			s.editing.write(s.draft, "")
			s.editing.at = 0
		}
	}
	s.insert(text)
	return s
}

// printable returns the text of a typing press, empty for navigation and
// chords. Space is a command at rest but types inside an editor, where the
// navigation cases never see it.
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
func (s settingsModel) navKey(key string, svc Services) (settingsModel, tea.Cmd) {
	rows := s.rows()
	if len(rows) > 0 && s.field >= len(rows) {
		s.field = len(rows) - 1
	}
	var cur settingsRow
	if len(rows) > 0 {
		cur = rows[s.field]
	}
	switch key {
	case "ctrl+s":
		return s.save(svc)
	case "ctrl+r":
		if s.dirty() {
			s.confirming = confirmRevert
		}
		return s, nil
	}
	if s.listFocus {
		to := s.section
		switch key {
		case "up", "k":
			to = max(to-1, 0)
		case "down", "j":
			to = min(to+1, len(settingsSections)-1)
		case "home", "g":
			to = 0
		case "end", "G":
			to = len(settingsSections) - 1
		case "enter", "space", "right", "tab", "shift+tab":
			s.listFocus = false
		}
		if to != s.section {
			s.section, s.field, s.err = to, 0, ""
		}
		return s, nil
	}
	move := func(to int) {
		s.field, s.err = min(max(to, 0), len(rows)-1), ""
	}
	switch key {
	case "up", "k":
		move(s.field - 1)
	case "down", "j":
		move(s.field + 1)
	case "home", "g":
		move(0)
	case "end", "G":
		move(len(rows) - 1)
	case "left", "tab", "shift+tab":
		// Left always leads back to the sections, whatever the row holds.
		s.listFocus, s.err = true, ""
	case "right":
		if cur.f != nil && cur.f.kind == fieldChoice {
			s.cycleChoice(cur, true)
		}
	case "space", "enter":
		switch {
		case cur.f != nil && cur.f.kind == fieldChoice:
			s.cycleChoice(cur, true)
		case cur.list && s.open == cur.ix:
			s.open = -1
			s.field = cur.ix
		case cur.list:
			s.open = cur.ix
			s.field = cur.ix + 1
		case cur.f != nil && cur.f.kind == fieldKey:
			s.capture = &settingsEdit{f: cur.f, ix: cur.ix}
			s.err = ""
		case cur.f != nil:
			s.beginEdit(cur)
		}
	case "t":
		if cur.target != "" {
			return s.testTarget(cur.target, svc)
		}
	case "a":
		if s.section == secIndexers {
			s.addIndexer()
		}
	case "i":
		if (s.section == secIndexers || s.section == secDownloaders) && svc.Import != nil {
			s.openImport()
		}
	case "x":
		if s.section == secIndexers && cur.ix >= 0 {
			s.confirming = confirmDelete
			s.deleteIdx = cur.ix
			s.confirmText = s.indexerLabel(cur.ix)
		}
	case "ctrl+u":
		if cur.f != nil && cur.f.kind == fieldSecret {
			if _, ok := s.envLocked(cur); !ok {
				_ = cur.f.store(s.draft, cur.ix, "")
			}
		}
	case "esc":
		// Each esc goes one step out: error, indexer, sections.
		switch {
		case s.err != "":
			s.err = ""
		case s.section == secIndexers && s.open >= 0:
			s.field = s.open
			s.open = -1
		default:
			s.listFocus = true
		}
	}
	return s, nil
}

// cycleChoice moves a choice field one option over, wrapping. A choice the
// process environment overrides stays put.
func (s *settingsModel) cycleChoice(r settingsRow, forward bool) {
	if s.lockedRow(r) {
		return
	}
	opts := r.f.opts
	at := max(slices.Index(opts, r.f.value(s.draft, r.ix)), 0)
	step := 1
	if !forward {
		step = -1
	}
	next := opts[(at+step+len(opts))%len(opts)]
	if err := r.f.store(s.draft, r.ix, next); err != nil {
		s.rowErr(err.Error())
	}
}

// lockedRow reports a row that takes no edits, and says why under it.
func (s *settingsModel) lockedRow(r settingsRow) bool {
	if o, ok := s.envLocked(r); ok {
		s.rowErr("Set by $" + o.Var + " in your environment; change it there")
		return true
	}
	if r.f.locked != nil && r.f.locked(s.draft, s.saved, r.ix) {
		s.rowErr("The name can't change once saved, because your history uses it. Change Label instead")
		return true
	}
	return false
}

// beginEdit opens the editor for a field row with the cursor at the end.
// Secret editors always start from nothing, so stored values never reach the
// screen and typing builds the new value. A locked row never opens.
func (s *settingsModel) beginEdit(r settingsRow) {
	if s.lockedRow(r) {
		return
	}
	f := r.f
	e := &settingsEdit{f: f, ix: r.ix, deferred: f.deferred}
	e.before = f.value(s.draft, r.ix)
	if f.deferred {
		e.buf = e.before
	}
	if f.kind == fieldSecret {
		e.fresh = true
		_ = f.store(s.draft, r.ix, "")
	} else {
		e.at = len([]rune(e.before))
	}
	s.editing = e
	s.err = ""
}

// revert drops every unsaved change.
func (s *settingsModel) revert() {
	s.draft = copySettings(s.saved)
	s.open, s.field, s.err = -1, 0, ""
	s.needSecret = map[string]bool{}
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

// testThenSave tests the services the save prompt named and saves by itself
// if they all pass; a failure brings the prompt back.
func (s settingsModel) testThenSave(svc Services) (settingsModel, tea.Cmd) {
	s.confirming = confirmNone
	s.saveAfter = true
	var cmds []tea.Cmd
	for _, target := range s.saveTargets {
		var cmd tea.Cmd
		s, cmd = s.testTarget(target, svc)
		cmds = append(cmds, cmd)
	}
	return s, tea.Batch(cmds...)
}

// save validates the draft, then asks about services that changed without a
// passing test. The question leads so it survives a narrow terminal.
func (s settingsModel) save(svc Services) (settingsModel, tea.Cmd) {
	s.err = ""
	if err := s.draft.ValidateForSave(); err != nil {
		s.showInvalid(err)
		return s, nil
	}
	s.saveTargets = nil
	var failed, untested []string
	for _, target := range s.targets() {
		if serviceSnapshot(s.draft, target) == serviceSnapshot(s.saved, target) {
			continue
		}
		res, ok := s.results[target]
		if ok && res.tested != nil && serviceSnapshot(res.tested, target) == serviceSnapshot(s.draft, target) {
			if !res.ok {
				failed = append(failed, s.serviceLabel(target))
				s.saveTargets = append(s.saveTargets, target)
			}
			continue
		}
		untested = append(untested, s.serviceLabel(target))
		s.saveTargets = append(s.saveTargets, target)
	}
	if len(failed)+len(untested) > 0 {
		var parts []string
		if len(failed) > 0 {
			parts = append(parts, "failed: "+strings.Join(failed, ", "))
		}
		if len(untested) > 0 {
			parts = append(parts, "untested: "+strings.Join(untested, ", "))
		}
		s.confirming = confirmSave
		s.confirmText = "Save anyway? y/n, or t to test and then save — " + strings.Join(parts, "; ")
		return s, nil
	}
	return s, s.doSave(svc)
}

// showInvalid takes the cursor to the field a refused save is about and puts
// the reason under it, in the screen's words rather than config.toml's. When
// a pair is half filled in, the empty half is the one to go to.
func (s *settingsModel) showInvalid(err error) {
	text := err.Error()
	type place struct{ section, open, field int }
	var found *place
	foundEmpty := false
	consider := func(at place, empty bool) {
		if found == nil || (empty && !foundEmpty) {
			found, foundEmpty = &at, empty
		}
	}
	for i, ix := range s.draft.Indexers {
		prefix := fmt.Sprintf("indexers[%d].", i)
		if !strings.Contains(text, prefix) {
			continue
		}
		for j, f := range indexerFields {
			if f.fileKey != "" && strings.Contains(text, f.fileKey) {
				consider(place{secIndexers, i, i + 1 + j}, f.value(s.draft, i) == "")
			}
		}
		text = strings.ReplaceAll(text, prefix, ixLabel(ix)+" ")
	}
	for sec, section := range settingsSections {
		for j, f := range section.fields {
			at := place{sec, -1, j}
			value := f.value(s.draft, -1)
			if f.check != nil {
				if bad := f.check(value); bad != nil {
					s.section, s.open, s.field, s.listFocus = sec, -1, j, false
					s.rowErr(bad.Error())
					return
				}
			}
			if f.envKey == nil || f.target == "" {
				continue
			}
			key := f.envKey(s.draft, -1)
			table := key[:strings.LastIndex(key, ".")]
			login := f.label == "Username" || f.label == "Password"
			switch name := serviceNames[f.target]; {
			case strings.Contains(text, key):
				consider(at, value == "")
				text = strings.ReplaceAll(text, key, name+" "+f.label)
			case login && (strings.HasPrefix(text, table+" ") || strings.HasPrefix(text, name+" requires both")):
				consider(at, value == "")
				text = strings.Replace(text, table, name, 1)
			}
		}
	}
	if found == nil {
		s.noteErr(text)
		return
	}
	s.section, s.open, s.field, s.listFocus = found.section, found.open, found.field, false
	s.rowErr(text)
}

// doSave hands svc.Save the normalised shape Save itself writes, and the
// message carries that same config, so rebuilt services never see defaults
// the file already filled in.
func (s settingsModel) doSave(svc Services) tea.Cmd {
	if svc.Save == nil {
		return nil
	}
	saved := config.Normalised(s.draft)
	return func() tea.Msg {
		return settingsSavedMsg{cfg: saved, err: svc.Save(saved)}
	}
}

// targets lists every testable service the draft mentions.
func (s settingsModel) targets() []string {
	out := []string{"abooklink", "nzbking", "easynews", "audiobookbay", "qbittorrent", "sabnzbd", "audiobookshelf"}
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

// hints is the footer line for the current state. It names the way to the
// section list and fits 80 columns in every state.
func (s settingsModel) hints() string {
	switch {
	case s.confirming == confirmSave:
		return "y save · t test, then save · n cancel"
	case s.confirming == confirmDelete:
		return "y remove · n cancel"
	case s.confirming == confirmRevert:
		return "y undo · n cancel"
	case s.saveAfter:
		return "testing, then saving · any key stops the save"
	case s.capture != nil:
		return "press a key · esc cancel"
	case s.editing != nil:
		if s.editing.f.kind == fieldSecret {
			return "type or paste the new value · enter done · tab next · esc cancel"
		}
		return "enter done · tab next · ←→ move · ctrl+u clear · esc cancel"
	case s.imp != nil && len(s.imp.replace) > 0:
		return "y replace · n skip · esc close"
	case s.imp != nil && s.imp.offers:
		return "↑↓ move · space tick · enter add · esc cancel"
	case s.imp != nil:
		return "↑↓ move · enter fetch · esc close"
	case s.listFocus:
		return "↑↓ section · → or enter open · ctrl+s save · esc home"
	case s.section == secIndexers:
		return "← sections · enter edit · a add · x remove · i import · t test · ctrl+s save"
	case s.section == secDownloaders:
		return "← sections · ↑↓ move · enter edit · i import · t test · ctrl+s save"
	case s.section == secDisplay:
		return "← sections · enter change · ctrl+s save"
	case s.section == secTheme || s.section == secKeys:
		return "← sections · ↑↓ move · enter edit · ctrl+s save"
	default:
		return "← sections · ↑↓ move · enter edit · t test · ctrl+s save"
	}
}

// consumesEsc reports whether esc belongs to the model rather than to
// leaving the screen: only the section list, at rest, gives it up.
func (s settingsModel) consumesEsc() bool {
	return !s.listFocus || s.editing != nil || s.capture != nil || s.imp != nil || s.confirming != confirmNone || s.err != ""
}
