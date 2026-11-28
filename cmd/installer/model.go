// Package main implements the guided installer, a small Bubble Tea program
// that installs, updates, or removes Yorkie and explains each step.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	terminal "github.com/charmbracelet/x/ansi"

	"github.com/Nomadcxx/yorkie/internal/ansi"
	"github.com/Nomadcxx/yorkie/internal/install"
)

// The palette mirrors the Yorkie defaults as truecolour SGR bodies, so the
// installer needs no styling library.
const (
	sgrAccent   = "38;2;95;215;215"
	sgrViolet   = "38;2;175;135;255"
	sgrGrey     = "38;2;138;138;138"
	sgrGood     = "38;2;175;215;175"
	sgrWarn     = "38;2;215;175;95"
	sgrBad      = "38;2;255;95;95"
	sgrSelected = "38;2;0;0;0;48;2;95;215;215"
)

// artWidth is the header block width plus a cell of margin on each side,
// the point below which internal/ansi falls back to the wordmark.
const artWidth = 61

// tickRate drives the header reveal and the running-task spinner.
const tickRate = 50 * time.Millisecond

// taskNames are the install steps in the order they run.
var taskNames = []string{
	"Detect platform",
	"Check existing install",
	"Get Yorkie",
	"Install binary",
	"Check PATH",
	"Create folders",
	"Migrate old .env",
	"Optional checks",
}

// questions are the uninstall prompts, answered yes or no in order.
var questions = []string{
	"Remove your configuration? It holds your passwords and API keys.",
	"Remove the database? It holds your history and downloaded marks.",
	"Remove the cover cache.",
}

// spinners animate the running task while its command is in flight.
var spinners = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// steps are the outside world as function fields so tests can watch the
// model call them in order. They match the internal/install signatures.
type steps struct {
	detect        func(getenv func(string) string, goos, goarch string) install.Platform
	findExisting  func(lookPath func(string) (string, error), run func(string, ...string) ([]byte, error)) (install.Existing, bool)
	build         func(ctx context.Context, repo, out, version string) error
	installBinary func(src, dest string) error
	createDirs    func(config, data, cache string) error
	uninstall     func(binary string, removeConfig, removeData, removeCache bool, config, data, cache string) error
	run           func(ctx context.Context, name string, args ...string) ([]byte, error)
	lookup        func(name string) (string, error)
	stat          func(name string) (os.FileInfo, error)
}

// dirs are the three folders the installer owns, from config.Dirs.
type dirs struct{ config, data, cache string }

// options configure a new installer run.
type options struct {
	ctx     context.Context
	from    string // directory holding the bundled yorkie
	source  string // checkout to build from, empty when using the bundle
	version string // release tag to stamp into a source build
	dirs    dirs
	noColor bool
	seed    int64 // beams reveal randomness; zero means the wall clock
	exec    func(argv0 string, argv, envv []string) error
}

// screens are the pages the model walks through.
const (
	screenWelcome = iota
	screenPrefix
	screenTasks
	screenFinish
	screenQuestions
	screenResults
)

// task states.
const (
	taskPending = iota
	taskRunning
	taskDone
	taskFailed
	taskSkipped
)

type task struct {
	name   string
	status int
	note   string // short outcome shown next to a settled task
}

// probeMsg carries the welcome-menu reconnaissance.
type probeMsg struct {
	platform install.Platform
	existing install.Existing
	found    bool
	bundled  string
}

// stepMsg is the outcome of one task, produced by that task's command.
type stepMsg struct {
	index    int
	detail   string
	err      error
	skip     bool
	platform install.Platform
	existing install.Existing
	found    bool
	shadow   string
	src      string
	buildDir string
	needPath bool
	pathFile string
	pathLine string
}

// uninstallMsg reports the result of the uninstall command.
type uninstallMsg struct {
	err     error
	removed []string
}

// tickMsg is the animation clock.
type tickMsg struct{}

