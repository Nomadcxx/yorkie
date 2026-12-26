package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/config"
	"github.com/Nomadcxx/yorkie/internal/cover"
	"github.com/Nomadcxx/yorkie/internal/grab"
	terminal "github.com/charmbracelet/x/ansi"
)

const (
	screenHome = iota
	screenResults
	screenDownloads
	screenSources
	screenSettings
)

var (
	tabs = [...]string{"F1 Home", "F2 Results", "F3 Downloads", "F4 Sources", "F5 Settings"}
	// tabKeys switch screens: F1–F5 by position, Tab and Shift+Tab in turn.
	tabKeys = []string{"f1", "f2", "f3", "f4", "f5", "tab", "shift+tab"}
	// fKeys are the function keys alone: they always switch screens, even
	// while the settings model is editing, capturing a key or prompting.
	fKeys = tabKeys[:5]
)

// firstRunWelcome is the note the settings screen shows until the first save.
const firstRunWelcome = "Welcome to Yorkie. Set up at least one source and one downloader, then save with Ctrl+S."

type App struct {
	config        *config.Config
	ctx           context.Context
	svc           Services
	width, height int
	screen        int
	noColor       bool
	// pal is the palette rendered from the config theme and sources.
	pal palette
	// keys maps the configured key bindings to action names and back.
	keys bindings

	editing bool
	input   string

	home      homeModel
	results   resultsModel
	downloads downloadsModel
	// settings edits the configuration, F5; its draft survives tab switches.
	settings settingsModel

	// quitting holds a quit that waits for y while a submission is in flight.
	quitting bool
	// discarding holds a quit from any screen that waits for y while the
	// Settings draft is dirty.
	discarding bool

	// grabs are the confirmed downloads still being sent or followed, oldest
	// first. spinAt is the spinner frame while spinning.
	grabs    []grabJob
	spinning bool
	spinAt   int

	polling        bool
	pollGeneration int
	queueScope     int
	toast          string
	toastID        int
}

type toastExpiredMsg struct{ id int }

// bindings indexes the rebindable keys of a configuration. It maps a pressed
// key to the action it performs, and an action back to its key for hints.
// Actions are the configuration's field names in snake case: "search",
// "download", "open_source", "open_cover", "refresh", "pause", "resume",
// "filter_backend", "filter_state" and "quit". Navigation, confirmation and
// the function keys are fixed and never appear here.
type bindings struct {
	byAction map[string]string
	byKey    map[string]string
}

// newBindings reads k. An unset key falls back to the default, mirroring
// themePalette. When open_cover is a lower-case letter, its upper-case letter
// also opens the cover, so "C" matches "c" by default.
func newBindings(k config.Keys) bindings {
	d := config.Default().Keys
	b := bindings{byAction: make(map[string]string), byKey: make(map[string]string)}
	for _, act := range []struct {
		name     string
		key      *string
		fallback *string
	}{
		{"search", &k.Search, &d.Search}, {"download", &k.Download, &d.Download},
		{"open_source", &k.OpenSource, &d.OpenSource}, {"open_cover", &k.OpenCover, &d.OpenCover},
		{"refresh", &k.Refresh, &d.Refresh}, {"pause", &k.Pause, &d.Pause},
		{"resume", &k.Resume, &d.Resume}, {"filter_backend", &k.FilterBackend, &d.FilterBackend},
		{"filter_state", &k.FilterState, &d.FilterState}, {"quit", &k.Quit, &d.Quit},
	} {
		if *act.key == "" {
			*act.key = *act.fallback
		}
		b.byAction[act.name] = *act.key
		b.byKey[*act.key] = act.name
	}
	if up := k.CoverAlias(); up != "" {
		b.byKey[up] = "open_cover"
	}
	return b
}

// action is the action a pressed key performs, or "" when the key does
// nothing bound, including navigation and the fixed keys.
func (b bindings) action(key string) string { return b.byKey[key] }

