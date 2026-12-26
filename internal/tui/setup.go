package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	terminal "github.com/charmbracelet/x/ansi"

	"github.com/Nomadcxx/yorkie/internal/config"
)

// setupTitle is the one line `yorkie setup` puts above the settings panes.
const setupTitle = "Yorkie setup"

// setupModel is the settings-only screen `yorkie setup` runs: the same form,
// probe and save seams as the F5 tab, but no tabs and no other services, so
// it starts on a machine with no database and no sources yet.
type setupModel struct {
	cfg      *config.Config
	svc      Services
	settings settingsModel
	keys     bindings

	width, height int
	noColor       bool
	pal           palette

	// saved says a save went through, which is what a first run must do to
	// end in success.
	saved bool
	// discarding holds a quit that waits for y while the draft is dirty.
	discarding bool
}

// NewSetup returns the setup screen for a configuration. Like the F5 tab of
// a fresh App, a config that is not on disk yet starts with the first-run
// note. Only svc.Probe, svc.Save and svc.Import are used; Rebuild never is.
func NewSetup(cfg *config.Config, noColor bool, svc Services) tea.Model {
	if cfg == nil {
		cfg = config.Default()
	}
	m := setupModel{
		cfg:      cfg,
		svc:      svc,
		settings: newSettings(cfg),
		keys:     newBindings(cfg.Keys),
		width:    80,
		height:   24,
		noColor:  noColor,
		pal:      themePalette(cfg, svc.Sources),
	}
	m.settings.listFocus = true
	if !cfg.Exists {
		m.settings.welcome = firstRunWelcome
	}
	return m
}

func (m setupModel) Init() tea.Cmd { return nil }

func (m setupModel) style() style { return style{noColor: m.noColor, p: m.pal} }

func (m setupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case settingsSavedMsg:
		var cmd tea.Cmd
		m.settings, cmd = m.settings.update(msg, m.svc)
		if msg.err != nil {
			return m, cmd // the model already shows the save error
		}
		m.saved = true
		m.settings.welcome = ""
		// Colours and keys come from what was just written.
		m.cfg = msg.cfg
		m.pal = themePalette(msg.cfg, m.svc.Sources)
		m.keys = newBindings(msg.cfg.Keys)
	case tea.KeyPressMsg:
		return m.key(msg)
	default:
		// Everything else the settings model answers — service tests and
		// import offers included — goes straight to it.
		var cmd tea.Cmd
		m.settings, cmd = m.settings.update(msg, m.svc)
		return m, cmd
	}
	return m, nil
}

// key answers quit and Ctrl+C at the screen level and gives everything else
// to the settings model. At rest the quit key leaves, asking first when the
// draft is dirty; an open editor, capture or prompt keeps them.
func (m setupModel) key(msg tea.KeyPressMsg) (setupModel, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m, tea.Quit
	}
	if m.discarding {
		m.discarding = false
		if key == "y" {
			return m, tea.Quit
		}
		return m, nil
	}
	if m.settings.editing == nil && m.settings.confirming == confirmNone && m.settings.capture == nil &&
		m.settings.imp == nil && m.keys.action(key) == "quit" {
		if m.settings.dirty() {
			m.discarding = true
			return m, nil
		}
		return m, tea.Quit
	}
	var cmd tea.Cmd
	m.settings, cmd = m.settings.update(msg, m.svc)
	return m, cmd
}

// ExitCode is the status `yorkie setup` leaves with: a first run that never
// saved is a failure, so scripts can tell it from a finished setup.
func (m setupModel) ExitCode() int {
	if m.saved || (m.cfg != nil && m.cfg.Exists) {
		return 0
	}
	return 1
}

func (m setupModel) View() tea.View {
	st := m.style()
	foot := []string{st.dim(m.settings.hints())}
	if m.discarding {
		foot = []string{st.warn("Discard unsaved settings? y/n")}
	}
	height := max(m.height-1-len(foot), 1)
	body := m.settings.view(m.width, height, st)
	lines := []string{st.accent(setupTitle)}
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
