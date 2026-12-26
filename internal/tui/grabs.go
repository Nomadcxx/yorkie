package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/grab"
	"github.com/Nomadcxx/yorkie/internal/queue"
	terminal "github.com/charmbracelet/x/ansi"
)

const (
	spinEvery = 150 * time.Millisecond
	// maxMisses is how many polls a sent job may be absent from its
	// downloader before the grab line lets it go.
	maxMisses = 10
)

var spinner = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// grabJob follows one confirmed download from the first step until its
// downloader finishes it.
type grabJob struct {
	key, title string
	steps      []grab.Step
	// backend and remoteID are set once the downloader has the job.
	backend, remoteID string
	// item is the job as its downloader last listed it.
	item   *queue.Item
	misses int
	// err is why the grab or the job failed.
	err string
}

type grabStepMsg struct {
	key  string
	step grab.Step
	next <-chan tea.Msg
}

type spinMsg struct{}

// startGrab sends an entry in the background. Its steps and then its
// submittedMsg arrive through one channel, so they stay in order.
func (m App) startGrab(e catalog.Entry, submit func(context.Context, catalog.Identity) (downloader.Receipt, error)) (App, tea.Cmd) {
	key := e.Key()
	// A new grab replaces its own earlier attempt and any failure on show.
	m.grabs = slices.DeleteFunc(slices.Clone(m.grabs), func(g grabJob) bool { return g.key == key || g.err != "" })
	m.grabs = append(m.grabs, grabJob{key: key, title: e.Title})
	ctx, ch := m.ctx, make(chan tea.Msg, 8)
	send := func(msg tea.Msg) {
		select {
		case ch <- msg:
		case <-ctx.Done():
		}
	}
	go func() {
		defer close(ch)
		receipt, err := submit(grab.With(ctx, func(s grab.Step) { send(grabStepMsg{key: key, step: s, next: ch}) }), e.Identity)
		send(submittedMsg{key: key, receipt: receipt, err: err})
	}()
	cmds := []tea.Cmd{waitGrab(ch)}
	if !m.spinning {
		m.spinning = true
		cmds = append(cmds, spin())
	}
	return m, tea.Batch(cmds...)
}