// installer is the Bubble Tea model: a menu, a prefix prompt, a task list,
// a finish screen, and the uninstall interview.
type installer struct {
	steps     steps
	ctx       context.Context
	runCtx    context.Context    // steps run under this cancelable child
	cancelRun context.CancelFunc // Ctrl+C uses it to end running children
	from      string
	source    string
	version   string
	dirs      dirs
	noColor   bool
	seed      int64
	exec      func(argv0 string, argv, envv []string) error

	width, height int
	logPath       string

	screen    int
	choice    int
	question  int
	prefix    string
	prefixErr string // inline refusal under the prompt: the folder must be absolute
	title     string
	startLine int // view row holding the prefix input, for the cursor

	platform    install.Platform
	existing    install.Existing
	hasExisting bool
	bundled     string

	tasks         []task
	running       int
	src           string
	buildDir      string
	frames        int
	beams         *beams
	failed        bool
	errText       string
	shadow        string
	needPath      bool
	pathFile      string
	pathLine      string
	binary        string // what the uninstall will remove
	binaryOutside bool   // m.binary sits outside home: never touch it
	noBinary      bool   // nothing exists at m.binary
	setup         bool   // exec intent honoured by main after the screen is back
	installed     bool   // the finish screen was reached
	logClosed     bool   // the cache may be gone: no log writes after it
	stopping      bool   // Ctrl+C waits for the running step to report
	answers       [3]bool
	removed       []string
	uninstallE    string
	exit          int
}

// newInstaller builds the model without touching the system; the probe in
// Init does that.
func newInstaller(s steps, o options) *installer {
	m := &installer{
		steps:   s,
		ctx:     o.ctx,
		from:    o.from,
		source:  o.source,
		version: o.version,
		dirs:    o.dirs,
		noColor: o.noColor,
		seed:    o.seed,
		exec:    o.exec,
		width:   80,
		height:  24,
		running: -1,
	}
	if m.ctx == nil {
		m.ctx = context.Background()
	}
	m.runCtx, m.cancelRun = context.WithCancel(m.ctx)
	if m.exec == nil {
		m.exec = syscall.Exec
	}
	if m.seed == 0 {
		m.seed = time.Now().UnixNano()
	}
	m.logPath = filepath.Join(m.dirs.cache, "install.log")
	m.newTasks()
	return m
}

// newTasks resets the task list to pending.
func (m *installer) newTasks() {
	m.tasks = make([]task, len(taskNames))
	for i, name := range taskNames {
		m.tasks[i] = task{name: name, status: taskPending}
	}
	m.running = -1
	m.failed = false
	m.errText = ""
}

// Init returns the welcome probe: platform, existing install, and the
// bundled version the Update label needs.
func (m *installer) Init() tea.Cmd {
	return func() tea.Msg {
		s := m.steps
		run := func(name string, args ...string) ([]byte, error) { return s.run(m.runCtx, name, args...) }
		platform := s.detect(os.Getenv, runtime.GOOS, runtime.GOARCH)
		existing, found := s.findExisting(s.lookup, run)
		bundled := "source"
		if m.source == "" {
			bundled = "unknown"
			if out, err := run(filepath.Join(m.from, "yorkie"), "--version"); err == nil {
				if v := parseBundled(out); v != "" {
					bundled = v
				}
			}
		}
		return probeMsg{platform: platform, existing: existing, found: found, bundled: bundled}
	}
}

// parseBundled pulls the version out of "yorkie 1.2.3" output.
func parseBundled(out []byte) string {
	for _, field := range strings.Fields(string(out)) {
		if field != "yorkie" {
			return field
		}
	}
	return ""
}

// Update moves the model along; the commands it returns do the blocking.
func (m *installer) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.beams != nil && (m.noColor || msg.Width < artWidth) {
			m.beams = nil // the header cannot hold the art any more
		}
		return m, nil
	case probeMsg:
		m.platform = msg.platform
		m.existing = msg.existing
		m.hasExisting = msg.found
		m.bundled = msg.bundled
		if !m.noColor && m.width >= artWidth {
			m.beams = newBeams(artRows(), m.width, m.seed)
			return m, m.tick()
		}
		return m, nil
	case tickMsg:
		if m.beams != nil && !m.beams.done() {
			m.beams.tick()
			if !m.beams.done() {
				return m, m.tick()
			}
			return m, nil
		}
		if m.running >= 0 {
			m.frames++
			return m, m.tick()
		}
		return m, nil
	case stepMsg:
		return m.step(msg)
	case uninstallMsg:
		m.logClosed = true // a removed cache folder must not come back via the log
		if msg.err != nil {
			m.exit = 1
			m.uninstallE = msg.err.Error()
		}
		m.removed = msg.removed
		m.screen = screenResults
		return m, nil
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// tick schedules the next animation frame.
func (m *installer) tick() tea.Cmd {
	return tea.Tick(tickRate, func(time.Time) tea.Msg { return tickMsg{} })
}

