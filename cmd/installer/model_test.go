package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/ansi"
	terminal "github.com/charmbracelet/x/ansi"

	"github.com/Nomadcxx/yorkie/internal/install"
)

// recorder collects the fake step names in the order the model calls them.
type recorder struct{ calls []string }

func (r *recorder) add(name string) { r.calls = append(r.calls, name) }

// happySteps is a fake steps set that succeeds at everything and writes no
// files. The platform's home is home, so the default prefix is deterministic.
func happySteps(r *recorder, home string) steps {
	return steps{
		detect: func(getenv func(string) string, goos, goarch string) install.Platform {
			r.add("detect")
			return install.Platform{OS: "linux", Arch: "arm64", Shell: "zsh", Home: home}
		},
		findExisting: func(lookPath func(string) (string, error), run func(string, ...string) ([]byte, error)) (install.Existing, bool) {
			r.add("find-existing")
			return install.Existing{}, false
		},
		build: func(ctx context.Context, repo, out, version string) error {
			r.add("build")
			return nil
		},
		installBinary: func(src, dest string) error {
			r.add("install-binary")
			return nil
		},
		createDirs: func(config, data, cache string) error {
			r.add("create-dirs")
			return nil
		},
		migrateConfig: func(string) error {
			r.add("migrate-config")
			return nil
		},
		uninstall: func(binary string, removeConfig, removeData, removeCache bool, config, data, cache string) error {
			r.add("uninstall")
			return nil
		},
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			r.add("run")
			return []byte("yorkie 1.4.0\n"), nil
		},
		lookup: func(name string) (string, error) {
			r.add("lookup")
			if name == "xdg-open" {
				return "/usr/bin/xdg-open", nil
			}
			return "", errors.New("not found")
		},
		stat: os.Stat,
	}
}

// testDirs are the three installer folders under a fresh temporary home.
func testDirs(t *testing.T) (dirs, string) {
	t.Helper()
	home := t.TempDir()
	return dirs{
		config: filepath.Join(home, ".config", "yorkie"),
		data:   filepath.Join(home, ".local", "share", "yorkie"),
		cache:  filepath.Join(home, ".cache", "yorkie"),
	}, home
}

// press builds a key message the way the TUI tests do: a special name or a
// single printable character.
func press(name string) tea.KeyPressMsg {
	switch name {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	r := []rune(name)[0]
	return tea.KeyPressMsg{Code: r, Text: name}
}

// send applies msg and runs the commands the model returns, stopping at the
// first tick or quit command so tests never sleep on the animation clock.
func send(t *testing.T, m *installer, msg tea.Msg) tea.Cmd {
	t.Helper()
	_, cmd := m.Update(msg)
	return sendCmd(t, m, cmd)
}

// sendCmd drains a command the model already returned.
func sendCmd(t *testing.T, m *installer, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	for cmd != nil {
		next := cmd()
		if _, ok := next.(tickMsg); ok {
			return cmd
		}
		if _, ok := next.(tea.QuitMsg); ok {
			return cmd
		}
		_, cmd = m.Update(next)
	}
	return nil
}

// startModel probes the system (synchronously, through the fakes) and sizes
// the window, leaving the model on the welcome menu.
func startModel(t *testing.T, m *installer) {
	t.Helper()
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init must return the welcome probe command")
	}
	msg := cmd()
	if _, ok := msg.(probeMsg); !ok {
		t.Fatalf("the welcome probe returns %T, want probeMsg", msg)
	}
	send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	send(t, m, msg)
}

// plain is the current view with every escape sequence removed.
func plain(m *installer) []string {
	lines := strings.Split(m.View().Content, "\n")
	for i, l := range lines {
		lines[i] = terminal.Strip(l)
	}
	return lines
}

// shows reports whether the plain view holds text wherever the installer
// wrapped it: long temporary paths wrap, notably on Windows.
func shows(view, text string) bool {
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	return strings.Contains(squash(view), squash(text))
}

// startInstall drives welcome and the prefix screen into the task list.
func startInstall(t *testing.T, m *installer) {
	t.Helper()
	send(t, m, press("enter")) // Install
	send(t, m, press("enter")) // keep the default prefix
}

