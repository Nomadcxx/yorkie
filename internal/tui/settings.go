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

	err         string
	confirming  int // confirmNone, confirmSave or confirmDelete
	confirmText string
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
)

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
	if s.imp != nil {
		return s.impKey(msg, key, svc)
	}
	if s.capture != nil {
		return s.captureKey(msg, key)
	}
	return s.navKey(msg, key, svc)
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
		s.err = key + " can't be rebound"
		return s, nil
	}
	alias := s.draft.Keys.CoverAlias()
	for _, r := range s.rows() {
		if r.f == nil || r.f == s.capture.f || r.f.kind != fieldKey {
			continue
		}
		other := r.f.value(s.draft, r.ix)
		if other == key || (r.f.label == "Open cover" && alias != "" && alias == key) {
			s.err = key + " is taken by " + r.f.label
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

// editKey handles presses while a field editor is open.
func (s settingsModel) editKey(msg tea.KeyPressMsg, key string) (settingsModel, tea.Cmd) {
	e := s.editing
	current := e.current(s.draft)
	write := func(v string) { e.write(s.draft, v) }
	switch key {
	case "enter":
		if e.f.check != nil {
			if err := e.f.check(current); err != nil {
				s.err = err.Error()
				return s, nil
			}
		}
		switch {
		case e.deferred:
			_ = e.f.store(s.draft, e.ix, e.buf)
		case e.fresh:
			_ = e.f.store(s.draft, e.ix, e.before) // an untouched secret keeps its value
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
		v := []rune(current)
		if len(v) > 0 {
			write(string(v[:len(v)-1]))
		}
	case "ctrl+u":
		write("")
	default:
		if ch := printable(msg, key); ch != "" && cells(current)+cells(ch) <= 120 {
			write(current + ch)
		}
	}
	return s, nil
}

// paste inserts bracketed-paste text into the open editor, opening one for
// the focused field first, the way typing does. Line breaks are stripped;
// a pasted secret stays hidden behind its length. With the import dialog
// open the text goes to the focused import row instead.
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
		if s.field >= len(rows) {
			return s
		}
		cur := rows[s.field]
		if cur.f == nil || cur.list || cur.f.kind == fieldChoice || cur.f.kind == fieldKey {
			return s
		}
		s.beginEdit(cur, "")
		if s.editing == nil {
			return s // a locked field
		}
	}
	e := s.editing
	v := e.current(s.draft)
	for _, r := range text {
		if cells(v)+cells(string(r)) > 120 {
			break
		}
		v += string(r)
	}
	if v != e.current(s.draft) {
		e.write(s.draft, v)
	}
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
			s.section, s.field, s.err = max(s.section-1, 0), 0, ""
		case "down":
			s.section, s.field, s.err = min(s.section+1, len(settingsSections)-1), 0, ""
		case "enter", "space", "tab", "shift+tab":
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
	case "tab", "shift+tab":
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
		case cur.f != nil && cur.f.kind == fieldKey:
			s.capture = &settingsEdit{f: cur.f, ix: cur.ix}
			s.err = ""
		case cur.f != nil:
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
	case "ctrl+s":
		return s.save(svc)
	case "ctrl+u":
		if cur.f != nil && cur.f.kind == fieldSecret {
			if _, ok := s.envLocked(cur); !ok {
				_ = cur.f.store(s.draft, cur.ix, "")
			}
		}
	case "esc":
		if s.section == secIndexers && s.open >= 0 {
			s.field = s.open
			s.open = -1
		} else if s.err != "" {
			s.err = ""
		}
	default:
		if ch := printable(msg, key); ch != "" && cur.f != nil && !cur.list && cur.f.kind != fieldChoice && cur.f.kind != fieldKey {
			s.beginEdit(cur, ch)
		}
	}
	return s, nil
}

// cycleChoice moves a choice field one option over, wrapping. A choice the
// process environment overrides stays put.
func (s *settingsModel) cycleChoice(r settingsRow, forward bool) {
	if _, ok := s.envLocked(r); ok {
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
		s.err = err.Error()
	}
}

// beginEdit opens the editor for a field row, seeding it with the pressed
// character. Secret editors always start from nothing, so stored values
// never reach the screen and typing builds the new value. A row the process
// environment overrides never opens: its value is not the file's to change.
func (s *settingsModel) beginEdit(r settingsRow, ch string) {
	f := r.f
	if f.locked != nil && f.locked(s.draft, s.saved, r.ix) {
		return
	}
	if _, ok := s.envLocked(r); ok {
		return
	}
	e := &settingsEdit{f: f, ix: r.ix, deferred: f.deferred}
	e.before = f.value(s.draft, r.ix)
	switch {
	case f.deferred:
		e.buf = e.before + ch
	case f.kind == fieldSecret:
		e.fresh = ch == ""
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
// passing test. The question leads so it survives a narrow terminal.
func (s settingsModel) save(svc Services) (settingsModel, tea.Cmd) {
	s.err = ""
	if err := s.draft.ValidateForSave(); err != nil {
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
			parts = append(parts, "failed: "+strings.Join(failed, ", "))
		}
		if len(untested) > 0 {
			parts = append(parts, "untested: "+strings.Join(untested, ", "))
		}
		s.confirming = confirmSave
		s.confirmText = "Save anyway? y/n — " + strings.Join(parts, "; ")
		return s, nil
	}
	return s, s.doSave(svc)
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
	out := []string{"abooklink", "easynews", "audiobookbay", "qbittorrent", "sabnzbd", "audiobookshelf"}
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

// hints is the footer line for the current state, for Task 12 to render.
func (s settingsModel) hints() string {
	switch {
	case s.confirming == confirmSave:
		return "y save · n cancel"
	case s.confirming == confirmDelete:
		return "y remove · n cancel"
	case s.capture != nil:
		return "press a key · esc cancel"
	case s.editing != nil:
		if s.editing.f.kind == fieldSecret {
			return "type new value · enter save · esc cancel · ctrl+u clear"
		}
		return "enter save · esc cancel"
	case s.imp != nil && len(s.imp.replace) > 0:
		return "y replace · n skip · esc close"
	case s.imp != nil && s.imp.offers:
		return "↑↓ move · space tick · enter add · esc cancel"
	case s.imp != nil:
		return "↑↓ move · enter fetch · esc close"
	case s.listFocus:
		return "↑↓ move · enter open · tab form · ctrl+s save · esc back"
	case s.section == secIndexers:
		return "↑↓ move · enter edit · a add · x remove · i import · t test · ctrl+s save · esc back"
	case s.section == secDownloaders:
		return "↑↓ move · enter edit · i import · t test · ctrl+s save · esc back"
	default:
		return "↑↓ move · enter edit · t test · ctrl+s save · esc back"
	}
}

// consumesEsc reports whether esc belongs to the model rather than to
// leaving the screen.
func (s settingsModel) consumesEsc() bool {
	return s.editing != nil || s.capture != nil || s.imp != nil || s.confirming != confirmNone || s.err != "" ||
		(s.section == secIndexers && s.open >= 0 && !s.listFocus)
}