// key routes a key press to the current screen. A running header reveal
// swallows the first key: it jumps straight to the final frame.
func (m *installer) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.beams != nil && !m.beams.done() {
		m.beams.finish()
		return m, nil
	}
	switch m.screen {
	case screenWelcome:
		return m.welcomeKey(msg.String())
	case screenPrefix:
		return m.prefixKey(msg)
	case screenTasks:
		switch msg.String() {
		case "ctrl+c":
			m.exit = 1
			if m.running >= 0 && !m.stopping {
				// Raw mode turns Ctrl+C into a key, not a signal: cancel
				// the context so the child dies, then quit once the step
				// reports. Quitting earlier could orphan the process.
				m.stopping = true
				m.cancelRun()
				return m, nil
			}
			if m.stopping {
				return m, nil // already waiting for the step to return
			}
			m.dropBuildDir() // stop now, and leave no temp dir behind
			return m, tea.Quit
		case "q", "esc":
			if m.running >= 0 {
				return m, nil // quitting mid-task would leave half an install
			}
			return m, tea.Quit
		}
		return m, nil
	case screenFinish:
		return m.finishKey(msg.String())
	case screenQuestions:
		return m.questionKey(msg.String())
	case screenResults:
		return m, tea.Quit
	}
	return m, nil
}

// welcomeKey moves through the menu and picks an action.
func (m *installer) welcomeKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up", "k":
		m.choice = max(m.choice-1, 0)
	case "down", "j":
		m.choice = min(m.choice+1, len(m.items())-1)
	case "enter":
		switch m.items()[m.choice] {
		case itemUninstall:
			m.prefix = install.DefaultPrefix(m.platform)
			m.binary = m.uninstallTarget()
			m.binaryOutside = !m.binaryInHome()
			_, err := m.steps.stat(m.binary)
			m.noBinary = err != nil
			m.question = 0
			m.answers = [3]bool{}
			m.screen = screenQuestions
		default:
			if m.items()[m.choice] == itemUpdate {
				m.title = "Updating Yorkie"
			} else {
				m.title = "Installing Yorkie"
			}
			m.prefix = install.DefaultPrefix(m.platform)
			m.prefixErr = ""
			m.screen = screenPrefix
		}
	case "q", "esc", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

type item int

const (
	itemInstall item = iota
	itemUpdate
	itemUninstall
)

// items is the welcome menu: Update only when a yorkie is already found.
func (m *installer) items() []item {
	items := []item{itemInstall}
	if m.hasExisting {
		items = append(items, itemUpdate)
	}
	return append(items, itemUninstall)
}

// labels renders the menu items.
func (m *installer) labels() []string {
	labels := []string{"Install"}
	if m.hasExisting {
		installed := m.existing.Version
		if installed == "" {
			installed = "unknown"
		}
		labels = append(labels, fmt.Sprintf("Update (installed %s, bundled %s)", installed, m.bundled))
	}
	return append(labels, "Uninstall")
}

// prefixKey edits the install prefix; Enter starts the task list. A leading ~
// grows into the home directory; anything that is still not an absolute
// folder is refused with an inline message instead of installing under the
// working directory.
func (m *installer) prefixKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k := msg.String(); k {
	case "esc":
		m.screen = screenWelcome
	case "ctrl+c":
		return m, tea.Quit
	case "enter":
		prefix := strings.TrimSpace(m.prefix)
		if prefix == "" {
			prefix = install.DefaultPrefix(m.platform)
		}
		if m.platform.Home != "" && (prefix == "~" || strings.HasPrefix(prefix, "~/")) {
			prefix = filepath.Join(m.platform.Home, strings.TrimPrefix(prefix, "~"))
		}
		prefix = filepath.Clean(prefix)
		if !filepath.IsAbs(prefix) {
			m.prefixErr = "Use an absolute folder, like ~/.local/bin"
			return m, nil
		}
		m.prefixErr = ""
		m.prefix = prefix
		m.newTasks()
		m.screen = screenTasks
		return m, m.nextTask()
	case "backspace":
		m.prefixErr = ""
		r := []rune(m.prefix)
		if len(r) > 0 {
			m.prefix = string(r[:len(r)-1])
		}
	default:
		m.prefixErr = ""
		text := msg.Text
		if text == "" && unicode.IsPrint(rune(msg.Code)) {
			text = string(msg.Code)
		}
		for _, r := range text {
			if unicode.IsPrint(r) {
				m.prefix += string(r)
			}
		}
	}
	return m, nil
}