func TestWelcomeOffersUpdateOnlyWhenInstalled(t *testing.T) {
	d, home := testDirs(t)
	r := &recorder{}
	s := happySteps(r, home)
	s.findExisting = func(func(string) (string, error), func(string, ...string) ([]byte, error)) (install.Existing, bool) {
		r.add("find-existing")
		return install.Existing{Path: "/usr/bin/yorkie", Version: "1.2.3"}, true
	}
	m := newInstaller(s, options{from: filepath.Join(home, "bundle"), dirs: d, version: "1.4.0", noColor: true})
	startModel(t, m)
	view := strings.Join(plain(m), "\n")
	if !strings.Contains(view, "Update (installed 1.2.3, bundled 1.4.0)") {
		t.Errorf("menu without the Update item:\n%s", view)
	}

	r2 := &recorder{}
	m2 := newInstaller(happySteps(r2, home), options{from: filepath.Join(home, "bundle"), dirs: d, version: "1.4.0", noColor: true})
	startModel(t, m2)
	view = strings.Join(plain(m2), "\n")
	if strings.Contains(view, "Update") {
		t.Errorf("menu offers Update without an installed Yorkie:\n%s", view)
	}
}

func TestInstallRunsTasksInOrder(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	d, home := testDirs(t)
	if err := os.MkdirAll(d.config, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.config, ".env"), []byte("PLACEHOLDER=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &recorder{}
	m := newInstaller(happySteps(r, home), options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	r.calls = nil
	startInstall(t, m)

	want := []string{"detect", "find-existing", "build", "install-binary", "create-dirs", "migrate-config", "lookup"}
	if !slices.Equal(r.calls, want) {
		t.Errorf("task calls %v, want %v", r.calls, want)
	}
	view := strings.Join(plain(m), "\n")
	// The eight steps render in the brief's order.
	pos := -1
	for _, name := range taskNames {
		i := strings.Index(view, name)
		if i < 0 {
			t.Fatalf("task %q missing from:\n%s", name, view)
		}
		if i <= pos {
			t.Fatalf("task %q out of order in:\n%s", name, view)
		}
		pos = i
	}
	dest := filepath.Join(home, ".local", "bin", install.Binary)
	if !strings.Contains(view, "Yorkie is installed at") || !shows(view, dest) {
		t.Errorf("no finish line with the full path in:\n%s", view)
	}
	// Answering n to setup quits with status 0.
	cmd := send(t, m, press("n"))
	if cmd == nil {
		t.Fatal("n on the finish screen must quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("n on the finish screen must quit")
	}
	if m.ExitCode() != 0 {
		t.Errorf("ExitCode() = %d, want 0", m.ExitCode())
	}
}

// A page too tall to sit under the art keeps all of its text and shows the
// one-line title instead, as on a failure with long paths.
func TestTallPageDropsTheArt(t *testing.T) {
	d, home := testDirs(t)
	m := newInstaller(happySteps(&recorder{}, home), options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	if view := strings.Join(plain(m), "\n"); !strings.Contains(view, "█") {
		t.Fatalf("no art above a short page:\n%s", view)
	}
	m.screen, m.failed = screenTasks, true
	m.errText = strings.Repeat("a long path and its reason ", 12)
	m.logPath = "/" + strings.Repeat("deep/", 30) + "install.log"
	view := strings.Join(plain(m), "\n")
	if !shows(view, m.logPath) || strings.Contains(view, "█") || !strings.HasPrefix(view, ansi.Wordmark) {
		t.Fatalf("the art crowded out the log path:\n%s", view)
	}
	if n := len(plain(m)); n > m.height {
		t.Fatalf("%d lines on a %d-line terminal", n, m.height)
	}
}

func TestFailedTaskStopsAndShowsLog(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	d, home := testDirs(t)
	r := &recorder{}
	s := happySteps(r, home)
	s.installBinary = func(src, dest string) error {
		r.add("install-binary")
		return errors.New("replace " + dest + ": permission denied")
	}
	m := newInstaller(s, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	r.calls = nil
	startInstall(t, m)

	view := strings.Join(plain(m), "\n")
	if !strings.Contains(view, "✗ Install binary") {
		t.Errorf("failed task not marked:\n%s", view)
	}
	if !strings.Contains(view, "permission denied") {
		t.Errorf("error text missing:\n%s", view)
	}
	logPath := filepath.Join(d.cache, "install.log")
	if !shows(view, logPath) {
		t.Errorf("log path missing:\n%s", view)
	}
	for _, name := range taskNames[4:] {
		if !strings.Contains(view, "· "+name) {
			t.Errorf("task %q should still be pending:\n%s", name, view)
		}
	}
	if slices.Contains(r.calls, "create-dirs") {
		t.Errorf("tasks after the failure ran: %v", r.calls)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading the log: %v", err)
	}
	if !strings.Contains(string(log), "Install binary: failed") || !strings.Contains(string(log), "Detect platform: done") {
		t.Errorf("log holds no outcomes:\n%s", log)
	}
	cmd := send(t, m, press("q"))
	if cmd == nil {
		t.Fatal("q after a failure must quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("q after a failure must quit")
	}
	if m.ExitCode() != 1 {
		t.Errorf("ExitCode() = %d, want 1", m.ExitCode())
	}
}

func TestPrefixExpandsTildeAgainstHome(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	d, home := testDirs(t)
	r := &recorder{}
	s := happySteps(r, home)
	var dest string
	s.installBinary = func(src, dst string) error {
		r.add("install-binary")
		dest = dst
		return nil
	}
	m := newInstaller(s, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	r.calls = nil
	send(t, m, press("enter")) // Install
	for m.prefix != "" {
		send(t, m, press("backspace"))
	}
	for _, c := range []string{"~", "/", "b", "i", "n"} {
		send(t, m, press(c))
	}
	send(t, m, press("enter"))
	if want := filepath.Join(home, "bin"); m.prefix != want {
		t.Errorf("prefix = %q, want %q", m.prefix, want)
	}
	if want := filepath.Join(home, "bin", install.Binary); dest != want {
		t.Errorf("the binary landed at %q, want %q", dest, want)
	}
}

func TestPrefixRefusesRelativeFolders(t *testing.T) {
	d, home := testDirs(t)
	r := &recorder{}
	m := newInstaller(happySteps(r, home), options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	r.calls = nil
	send(t, m, press("enter")) // Install
	for m.prefix != "" {
		send(t, m, press("backspace"))
	}
	for _, c := range []string{"b", "i", "n"} {
		send(t, m, press(c))
	}
	send(t, m, press("enter"))
	if m.screen != screenPrefix {
		t.Fatalf("screen = %d after a relative prefix, want to stay on the prompt", m.screen)
	}
	view := strings.Join(plain(m), "\n")
	if !strings.Contains(view, "Use an absolute folder, like ~/.local/bin") {
		t.Errorf("no inline refusal in:\n%s", view)
	}
	if len(r.calls) != 0 {
		t.Errorf("tasks started with a relative prefix: %v", r.calls)
	}
	// Editing clears the message, and an empty input still takes the default.
	for _, c := range []string{"backspace", "backspace", "backspace"} {
		send(t, m, press(c))
	}
	if view := strings.Join(plain(m), "\n"); strings.Contains(view, "Use an absolute folder") {
		t.Errorf("the refusal outlived the edit:\n%s", view)
	}
	send(t, m, press("enter"))
	if m.screen == screenPrefix {
		t.Fatal("Enter on an empty prefix must accept the default")
	}
	if want := filepath.Join(home, ".local", "bin"); m.prefix != want {
		t.Errorf("prefix = %q, want %q", m.prefix, want)
	}
}

func TestUninstallDefaultsKeepEverything(t *testing.T) {
	d, home := testDirs(t)
	binary := filepath.Join(home, ".local", "bin", install.Binary)
	for _, dir := range []string{d.config, d.data, d.cache, filepath.Dir(binary)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(binary, []byte("binary\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{d.config, d.data, d.cache} {
		if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &recorder{}
	s := happySteps(r, home)
	s.uninstall = func(string, bool, bool, bool, string, string, string) error {
		r.add("uninstall")
		return install.Uninstall(binary, false, false, false, d.config, d.data, d.cache)
	}
	m := newInstaller(s, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	send(t, m, press("down")) // Uninstall is the second item without an existing install
	send(t, m, press("enter"))
	for range 3 {
		send(t, m, press("enter")) // Enter answers n
	}
	if _, err := os.Stat(binary); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the binary survived: %v", err)
	}
	for _, dir := range []string{d.config, d.data, d.cache} {
		if _, err := os.Stat(filepath.Join(dir, "keep")); err != nil {
			t.Errorf("folder %s was removed: %v", dir, err)
		}
	}
	view := strings.Join(plain(m), "\n")
	if !shows(view, binary) {
		t.Errorf("the removed binary is not shown:\n%s", view)
	}
	for _, dir := range []string{d.config, d.data, d.cache} {
		if strings.Contains(view, dir) {
			t.Errorf("a kept folder %s is reported as removed:\n%s", dir, view)
		}
	}
	log, err := os.ReadFile(filepath.Join(d.cache, "install.log"))
	if err != nil {
		t.Fatalf("reading the log: %v", err)
	}
	if !strings.Contains(string(log), "Uninstall") {
		t.Errorf("the uninstall is not logged:\n%s", log)
	}
}

func TestFinishRunsSetup(t *testing.T) {
	d, home := testDirs(t)
	var execCalls int
	r := &recorder{}
	m := newInstaller(happySteps(r, home), options{
		source: ".", dirs: d, version: "dev", noColor: true,
		exec: func(path string, args, env []string) error {
			execCalls++
			return nil
		},
	})
	startModel(t, m)
	startInstall(t, m)
	cmd := send(t, m, press("y"))
	// y records the intent and quits; the exec happens in main, after the
	// terminal is restored, never inside Update.
	if cmd == nil {
		t.Fatal("y on the finish screen must quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("y on the finish screen must quit")
	}
	if !m.setup {
		t.Error("y must record the setup intent")
	}
	if execCalls != 0 {
		t.Error("Update must not exec while the TUI holds the terminal")
	}
}

func TestSetupRunsAfterExit(t *testing.T) {
	d, home := testDirs(t)
	var argv0 string
	var argv []string
	r := &recorder{}
	m := newInstaller(happySteps(r, home), options{
		source: ".", dirs: d, version: "dev", noColor: true,
		exec: func(path string, args, env []string) error {
			argv0, argv = path, args
			return errors.New("exec failed")
		},
	})
	startModel(t, m)
	startInstall(t, m)
	send(t, m, press("y"))
	var stderr strings.Builder
	if code := postRun(m, io.Discard, &stderr); code != 1 {
		t.Errorf("postRun code %d, want 1 after a failed exec", code)
	}
	want := filepath.Join(home, ".local", "bin", install.Binary)
	if argv0 != want {
		t.Errorf("exec target %q, want %q", argv0, want)
	}
	if !slices.Equal(argv, []string{"yorkie", "setup"}) {
		t.Errorf("exec args %v, want [yorkie setup]", argv)
	}
	if !strings.Contains(stderr.String(), "exec failed") {
		t.Errorf("the exec error must reach stderr: %q", stderr.String())
	}
}

func TestRecapPrintsCopyableLines(t *testing.T) {
	usrBin := filepath.FromSlash("/usr/bin")
	t.Setenv("PATH", usrBin+string(filepath.ListSeparator)+filepath.FromSlash("/bin"))
	existing := filepath.Join(usrBin, install.Binary)
	d, home := testDirs(t)
	r := &recorder{}
	s := happySteps(r, home)
	s.findExisting = func(func(string) (string, error), func(string, ...string) ([]byte, error)) (install.Existing, bool) {
		r.add("find-existing")
		return install.Existing{Path: existing, Version: "1.2.3"}, true
	}
	m := newInstaller(s, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	startInstall(t, m)
	var stdout strings.Builder
	postRun(m, &stdout, io.Discard)
	out := stdout.String()
	dest := filepath.Join(home, ".local", "bin", install.Binary)
	// The install path, the PATH line with its file, and the shadowing
	// warning print verbatim so they can be copied out of the terminal.
	if !strings.Contains(out, dest) {
		t.Errorf("no install path in recap:\n%s", out)
	}
	if !strings.Contains(out, "~/.zshrc") || !strings.Contains(out, "export PATH=\""+filepath.Join(home, ".local", "bin")+":$PATH\"") {
		t.Errorf("the PATH line is not verbatim in recap:\n%s", out)
	}
	if !strings.Contains(out, existing) || !strings.Contains(out, "comes earlier") {
		t.Errorf("no shadowing warning in recap:\n%s", out)
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("the recap must be plain text: %q", out)
	}
	// A failed install recaps nothing.
	r2 := &recorder{}
	s2 := happySteps(r2, home)
	s2.installBinary = func(src, dest string) error {
		r2.add("install-binary")
		return errors.New("nope")
	}
	m2 := newInstaller(s2, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m2)
	startInstall(t, m2)
	var quiet strings.Builder
	postRun(m2, &quiet, io.Discard)
	if quiet.Len() != 0 {
		t.Errorf("a failed install must not recap: %q", quiet.String())
	}
}

func TestUninstallNamesTheBinaryItRemoves(t *testing.T) {
	d, home := testDirs(t)
	binary := filepath.Join(home, ".local", "bin", install.Binary)
	if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("binary\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &recorder{}
	m := newInstaller(happySteps(r, home), options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	send(t, m, press("down"))
	send(t, m, press("enter"))
	view := strings.Join(plain(m), "\n")
	// Long tmp paths wrap, so check the intro and the path separately.
	if !strings.Contains(view, "Remove ") || !shows(view, binary) {
		t.Errorf("the first question must name the binary:\n%s", view)
	}

	// With no binary at the target, the screen says so and still asks.
	r2 := &recorder{}
	d2, home2 := testDirs(t)
	m2 := newInstaller(happySteps(r2, home2), options{source: ".", dirs: d2, version: "dev", noColor: true})
	startModel(t, m2)
	send(t, m2, press("down"))
	send(t, m2, press("enter"))
	view = strings.Join(plain(m2), "\n")
	if !strings.Contains(view, "No Yorkie binary found at") ||
		!shows(view, filepath.Join(home2, ".local", "bin", install.Binary)) {
		t.Errorf("a missing binary must be named:\n%s", view)
	}
	wanted := []string{"Remove your configuration?", "Remove the database?", "Remove the cover cache."}
	for i, w := range wanted {
		view = strings.Join(plain(m2), "\n")
		if !strings.Contains(view, w) {
			t.Fatalf("question %d must render:\n%s", i+1, view)
		}
		send(t, m2, press("n"))
	}
	if !strings.Contains(strings.Join(plain(m2), "\n"), "Nothing was removed") {
		t.Error("the result must state nothing was removed")
	}
	// The log is written before the removal and never after: a removed
	// cache folder must not be recreated by a trailing log line.
	if _, err := os.Stat(filepath.Join(d2.cache, "install.log")); err != nil {
		t.Errorf("the log written before removal is missing: %v", err)
	}
	entries, err := os.ReadDir(d2.cache)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "install.log" {
			t.Errorf("unexpected cache content after uninstall: %s", e.Name())
		}
	}
}

func TestQuitWhileTaskRunsIsIgnored(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	d, home := testDirs(t)
	r := &recorder{}
	m := newInstaller(happySteps(r, home), options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	send(t, m, press("enter")) // prefix
	m.Update(press("enter"))   // start the list; task 0 runs until applied
	if m.running < 0 {
		t.Fatal("task 0 must be running before its command is applied")
	}
	send(t, m, press("q"))
	send(t, m, press("esc"))
	if m.screen != screenTasks || m.running < 0 {
		t.Fatal("q/esc must be ignored while a task runs")
	}
	if m.ExitCode() != 0 {
		t.Errorf("ignored keys must not set an exit code, got %d", m.ExitCode())
	}
	// Ctrl+C stops: it cancels, waits for the running step to report, then
	// quits with exit 1 and removes the build temp dir.
	sub := filepath.Join(t.TempDir(), "yorkie-installer-x")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	m.buildDir = sub
	_, cmd := m.Update(press("ctrl+c"))
	if cmd != nil {
		t.Error("ctrl+c must wait for the running step, not quit at once")
	}
	if m.ExitCode() != 1 {
		t.Errorf("ExitCode() = %d, want 1 after ctrl+c", m.ExitCode())
	}
	_, cmd = m.Update(stepMsg{index: 0, err: context.Canceled}) // the step returns
	if cmd == nil {
		t.Fatal("the step report must complete the quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("ctrl+c must quit once the step reports")
	}
	if _, err := os.Stat(sub); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the build temp dir survived ctrl+c: %s", sub)
	}
}

func TestFailedInstallRemovesBuildDir(t *testing.T) {
	d, home := testDirs(t)
	r := &recorder{}
	s := happySteps(r, home)
	var dir string
	s.installBinary = func(src, dest string) error {
		r.add("install-binary")
		dir = filepath.Join(filepath.Dir(src), "marker") // the temp build dir the model passed in
		return errors.New("disk full")
	}
	m := newInstaller(s, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	r.calls = nil
	startInstall(t, m)
	if m.buildDir != "" {
		t.Error("the model still references the build dir after the failure")
	}
	if dir == "" {
		t.Fatal("the install step never saw a build dir")
	}
	if _, err := os.Stat(filepath.Dir(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the build temp dir survived the failure: %s", filepath.Dir(dir))
	}
}

func TestUninstallViewBetweenUpdates(t *testing.T) {
	d, home := testDirs(t)
	r := &recorder{}
	m := newInstaller(happySteps(r, home), options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	send(t, m, press("down"))
	send(t, m, press("enter"))
	// View must be safe after EVERY Update, including between the third
	// answer and the uninstall result: the questions view may not index
	// past its last question.
	for i := range 3 {
		_, cmd := m.Update(press("n"))
		if len(plain(m)) == 0 {
			t.Fatal("empty view")
		}
		if i == 2 {
			if cmd == nil {
				t.Fatal("the third answer must start the removal")
			}
			m.Update(cmd())
			plain(m)
		}
	}
	if m.screen != screenResults {
		t.Errorf("screen %d, want results", m.screen)
	}
	// The cache stays, so the outcome is still logged.
	data, err := os.ReadFile(filepath.Join(d.cache, "install.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Uninstall: done") {
		t.Errorf("outcome must be logged when the cache stays: %s", data)
	}
}

func TestCtrlCCancelsRunningStep(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	d, home := testDirs(t)
	r := &recorder{}
	s := happySteps(r, home)
	var dir string
	s.build = func(ctx context.Context, repo, out, ver string) error {
		r.add("build")
		dir = filepath.Dir(out) // the temp build dir the model handed over
		<-ctx.Done()
		return ctx.Err()
	}
	m := newInstaller(s, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	send(t, m, press("enter")) // prefix
	m.Update(press("enter"))   // task 0 runs
	_, cmd := m.Update(stepMsg{index: 0, platform: m.platform})
	_, cmd = m.Update(stepMsg{index: 1, found: false}) // task 2 now runs
	if m.running != 2 || cmd == nil {
		t.Fatalf("task 2 must be running, got %d", m.running)
	}
	send(t, m, press("ctrl+c")) // cancel, but quit only once the step reports
	if m.running < 0 {
		t.Error("ctrl+c must wait for the running step to return")
	}
	msg := cmd() // the step notices the cancel and comes back
	_, quit := m.Update(msg)
	if quit == nil {
		t.Fatal("the step must complete the quit")
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Error("expected Quit once the step returned")
	}
	if m.ExitCode() != 1 {
		t.Errorf("ExitCode %d, want 1", m.ExitCode())
	}
	if dir == "" {
		t.Fatal("the build never ran")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the temp dir survived the cancel: %s", dir)
	}
}

func TestUninstallOutsideHomeKeepsSystemBinary(t *testing.T) {
	d, home := testDirs(t)
	other := t.TempDir() // deliberately outside the home folder
	outside := filepath.Join(other, "yorkie")
	if err := os.WriteFile(outside, []byte("pkg\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &recorder{}
	s := happySteps(r, home)
	s.findExisting = func(func(string) (string, error), func(string, ...string) ([]byte, error)) (install.Existing, bool) {
		r.add("find-existing")
		return install.Existing{Path: outside, Version: "9.9.9"}, true
	}
	var gotBinary string
	s.uninstall = func(binary string, rc, rd, rca bool, config, data, cache string) error {
		r.add("uninstall")
		gotBinary = binary
		return install.Uninstall(binary, rc, rd, rca, config, data, cache)
	}
	m := newInstaller(s, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	send(t, m, press("down")) // Update
	send(t, m, press("down")) // Uninstall
	send(t, m, press("enter"))
	view := strings.Join(plain(m), "\n")
	if !shows(view, "is outside") || !shows(view, "home folder; remove it with the tool") ||
		!shows(view, outside) {
		t.Errorf("the outside-home binary must be named:\n%s", view)
	}
	for range 3 {
		send(t, m, press("n"))
	}
	if gotBinary != "" {
		t.Errorf("uninstall was handed the outside binary: %q", gotBinary)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("the outside binary was touched: %v", err)
	}
	view = strings.Join(plain(m), "\n")
	if !strings.Contains(view, "left in place") {
		t.Errorf("the result must state the binary was left:\n%s", view)
	}
}

func TestUninstallRemovedCacheIsNotRecreated(t *testing.T) {
	d, home := testDirs(t)
	for _, p := range []string{d.config, d.data, d.cache} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(d.cache, "seed.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &recorder{}
	s := happySteps(r, home)
	s.uninstall = func(binary string, rc, rd, rca bool, config, data, cache string) error {
		r.add("uninstall")
		return install.Uninstall(binary, rc, rd, rca, config, data, cache)
	}
	m := newInstaller(s, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m)
	send(t, m, press("down"))
	send(t, m, press("enter"))
	send(t, m, press("n")) // config stays
	send(t, m, press("n")) // data stays
	send(t, m, press("y")) // cache goes
	if _, err := os.Stat(d.cache); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the cache folder came back: %v", err)
	}
	if !slices.Contains(m.removed, d.cache) {
		t.Errorf("the removed list must name the cache: %v", m.removed)
	}
}

func TestViewFitsAt80x24(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	d, home := testDirs(t)
	fits := func(t *testing.T, m *installer, where string) {
		t.Helper()
		lines := plain(m)
		if len(lines) > 24 {
			t.Errorf("%s view has %d lines, want at most 24", where, len(lines))
		}
		for i, l := range lines {
			if w := terminal.StringWidth(l); w > 80 {
				t.Errorf("%s view line %d is %d cells wide: %q", where, i, w, l)
			}
		}
	}

	// Welcome with the Update item and a long bundled version probe.
	r := &recorder{}
	s := happySteps(r, home)
	s.findExisting = func(func(string) (string, error), func(string, ...string) ([]byte, error)) (install.Existing, bool) {
		r.add("find-existing")
		return install.Existing{Path: "/usr/bin/yorkie", Version: "1.2.3"}, true
	}
	m := newInstaller(s, options{from: filepath.Join(home, "bundle"), dirs: d, version: "1.4.0", noColor: true})
	startModel(t, m)
	fits(t, m, "welcome")

	// The prefix screen with edited text.
	send(t, m, press("enter"))
	for _, c := range "/a/very/long/prefix/used/by/the/installer/test" {
		send(t, m, tea.KeyPressMsg{Code: c, Text: string(c)})
	}
	send(t, m, press("backspace"))
	fits(t, m, "prefix")

	// The task list while the first step is running.
	r2 := &recorder{}
	m2 := newInstaller(happySteps(r2, home), options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m2)
	send(t, m2, press("enter")) // prefix
	_, cmd := m2.Update(press("enter"))
	fits(t, m2, "tasks running")
	if !strings.Contains(strings.Join(plain(m2), "\n"), "Detect platform") {
		t.Error("the running list must show the tasks")
	}
	sendCmd(t, m2, cmd)

	// A failed task: a long error message wrapped, plus the log line.
	r3 := &recorder{}
	s3 := happySteps(r3, home)
	s3.installBinary = func(src, dest string) error {
		r3.add("install-binary")
		return errors.New("replace " + filepath.Join(home, ".local", "bin", install.Binary) +
			": " + strings.Repeat("an uncomfortably long compiler complaint ", 3))
	}
	m3 := newInstaller(s3, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m3)
	startInstall(t, m3)
	fits(t, m3, "failed tasks")

	// The finish screen: the PATH hint and a shadowing warning together.
	r4 := &recorder{}
	s4 := happySteps(r4, home)
	s4.findExisting = func(func(string) (string, error), func(string, ...string) ([]byte, error)) (install.Existing, bool) {
		r4.add("find-existing")
		return install.Existing{Path: "/usr/bin/yorkie", Version: "1.2.3"}, true
	}
	m4 := newInstaller(s4, options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m4)
	startInstall(t, m4)
	fits(t, m4, "finish")

	// The uninstall question and its result.
	send(t, m4, press("q"))
	r5 := &recorder{}
	m5 := newInstaller(happySteps(r5, home), options{source: ".", dirs: d, version: "dev", noColor: true})
	startModel(t, m5)
	send(t, m5, press("down"))
	send(t, m5, press("enter"))
	for i := 0; i < 3; i++ {
		fits(t, m5, "uninstall question")
		send(t, m5, press("y"))
	}
	fits(t, m5, "uninstall result")
}