func waitGrab(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

func spin() tea.Cmd { return tea.Tick(spinEvery, func(time.Time) tea.Msg { return spinMsg{} }) }

// spun turns the spinner while something is still being sent.
func (m App) spun() (App, tea.Cmd) {
	m.spinning = slices.ContainsFunc(m.grabs, grabJob.sending)
	if !m.spinning {
		return m, nil
	}
	m.spinAt++
	return m, spin()
}

func (g grabJob) sending() bool { return g.remoteID == "" && g.err == "" }

// editGrab changes one grab on a copy of the list, because App is a value.
func (m App) editGrab(key string, edit func(*grabJob)) App {
	m.grabs = slices.Clone(m.grabs)
	for i := range m.grabs {
		if m.grabs[i].key == key {
			edit(&m.grabs[i])
		}
	}
	return m
}

// grabSent records how a submission ended. The grab line shows a failure
// itself, unless another grab still holds it.
func (m App) grabSent(msg submittedMsg) (App, tea.Cmd) {
	var title string
	m = m.editGrab(msg.key, func(g *grabJob) {
		title = g.title
		if msg.err != nil {
			g.err = oneLine.Replace(catalog.CleanText(msg.err.Error(), 300))
			return
		}
		g.backend, g.remoteID = msg.receipt.Backend, msg.receipt.RemoteID
	})
	if msg.err != nil && slices.ContainsFunc(m.grabs, func(g grabJob) bool { return g.err == "" }) {
		return m.notify("Download failed: " + title + ": " + msg.err.Error())
	}
	return m, nil
}

// followGrabs matches sent grabs to a new queue snapshot. An offline
// downloader changes nothing: its rows are old.
func (m App) followGrabs(s queue.Snapshot) (App, tea.Cmd) {
	var kept []grabJob
	var notes []string
	for _, g := range m.grabs {
		if g.remoteID == "" || g.err != "" || s.BackendError[g.backend] != "" {
			kept = append(kept, g)
			continue
		}
		i := slices.IndexFunc(s.Items, func(item queue.Item) bool { return item.Backend == g.backend && item.ID == g.remoteID })
		if i < 0 {
			if g.misses++; g.misses < maxMisses {
				kept = append(kept, g)
			}
			continue
		}
		item := s.Items[i]
		g.item, g.misses = &item, 0
		switch {
		case item.State == queue.Failed:
			g.err = item.Error
			if g.err == "" {
				g.err = "failed in " + m.displayName(g.backend)
			}
			notes = append(notes, "Download failed: "+g.title)
		case item.Complete, item.State == queue.Completed, item.State == queue.Seeding:
			notes = append(notes, "Downloaded "+g.title)
			continue
		}
		kept = append(kept, g)
	}
	m.grabs = kept
	if len(notes) == 0 {
		return m, nil
	}
	return m.notify(strings.Join(notes, " · "))
}

// grabLine is the one-line status of the newest running grab, or of the last
// failure when nothing is running. It is empty when there is neither.
func (m App) grabLine(width int) string {
	st := m.style()
	shown, running := -1, 0
	for i, g := range m.grabs {
		if g.err == "" {
			running++
			shown = i
		}
	}
	if running == 0 {
		if shown = len(m.grabs) - 1; shown < 0 {
			return ""
		}
	}
	g := m.grabs[shown]
	title := oneLine.Replace(catalog.CleanText(g.title, 300))
	if g.err != "" {
		title = terminal.Truncate(title, max(width/3, 1), "…")
		return st.bad(terminal.Truncate("✗ "+title+"  "+g.err, width, "…"))
	}
	more := ""
	if running > 1 {
		more = fmt.Sprintf(" +%d", running-1)
	}
	lead := "↓ "
	if g.sending() {
		lead = string(spinner[m.spinAt%len(spinner)]) + " "
	}
	// The longest status that leaves the title some room wins.
	tails := m.grabTails(g)
	tail := tails[len(tails)-1]
	for _, t := range tails {
		if width-cells(lead+more)-2-cells(t) >= min(cells(title), 12) {
			tail = t
			break
		}
	}
	title = terminal.Truncate(title, max(width-cells(lead+more)-2-cells(tail), 0), "…")
	return terminal.Truncate(st.accent(lead)+title+"  "+tail+st.dim(more), width, "")
}

// grabTails are a grab's status from its fullest form to its shortest.
func (m App) grabTails(g grabJob) []string {
	st := m.style()
	switch {
	case g.sending():
		text := "Sending…"
		for _, s := range g.steps {
			if s.State == grab.Running {
				text = s.Text
			}
		}
		return []string{text}
	case g.item == nil:
		return []string{"Sent to " + m.displayName(g.backend)}
	case g.item.Stage != "":
		return []string{g.item.Stage}
	case g.item.Progress == nil:
		return []string{g.item.State}
	}
	pct := fmt.Sprintf("%.0f%%", min(max(*g.item.Progress, 0), 1)*100)
	rest := ""
	switch {
	case g.item.State != queue.Downloading:
		rest = "  " + g.item.State
	case g.item.ETASeconds != nil:
		rest = "  " + etaText(*g.item.ETASeconds)
	}
	return []string{
		st.progressBar(*g.item.Progress, 20, false) + " " + pct + rest,
		st.progressBar(*g.item.Progress, 10, false) + " " + pct + rest,
		st.progressBar(*g.item.Progress, 6, false) + " " + pct,
		pct,
	}
}

// grabSteps lists what an entry's grab has done so far, and why it failed.
func (m App) grabSteps(key string, width int) []string {
	st := m.style()
	i := slices.IndexFunc(m.grabs, func(g grabJob) bool { return g.key == key })
	if i < 0 {
		return nil
	}
	g := m.grabs[i]
	var lines []string
	for _, s := range g.steps {
		mark := st.dim("· ")
		switch s.State {
		case grab.Running:
			mark = st.accent(string(spinner[m.spinAt%len(spinner)]) + " ")
		case grab.Done:
			mark = st.good("✓ ")
		case grab.Failed:
			mark = st.bad("✗ ")
		}
		lines = append(lines, mark+s.Text)
	}
	if g.err != "" {
		for _, line := range wrapLines(g.err, max(width, 1), 5) {
			lines = append(lines, st.bad(line))
		}
	} else if g.item != nil {
		tails := m.grabTails(g)
		tail := tails[len(tails)-1]
		for _, t := range tails {
			if cells(t) <= width {
				tail = t
				break
			}
		}
		lines = append(lines, tail)
	}
	return lines
}