// finishKey offers to hand over to yorkie setup.
func (m *installer) finishKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "y", "Y":
		// Exec inside Update would run with raw mode and the alt screen
		// still held. Record the intent; main execs after quitting.
		m.setup = true
		return m, tea.Quit
	case "n", "N", "q", "esc", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

// questionKey walks the three uninstall prompts, then runs the removal.
func (m *installer) questionKey(k string) (tea.Model, tea.Cmd) {
	if m.question >= len(questions) {
		return m, nil // the removal is running: no input until it reports
	}
	switch k {
	case "y", "Y":
		m.answers[m.question] = true
	case "n", "N", "enter":
		m.answers[m.question] = false
	case "esc":
		m.screen = screenWelcome
		return m, nil
	case "q", "ctrl+c":
		return m, tea.Quit
	default:
		return m, nil
	}
	m.question++
	if m.question < len(questions) {
		return m, nil
	}
	return m, m.uninstallCmd()
}

// uninstallCmd removes the binary and whatever the user agreed to. The
// kept folders are never touched, so they never appear in the report.
func (m *installer) uninstallCmd() tea.Cmd {
	s, d, answers := m.steps, m.dirs, m.answers
	binary := m.binary
	if m.binaryOutside {
		binary = "" // an absent path is fine to Uninstall: it is left alone
	}
	return func() tea.Msg {
		// Log the outcome before the folders go: after a cache removal no
		// write may touch that path again.
		m.log("Uninstall: started")
		exists := func(p string) bool {
			_, err := s.stat(p)
			return err == nil
		}
		var removed []string
		if binary != "" && exists(binary) {
			removed = append(removed, binary)
		}
		for i, dir := range []string{d.config, d.data, d.cache} {
			if answers[i] && exists(dir) {
				removed = append(removed, dir)
			}
		}
		err := s.uninstall(binary, answers[0], answers[1], answers[2], d.config, d.data, d.cache)
		if !answers[2] {
			// The cache survives to hold the outcome; when it does not,
			// writing one would resurrect the folder the user just removed.
			if err != nil {
				m.log("Uninstall: failed: " + err.Error())
			} else {
				m.log("Uninstall: done")
			}
		}
		return uninstallMsg{err: err, removed: removed}
	}
}

// nextTask starts the first pending task, or lands on the finish screen
// when the list is complete.
func (m *installer) nextTask() tea.Cmd {
	m.running = -1
	for i := range m.tasks {
		if m.tasks[i].status == taskPending {
			m.tasks[i].status = taskRunning
			m.running = i
			return m.taskCmd(i)
		}
	}
	if m.screen != screenFinish {
		m.screen = screenFinish
		m.installed = true
	}
	return nil
}

// taskCmd runs one step off the model goroutine and reports back.
func (m *installer) taskCmd(index int) tea.Cmd {
	in := stepInput{
		ctx:      m.runCtx,
		src:      m.src,
		from:     m.from,
		source:   m.source,
		version:  m.version,
		prefix:   m.prefix,
		platform: m.platform,
		dirs:     m.dirs,
		pathEnv:  os.Getenv("PATH"),
	}
	return func() tea.Msg { return runStep(m.steps, index, in) }
}

// stepInput is everything a task may need, captured on the model goroutine.
type stepInput struct {
	ctx      context.Context
	src      string
	from     string
	source   string
	version  string
	prefix   string
	platform install.Platform
	dirs     dirs
	pathEnv  string
}