// hint is an action's bound key before its hint label, as "x download".
func (b bindings) hint(action, label string) string { return b.byAction[action] + " " + label }

func NewApp(cfg *config.Config, noColor bool) App {
	var keys config.Keys
	if cfg != nil {
		keys = cfg.Keys
	}
	m := App{config: cfg, ctx: context.Background(), width: 80, height: 24, noColor: noColor, pal: themePalette(cfg, nil), keys: newBindings(keys), settings: newSettings(cfg), results: resultsModel{title: "No search yet"}}
	m.settings.listFocus = true // F5 opens on the section list
	if cfg != nil && !cfg.Exists {
		// With nothing on disk yet, the first screen is the setup form.
		m.screen = screenSettings
		m.settings.welcome = firstRunWelcome
	}
	return m
}

func (m App) WithServices(ctx context.Context, svc Services) App {
	m.ctx, m.svc = ctx, svc
	// A source's own colour wins over the theme's, so the palette is
	// rebuilt once the sources are known.
	m.pal = themePalette(m.config, svc.Sources)
	return m
}

// themePalette renders a config's theme together with its sources.
// config.Validate rejects an invalid colour, so the fallback to the default
// palette is unreachable in practice; it never panics on one.
func themePalette(cfg *config.Config, sources []SourceInfo) palette {
	if cfg != nil {
		if p, err := newPalette(cfg.Theme, sources); err == nil {
			return p
		}
	}
	p, _ := newPalette(config.Default().Theme, sources)
	return p
}

func (m App) style() style { return style{noColor: m.noColor, p: m.pal} }

// Init starts the first poll through Update, which records it as running.
func (m App) Init() tea.Cmd {
	generation := m.pollGeneration
	return tea.Batch(homeCmd(m.ctx, m.svc.Catalog), func() tea.Msg { return queueTickMsg{generation} })
}

func (m App) notify(text string) (App, tea.Cmd) {
	m.toastID++
	m.toast = oneLine.Replace(catalog.CleanText(text, 300))
	id := m.toastID
	return m, tea.Tick(5*time.Second, func(time.Time) tea.Msg { return toastExpiredMsg{id} })
}