// runStep performs one install task. Tasks 0 and 1 re-check the system on
// purpose: the welcome probe runs early, and the install must use what is
// true at the moment it acts.
func runStep(s steps, index int, in stepInput) stepMsg {
	msg := stepMsg{index: index}
	switch index {
	case 0:
		msg.platform = s.detect(os.Getenv, runtime.GOOS, runtime.GOARCH)
		msg.detail = fmt.Sprintf("%s/%s · %s", msg.platform.OS, msg.platform.Arch, msg.platform.Shell)
	case 1:
		run := func(name string, args ...string) ([]byte, error) { return s.run(in.ctx, name, args...) }
		msg.existing, msg.found = s.findExisting(s.lookup, run)
		if !msg.found {
			msg.detail = "nothing installed yet"
			break
		}
		version := msg.existing.Version
		if version == "" {
			version = "unknown"
		}
		msg.detail = msg.existing.Path + " · " + version
		msg.shadow = install.Shadowing(msg.existing.Path, filepath.Join(in.prefix, "yorkie"), in.pathEnv)
		if msg.shadow != "" {
			msg.detail = msg.shadow
		}
	case 2:
		if in.source != "" {
			dir, err := os.MkdirTemp("", "yorkie-installer-*")
			if err != nil {
				msg.err = err
				break
			}
			out := filepath.Join(dir, "yorkie")
			if err := s.build(in.ctx, in.source, out, in.version); err != nil {
				os.RemoveAll(dir)
				msg.err = err
				break
			}
			msg.src, msg.buildDir, msg.detail = out, dir, "built from source"
			break
		}
		bundled := filepath.Join(in.from, "yorkie")
		if _, err := s.stat(bundled); err != nil {
			msg.err = fmt.Errorf("no yorkie in %s", in.from)
			break
		}
		msg.src, msg.detail = bundled, bundled
	case 3:
		dest := filepath.Join(in.prefix, "yorkie")
		if err := s.installBinary(in.src, dest); err != nil {
			msg.err = err
			break
		}
		msg.detail = dest
	case 4:
		if install.OnPath(in.prefix, in.pathEnv) {
			msg.detail = "on your PATH"
			break
		}
		msg.needPath = true
		msg.pathFile, msg.pathLine = install.PathLine(in.platform.Shell, in.prefix)
		msg.detail = "add it to your PATH"
	case 5:
		if err := s.createDirs(in.dirs.config, in.dirs.data, in.dirs.cache); err != nil {
			msg.err = err
			break
		}
		msg.detail = "config, data, cache"
	case 6:
		env := filepath.Join(in.dirs.config, ".env")
		toml := filepath.Join(in.dirs.config, "config.toml")
		if _, err := s.stat(env); err != nil {
			msg.skip, msg.detail = true, "no .env to migrate"
			break
		}
		if _, err := s.stat(toml); err == nil {
			msg.skip, msg.detail = true, "already migrated"
			break
		}
		if _, err := s.run(in.ctx, filepath.Join(in.prefix, "yorkie"), "--env-file", env, "migrate-env"); err != nil {
			msg.err = err
			break
		}
		msg.detail = "old values moved"
	case 7:
		parts := []string{}
		if _, err := s.lookup("xdg-open"); err == nil {
			parts = append(parts, "opener ready")
		} else if _, err := s.lookup("open"); err == nil {
			parts = append(parts, "opener ready")
		} else {
			parts = append(parts, "no opener found")
		}
		if os.Getenv("TERM_PROGRAM") == "kitty" || os.Getenv("KITTY_WINDOW_ID") != "" {
			parts = append(parts, "kitty overlay ready")
		}
		msg.detail = strings.Join(parts, " · ")
	}
	return msg
}

// step applies a task outcome, logs it, and starts the next task.
func (m *installer) step(msg stepMsg) (tea.Model, tea.Cmd) {
	t := &m.tasks[msg.index]
	m.running = -1
	switch {
	case msg.err != nil:
		t.status = taskFailed
		m.failed = true
		m.exit = 1
		m.errText = msg.err.Error()
		m.log(t.name + ": failed: " + msg.err.Error())
		if msg.index >= 3 {
			m.dropBuildDir() // the temp build is unusable after any later failure
		}
		if m.stopping {
			m.dropBuildDir() // Ctrl+C was waiting on this step: clean up and end
			return m, tea.Quit
		}
		return m, nil
	case msg.skip:
		t.status = taskSkipped
		m.log(t.name + ": skipped")
	default:
		t.status = taskDone
		m.log(t.name + ": done")
	}
	t.note = msg.detail
	switch msg.index {
	case 0:
		m.platform = msg.platform
	case 1:
		m.existing, m.hasExisting, m.shadow = msg.existing, msg.found, msg.shadow
	case 2:
		m.src, m.buildDir = msg.src, msg.buildDir
	case 3:
		m.dropBuildDir() // the temporary build output is spent
	case 4:
		m.needPath, m.pathFile, m.pathLine = msg.needPath, msg.pathFile, msg.pathLine
	}
	if m.stopping {
		m.dropBuildDir()
		return m, tea.Quit
	}
	return m, m.nextTask()
}

// log appends one outcome line to the install log, ignoring failures: the
// log must never break the install.
func (m *installer) log(line string) {
	if m.logClosed {
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.logPath), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(m.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

// ExitCode reports the status the program should exit with.
func (m *installer) ExitCode() int { return m.exit }

// sgr wraps text in an escape sequence unless colour is off.
func (m *installer) sgr(code, text string) string {
	if m.noColor {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (m *installer) accent(text string) string { return m.sgr(sgrAccent, text) }
func (m *installer) dim(text string) string    { return m.sgr(sgrGrey, text) }
func (m *installer) good(text string) string   { return m.sgr(sgrGood, text) }
func (m *installer) warn(text string) string   { return m.sgr(sgrWarn, text) }
func (m *installer) bad(text string) string    { return m.sgr(sgrBad, text) }

// View renders the current screen: the header block, then the page.
func (m *installer) View() tea.View {
	header := m.header()
	lines := make([]string, 0, len(header)+len(m.body())+1)
	lines = append(lines, header...)
	lines = append(lines, "")
	lines = append(lines, m.body()...)
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	wrapped := make([]string, 0, len(lines))
	for _, line := range lines {
		wrapped = append(wrapped, splitWide(line, m.width)...)
	}
	if len(wrapped) > m.height {
		wrapped = wrapped[:m.height]
	}
	v := tea.NewView(strings.Join(wrapped, "\n"))
	v.AltScreen = true
	if m.screen == screenPrefix {
		frags := splitWide("    "+m.prefix, m.width)
		v.Cursor = tea.NewCursor(terminal.StringWidth(frags[len(frags)-1]), m.startLine+len(frags)-1)
	}
	return v
}

// splitWide wraps a line that is wider than the terminal instead of
// cutting it, so long paths and export lines stay readable and copyable.
// Styled lines keep the old cut: wrapping them could leak the escape
// sequence across the break.
func splitWide(line string, width int) []string {
	if width <= 0 || terminal.StringWidth(line) <= width {
		return []string{line}
	}
	if strings.Contains(line, "\x1b[") {
		return []string{terminal.Truncate(line, width, "")}
	}
	return strings.Split(terminal.Wrap(line, width, " "), "\n")
}

// uninstallTarget is the binary the uninstall removes: what FindExisting
// located when something was found, else the default prefix path.
func (m *installer) uninstallTarget() string {
	if m.hasExisting && m.existing.Path != "" {
		return m.existing.Path
	}
	return filepath.Join(install.DefaultPrefix(m.platform), "yorkie")
}

// binaryInHome reports whether the uninstall may remove the target: a
// package manager's binary belongs to the package manager, not to us.
func (m *installer) binaryInHome() bool {
	home := filepath.Clean(m.platform.Home)
	if home == "" || home == string(filepath.Separator) {
		return false
	}
	return strings.HasPrefix(filepath.Clean(m.binary), home+string(filepath.Separator))
}

// dropBuildDir removes the temporary build directory if one is pending.
func (m *installer) dropBuildDir() {
	if m.buildDir != "" {
		os.RemoveAll(m.buildDir)
		m.buildDir = ""
	}
}

// header is the animated frame while it runs, then the static block.
func (m *installer) header() []string {
	if m.beams != nil {
		return strings.Split(m.beams.frame(), "\n")
	}
	return strings.Split(ansi.Header(m.width, m.noColor), "\n")
}

// body renders the page for the current screen.
func (m *installer) body() []string {
	switch m.screen {
	case screenWelcome:
		labels := m.labels()
		m.choice = min(m.choice, len(labels)-1)
		lines := []string{m.accent("Yorkie Installer"), m.dim("version " + m.version), ""}
		for i, label := range labels {
			cursor := "  "
			if i == m.choice {
				cursor = "▸ "
			}
			text := cursor + label
			if i == m.choice {
				text = m.sgr(sgrSelected, text)
			}
			lines = append(lines, text)
		}
		return append(lines, "", m.dim("↑↓ move · Enter choose · q quit"))
	case screenPrefix:
		lines := []string{
			m.accent("Where should Yorkie go?"),
			m.dim("The default is " + install.DefaultPrefix(m.platform) + "."),
			"",
			"    " + m.prefix,
			"",
		}
		m.startLine = len(m.header()) + 1 + 3
		if m.prefixErr != "" {
			lines = append(lines, m.bad(m.prefixErr), "")
		}
		return append(lines, m.dim("Enter continue · Esc back"))
	case screenTasks:
		lines := []string{m.accent(m.title), ""}
		for _, t := range m.tasks {
			lines = append(lines, m.taskLine(t))
		}
		if m.failed {
			lines = append(lines, "")
			for _, line := range wrapLines(m.errText, m.width, 4) {
				lines = append(lines, m.bad(line))
			}
			lines = append(lines, m.dim("Log: "+m.logPath))
		}
		return lines
	case screenFinish:
		// The finished checklist stays visible so the last screen can be
		// read after the list scrolls by.
		lines := make([]string, 0, len(m.tasks)+8)
		for _, t := range m.tasks {
			lines = append(lines, m.taskLine(t))
		}
		lines = append(lines, "")
		dest := filepath.Join(m.prefix, "yorkie")
		if line := "Yorkie is installed at " + dest; terminal.StringWidth(line) <= m.width {
			lines = append(lines, m.accent(line), "")
		} else {
			// The path must be readable in full, so it gets its own line.
			lines = append(lines, m.accent("Yorkie is installed at:"), dest, "")
		}
		if m.needPath {
			lines = append(lines,
				m.dim("Not on your PATH yet. Add this to "+m.pathFile+":"),
				"    "+m.pathLine,
				"",
			)
		}
		if m.shadow != "" {
			for _, line := range wrapLines(m.shadow, m.width, 2) {
				lines = append(lines, m.warn(line))
			}
			lines = append(lines, "")
		}
		return append(lines, "Run yorkie setup now? y/N")
	case screenQuestions:
		if m.question >= len(questions) {
			// The last answer is in; the removal is running. Never index
			// questions past its end.
			return []string{m.accent("Uninstalling Yorkie"), m.dim("Removing Yorkie…")}
		}
		context := "Remove " + m.binary + "?"
		switch {
		case m.binaryOutside:
			context = m.binary + " is outside your home folder; remove it with the tool that installed it"
		case m.noBinary:
			context = "No Yorkie binary found at " + m.binary
		}
		lines := []string{
			m.accent(fmt.Sprintf("Uninstalling Yorkie (%d of %d)", m.question+1, len(questions))),
		}
		// Style after splitting: one escape run must not cross a line.
		for _, frag := range splitWide(context, m.width) {
			lines = append(lines, m.dim(frag))
		}
		return append(lines,
			"",
			questions[m.question]+" y/N",
			"",
			m.dim("y yes · n/Enter no · Esc back"),
		)
	case screenResults:
		if m.uninstallE != "" {
			lines := []string{m.bad("The uninstall failed."), ""}
			for _, line := range wrapLines(m.uninstallE, m.width, 4) {
				lines = append(lines, m.bad(line))
			}
			return append(lines, m.dim("q quit"))
		}
		lines := []string{m.accent("Yorkie is uninstalled."), ""}
		if m.binaryOutside {
			lines = append(lines, "The binary was left in place: it sits outside your home folder.")
		}
		if m.noBinary && !m.binaryOutside && len(m.removed) == 0 {
			lines = append(lines, "Nothing was removed.")
		}
		for _, path := range m.removed {
			lines = append(lines, "Removed "+path)
		}
		if !m.noBinary && !m.binaryOutside && len(m.removed) == 0 {
			lines = append(lines, "The binary was already gone.")
		}
		return append(lines, "", m.dim("q quit"))
	}
	return nil
}

// taskLine renders one task with its status marker and note.
func (m *installer) taskLine(t task) string {
	switch t.status {
	case taskRunning:
		return m.accent(spinners[m.frames%len(spinners)] + " " + t.name)
	case taskDone:
		return m.good("✓ "+t.name) + m.dim("  · "+t.note)
	case taskFailed:
		return m.bad("✗ " + t.name)
	case taskSkipped:
		return m.dim("– " + t.name + "  · " + t.note)
	default:
		return m.dim("· " + t.name)
	}
}

// wrapLines breaks text to width and cuts it off after keep lines.
func wrapLines(text string, width, keep int) []string {
	lines := strings.Split(terminal.Wrap(text, max(20, width-2), ""), "\n")
	if len(lines) > keep {
		lines[keep-1] = terminal.Truncate(lines[keep-1], max(20, width-2), "…")
		lines = lines[:keep]
	}
	return lines
}