// discover starts a search, or a browse of categories when text is empty,
// cancelling the previous request.
func (m App) discover(text string, categories []catalog.Category) (App, tea.Cmd) {
	if m.svc.Catalog == nil {
		return m.notify("No sources are configured")
	}
	r := &m.results
	if r.cancel != nil {
		r.cancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	r.request++
	if text != r.query || !slices.Equal(categories, r.categories) {
		// A new query starts empty; a refresh keeps rows and selection.
		r.entries, r.cursor, r.selected, r.offset, r.scroll = nil, 0, "", 0, 0
	}
	r.cancel, r.loading, r.err, r.sources = cancel, true, "", nil
	r.query, r.categories, r.detail, r.confirm = text, categories, false, nil
	r.title = fmt.Sprintf("Search %q", text)
	if len(categories) > 0 {
		names := make([]string, len(categories))
		for i, category := range categories {
			names[i] = categoryNames[category]
		}
		r.title = "Latest " + strings.Join(names, ", ")
	}
	m.screen = screenResults
	return m, discoverCmd(ctx, m.svc.Catalog, r.request, text, categories)
}

func (m App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	next.settle()
	return next, cmd
}

// settle clamps scroll positions and list offsets by laying out the visible
// screen, so the model, not a View copy, keeps them.
func (m *App) settle() {
	height := m.bodyHeight()
	switch m.screen {
	case screenResults:
		m.resultsBody(height)
	case screenDownloads:
		m.downloadsLines(m.width, height)
	}
}

func (m App) update(msg tea.Msg) (App, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		cmd := m.transmitCover()
		return m, cmd
	case homeMsg:
		m.home.newCounts, m.home.sources = msg.newCounts, msg.sources
	case discoveryMsg:
		if msg.request != m.results.request {
			return m, nil
		}
		m.results.setEntries(msg.discovery.Entries, msg.done)
		m.results.sources = msg.discovery.Sources
		var next tea.Cmd
		if msg.done {
			m.results.loading = false
			if msg.err != nil && len(m.results.entries) == 0 {
				m.results.err = catalog.CleanText(msg.err.Error(), 200)
			}
			next = homeCmd(m.ctx, m.svc.Catalog)
		} else if msg.next != nil {
			next = waitDiscovery(msg.next)
		}
		m, cover := m.scheduleCover()
		return m, tea.Batch(next, cover)
	case openedMsg:
		if m.results.opening == msg.key {
			m.results.opening = ""
		}
		if msg.err != nil {
			return m.notify("Details unavailable: " + msg.err.Error())
		}
		if msg.entry.DetailsFetchedAt == nil {
			now := time.Now()
			msg.entry.DetailsFetchedAt = &now
		}
		m.results.replace(msg.entry)
		m, cover := m.scheduleCover()
		return m, tea.Batch(cover, homeCmd(m.ctx, m.svc.Catalog))
	case openedURLMsg:
		if msg.err != nil {
			return m.notify(msg.err.Error())
		}
	case coverDueMsg:
		cmd := m.fetchCover(msg.key)
		return m, cmd
	case coverMsg:
		r := &m.results
		if msg.err != nil || msg.img == nil {
			if r.fetches == nil {
				r.fetches = map[string]bool{}
			}
			r.fetches[msg.key] = false
			return m, nil
		}
		delete(r.fetches, msg.key)
		if e, ok := r.current(); msg.key != r.coverWant || !ok || e.Key() != msg.key {
			return m, nil
		}
		r.cover = coverState{key: msg.key, img: msg.img}
		cmd := m.transmitCover()
		return m, cmd
	case statusMsg:
		return m.statusKnown(msg)
	case grabStepMsg:
		m = m.editGrab(msg.key, func(g *grabJob) { g.steps = grab.Merge(g.steps, msg.step) })
		return m, waitGrab(msg.next)
	case spinMsg:
		return m.spun()
	case submittedMsg:
		return m.submitted(msg)
	case queueMsg:
		if msg.scope == m.queueScope {
			return m.queueUpdated(msg.snapshot)
		}
	case queueTickMsg:
		if msg.generation == m.pollGeneration {
			return m.poll()
		}
	case controlMsg:
		return m.controlled(msg)
	case toastExpiredMsg:
		if msg.id == m.toastID {
			m.toast = ""
		}
	case probeDoneMsg, importDoneMsg:
		var cmd tea.Cmd
		m.settings, cmd = m.settings.update(msg, m.svc)
		return m, cmd
	case settingsSavedMsg:
		m.settings, _ = m.settings.update(msg, m.svc)
		if msg.err != nil {
			return m, nil // the model already shows the save error
		}
		return m.applied(msg.cfg)
	case tea.PasteMsg:
		switch {
		case m.screen == screenSettings:
			m.settings, _ = m.settings.update(msg, m.svc)
		case m.editing || (m.screen == screenHome && m.home.focus == focusSearch):
			m.addInput(msg.Content)
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// addInput appends typed or pasted text to the search box as one line,
// capped at 120 cells.
func (m *App) addInput(text string) {
	m.input = terminal.Truncate(m.input+oneLine.Replace(catalog.Printable(text)), 120, "")
}

// quit ends the program. The caller also frees the Kitty cover after Run
// returns, so a signal exit frees it too.
func (m App) quit() (App, tea.Cmd) {
	if m.results.cancel != nil {
		m.results.cancel()
	}
	if m.svc.Kitty {
		// Terminals may keep images per screen: free it on this one too.
		return m, tea.Sequence(tea.Raw(cover.Delete(CoverID)), tea.Quit)
	}
	return m, tea.Quit
}

// askQuit quits, or asks first while the Settings draft is dirty or a
// submission is in flight. Ctrl+C is the only way out that never asks.
func (m App) askQuit() (App, tea.Cmd) {
	if m.settings.dirty() {
		m.discarding = true
		return m, nil
	}
	if len(m.results.submitting) > 0 {
		m.quitting = true
		return m, nil
	}
	return m.quit()
}

func (m App) key(msg tea.KeyPressMsg) (App, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m.quit()
	}
	if m.quitting {
		m.quitting = false
		if key == "y" {
			return m.quit()
		}
		return m, nil
	}
	if m.discarding {
		m.discarding = false
		if key == "y" {
			return m.quit()
		}
		if !slices.Contains(fKeys, key) {
			return m, nil
		}
		// F-keys still switch screens; the prompt simply drops.
	}
	if m.screen == screenHome && !slices.Contains(fKeys, key) {
		return m.updateHome(msg)
	}
	if m.editing {
		switch key {
		case "esc":
			m.editing = false
		case "enter":
			m.editing = false
			if text := strings.TrimSpace(m.input); text != "" {
				return m.discover(text, nil)
			}
		case "backspace":
			if r := []rune(m.input); len(r) > 0 {
				m.input = string(r[:len(r)-1])
			}
		case "tab", "shift+tab":
		default:
			m.addInput(msg.Text)
		}
		return m, nil
	}
	if m.screen == screenSettings {
		if !slices.Contains(fKeys, key) {
			// The settings model owns everything else: Tab and Shift+Tab
			// move between its panes, like Results.
			return m.updateSettings(msg)
		}
		// F1–F5 always switch screens; leaving closes an open editor with
		// its buffer kept in the draft, disarms a capture and cancels a
		// prompt unanswered.
		m.settings = m.settings.detached()
	}
	switch {
	case slices.Contains(tabKeys, key) && (m.screen != screenResults || slices.Contains(fKeys, key)):
		// Leaving a screen cancels its pending prompt; it never confirms one.
		m.results.confirm, m.downloads.confirm, m.downloads.target = nil, "", ""
	case m.screen == screenResults && m.results.confirm != nil:
		return m.answerDownload(key)
	case m.screen == screenDownloads && m.downloads.confirm != "":
		return m.answerControl(key)
	}
	switch key {
	case "f1", "f2", "f3", "f4", "f5":
		return m.show(slices.Index(tabKeys, key))
	case "tab", "shift+tab":
		if m.screen == screenResults {
			// Tab moves focus between the list and details panels.
			m.results.detail = !m.results.detail
			return m, nil
		}
		if key == "tab" {
			return m.show((m.screen + 1) % len(tabs))
		}
		return m.show((m.screen + len(tabs) - 1) % len(tabs))
	}
	switch m.keys.action(key) {
	case "quit":
		return m.askQuit()
	case "search":
		if m.screen != screenResults {
			m.home.focus = focusSearch
			return m.show(screenHome)
		}
		m.editing, m.input = true, ""
		return m, nil
	}
	switch m.screen {
	case screenHome:
		return m.updateHome(msg)
	case screenResults:
		return m.updateResults(msg)
	case screenDownloads:
		return m.updateDownloads(msg)
	}
	if key == "esc" {
		m.screen = screenHome
	}
	return m, nil
}

// updateSettings gives a key to the settings model: it navigates, edits and
// saves. At rest, its quit key leaves (asking first when the draft is dirty)
// and esc goes Home; a prompt or an open editor keeps them.
func (m App) updateSettings(msg tea.KeyPressMsg) (App, tea.Cmd) {
	s := m.settings
	if s.editing == nil && s.confirming == confirmNone && s.capture == nil && s.imp == nil {
		switch {
		case m.keys.action(msg.String()) == "quit":
			return m.askQuit()
		case msg.String() == "esc" && !s.consumesEsc():
			m.screen = screenHome
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.settings, cmd = s.update(msg, m.svc)
	return m, cmd
}

// applied adopts a saved config: it rebuilds the services around it and
// repaints the screen. A failed rebuild keeps the running services as they
// were and says so — the file on disk already holds the new config, so the
// toast must not read like the save failed. Rebuild errors never carry
// secrets.
func (m App) applied(cfg *config.Config) (App, tea.Cmd) {
	if m.svc.Rebuild == nil {
		m.config = cfg
		m.settings.welcome = ""
		return m.notify("Settings saved")
	}
	out, err := m.svc.Rebuild(m.ctx, cfg)
	if err != nil {
		return m.notify("Saved; services not rebuilt: " + err.Error())
	}
	if m.results.cancel != nil {
		m.results.cancel()
		m.results.loading = false
	}
	// The cancelled search may still have a message in flight; bumping the
	// request id makes the results model drop it.
	m.results.request++
	// The settings seams are not rebuilt from the config: a Services that
	// omits one keeps the old one. Kitty comes from the new config.
	if out.Covers == nil {
		out.Covers = m.svc.Covers
	}
	if out.Open == nil {
		out.Open = m.svc.Open
	}
	if out.Probe == nil {
		out.Probe = m.svc.Probe
	}
	if out.Save == nil {
		out.Save = m.svc.Save
	}
	if out.Import == nil {
		out.Import = m.svc.Import
	}
	if out.Rebuild == nil {
		out.Rebuild = m.svc.Rebuild
	}
	queueChanged := false
	for _, name := range []string{"qbittorrent", "sabnzbd", "audiobookshelf"} {
		if serviceSnapshot(m.config, name) != serviceSnapshot(cfg, name) {
			queueChanged = true
			break
		}
	}
	m.svc = out
	m.config = cfg
	m.settings.welcome = ""
	// Sources carry their own colours, and the bound keys may have moved.
	m.pal = themePalette(cfg, out.Sources)
	m.keys = newBindings(cfg.Keys)
	m, toast := m.notify("Settings saved")
	if queueChanged {
		m.queueScope++
		m.pollGeneration++
		m.polling = false
		m.downloads = downloadsModel{backend: m.downloads.backend, state: m.downloads.state}
		m, poll := m.poll()
		return m, tea.Batch(toast, poll)
	}
	return m, toast
}

// show switches to screen and starts what it needs.
func (m App) show(screen int) (App, tea.Cmd) {
	m.screen = screen
	switch screen {
	case screenHome:
		m.editing = false
		return m, homeCmd(m.ctx, m.svc.Catalog)
	case screenResults:
		cmd := m.transmitCover()
		return m, cmd
	case screenDownloads:
		return m.poll()
	}
	return m, nil
}

func splitLines(s string) []string { return strings.Split(s, "\n") }

// hints lists the screen's keys by priority and keeps the whole ones that fit.
func (m App) hints() string {
	var keys []string
	e, hasEntry := m.results.current()
	cover := hasEntry && e.CoverURL != ""
	switch {
	case m.editing:
		keys = []string{"enter search", "esc cancel"}
	case m.screen == screenHome && m.home.focus == focusSearch:
		keys = []string{"type to search", "enter go", "tab next", "↓ categories", "ctrl+c quit"}
	case m.screen == screenHome && m.home.focus < focusSearchButton:
		keys = []string{"space tick", "enter browse", "tab next", m.keys.hint("search", "search"), m.keys.hint("quit", "quit")}
	case m.screen == screenHome:
		keys = []string{"enter go", "tab next", m.keys.hint("search", "search"), m.keys.hint("quit", "quit")}
	case m.screen == screenResults && m.results.detail:
		keys = []string{"↑↓ scroll", m.keys.hint("download", "download"), "esc back", m.keys.hint("open_source", "source")}
		if cover {
			keys = append(keys, m.keys.hint("open_cover", "cover"))
		}
		keys = append(keys, "tab list")
	case m.screen == screenResults:
		keys = []string{"↑↓ move", "enter details", m.keys.hint("download", "download"), m.keys.hint("search", "search"), "esc home", m.keys.hint("refresh", "refresh"), m.keys.hint("open_source", "source")}
		if cover {
			keys = append(keys, m.keys.hint("open_cover", "cover"))
		}
		keys = append(keys, "tab details")
	case m.screen == screenDownloads:
		keys = []string{"↑↓ move", m.keys.hint("pause", "pause"), m.keys.hint("resume", "resume"), "esc home", m.keys.hint("filter_backend", "backend"), m.keys.hint("filter_state", "state"), m.keys.hint("refresh", "refresh")}
	default:
		keys = []string{"esc home", m.keys.hint("quit", "quit")}
	}
	var shown []string
	for _, k := range keys {
		if cells(strings.Join(append(shown, k), "  ")) <= m.width {
			shown = append(shown, k)
		}
	}
	return strings.Join(shown, "  ")
}

// footer is the status area under the body, with the grab line above it on
// every screen while a download is being sent or followed.
func (m App) footer() []string {
	lines := m.statusLines()
	if line := m.grabLine(m.width); line != "" {
		lines = append([]string{line}, lines...)
	}
	return lines
}

// statusLines is a prompt of up to three lines, a toast or the
// hint line.
func (m App) statusLines() []string {
	st := m.style()
	var lines []string
	switch {
	case m.quitting:
		lines = append(wrap("A download is still being sent and may be left unresolved.", m.width), "Quit anyway? y quit · any other key cancels")
	case m.discarding:
		lines = []string{"Discard unsaved settings? y/n"}
	case m.screen == screenResults && m.results.confirm != nil:
		lines = m.confirmPrompt()
	case m.screen == screenDownloads && m.downloads.confirm != "":
		item, _ := m.downloads.targetItem()
		action := m.downloads.confirm
		lines = prompt(m.width, strings.ToUpper(action[:1])+action[1:], item.Title, "on "+m.displayName(item.Backend), "y "+action+" · any other key cancels")
	case m.toast != "":
		return []string{st.accent(m.toast)}
	case m.screen == screenSettings:
		return []string{st.dim(m.settings.hints())}
	case m.screen == screenHome:
		return []string{center(st.dim(m.hints()), m.width)}
	default:
		return []string{st.dim(m.hints())}
	}
	if len(lines) > 3 {
		// The question and the keys always show; the note gives way.
		note := terminal.Truncate(strings.Join(lines[1:len(lines)-1], " "), m.width, "…")
		lines = []string{lines[0], note, lines[len(lines)-1]}
	}
	for i := range lines {
		lines[i] = st.warn(lines[i])
	}
	return lines
}

// prompt asks about title on one line, truncating only the title, and puts
// each note on the lines below.
func prompt(width int, verb, title, target string, notes ...string) []string {
	room := max(width-cells(verb+` "" `+target+"?"), 1)
	lines := []string{fmt.Sprintf(`%s "%s" %s?`, verb, terminal.Truncate(title, room, "…"), target)}
	for _, note := range notes {
		lines = append(lines, wrap(note, width)...)
	}
	return lines
}

func (m App) bodyHeight() int { return max(m.height-1-len(m.footer()), 1) }

func (m App) View() tea.View {
	st := m.style()
	items := tabs
	for i := range items {
		if i == m.screen {
			if m.noColor {
				items[i] = "[" + items[i] + "]"
			} else {
				items[i] = st.accent(items[i])
			}
		} else {
			items[i] = st.dim(items[i])
		}
	}
	bar := strings.Join(items[:], "  ")
	if cells(bar) > m.width {
		bar = strings.Join(items[:], " ")
	}

	foot := m.footer()
	height := max(m.height-1-len(foot), 1)
	var body []string
	switch m.screen {
	case screenHome:
		body = m.homeLines(m.width, height)
	case screenResults:
		body = m.resultsBody(height)
	case screenDownloads:
		body = m.downloadsLines(m.width, height)
	case screenSources:
		body = m.sourcesLines()
	case screenSettings:
		body = m.settings.view(m.width, height, st)
	}

	lines := []string{bar}
	for i := range height {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		lines = append(lines, line)
	}
	lines = append(lines, foot...)
	lines = lines[:min(len(lines), max(m.height, 1))]
	for i := range lines {
		lines[i] = terminal.Truncate(lines[i], max(m.width, 0), "")
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

// resultsBody draws the list and details panels side by side, or the focused
// one alone on a narrow terminal, under the search box while editing.
func (m *App) resultsBody(height int) []string {
	r := &m.results
	st := m.style()
	var out []string
	if m.editing {
		out = m.searchBox(m.width, true)
		height = max(height-len(out), 3)
	}
	details := func(width int) []string {
		lines := m.detailLines(width-4, height-2)
		for i := range lines {
			lines[i] = " " + lines[i]
		}
		return lines
	}
	// The search box holds focus while editing.
	listFocus, detailFocus := !m.editing && !r.detail, !m.editing && r.detail
	if !m.wideLayout() {
		if r.detail {
			return append(out, st.panel(m.detailTitle(), details(m.width), m.width, height, detailFocus, st.p.details)...)
		}
		return append(out, st.panel(r.heading(), m.listLines(m.width-2, height-2), m.width, height, listFocus, st.p.list)...)
	}
	listWidth := m.listWidth()
	left := st.panel(r.heading(), m.listLines(listWidth-2, height-2), listWidth, height, listFocus, st.p.list)
	right := st.panel(m.detailTitle(), details(m.width-listWidth-1), m.width-listWidth-1, height, detailFocus, st.p.details)
	for i := range left {
		out = append(out, left[i]+" "+right[i])
	}
	return out
}

// sourcesLines shows each configured service with its last known state, one
// line each, so the screen fits short terminals.
func (m App) sourcesLines() []string {
	st := m.style()
	c := m.config
	row := func(name string, configured bool, state, detail string) string {
		switch {
		case !configured:
			state = st.dim("not configured")
		case state == "":
			state = st.dim("not checked yet")
		}
		if detail != "" && configured {
			state += st.dim(" · " + detail)
		}
		return "  " + fit(m.displayName(name), 15) + state
	}
	source := func(name string) string {
		status, ok := m.home.sources[name]
		switch {
		case !ok:
			return ""
		case status.Error != "":
			return st.bad(status.Error)
		}
		return st.good("ok")
	}
	backend := func(name string) string {
		if err := m.downloads.snapshot.BackendError[name]; err != "" {
			return st.bad("offline: " + err)
		}
		if _, ok := m.downloads.snapshot.Observed[name]; ok {
			return st.good("ok")
		}
		return ""
	}
	library := ""
	switch {
	case m.downloads.snapshot.LibraryError != "":
		library = st.bad(m.downloads.snapshot.LibraryError)
	case m.downloads.loaded:
		library = st.good("ok")
	}
	covers := "URL fallback"
	if m.svc.Kitty {
		covers = "inline (Kitty)"
	}
	lines := []string{
		st.accent("Sources"),
		row("audiobookbay", c.BayURL != "", source("audiobookbay"), ""),
		row("abooklink", c.AbookEnabled(), source("abooklink"), ""),
		row("nzbking", c.NZBKingEnabled(), "", "finds abook.link posts first"),
		row("easynews", c.EasyNewsEnabled(), "", "finds older abook.link posts"),
	}
	if len(c.Indexers) > 0 {
		lines = append(lines, st.accent("Indexers"))
		for _, ix := range c.Indexers {
			lines = append(lines, row(ix.Name, ix.URL != "", source(ix.Name), "search only"))
		}
	}
	return append(lines,
		st.accent("Downloaders"),
		row("qbittorrent", c.QBittorrentURL != "", backend("qbittorrent"), "category "+c.QBittorrentCategory),
		row("sabnzbd", c.SABnzbdURL != "", backend("sabnzbd"), "category "+c.SABnzbdCategory),
		st.accent("Library"),
		row("Audiobookshelf", c.AudiobookshelfURL != "", library, ""),
		st.accent("Covers")+"  "+covers+st.dim(fmt.Sprintf(" · protocol %s", c.CoverProtocol)),
	)
}
