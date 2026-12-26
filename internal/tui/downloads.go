package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/queue"
	terminal "github.com/charmbracelet/x/ansi"
)

const (
	activePoll = 2 * time.Second
	idlePoll   = 5 * time.Second
)

var (
	backendFilters = []string{"", "qbittorrent", "sabnzbd"}
	stateFilters   = []string{"", "active", "done", "failed"}
	stateRank      = map[string]int{queue.Downloading: 0, queue.Queued: 1, queue.Failed: 2, queue.Paused: 3, queue.Seeding: 4, queue.Completed: 5, queue.Unknown: 6}
)

type downloadsModel struct {
	snapshot queue.Snapshot
	loaded   bool
	selected string
	cursor   int
	offset   int
	backend  string
	state    string
	// confirm is the pending "pause" or "resume" of the job keyed target.
	confirm, target string
}

type queueMsg struct {
	snapshot queue.Snapshot
	scope    int
}
type queueTickMsg struct{ generation int }
type controlMsg struct {
	action, title string
	err           error
}

func itemKey(i queue.Item) string { return i.Backend + ":" + i.ID }

func pollInterval(s queue.Snapshot) time.Duration {
	for _, item := range s.Items {
		if item.State == queue.Downloading || item.State == queue.Queued {
			return activePoll
		}
	}
	return idlePoll
}

// poll starts one refresh unless one is already running.
func (m App) poll() (App, tea.Cmd) {
	if m.svc.Queue == nil || m.polling {
		return m, nil
	}
	m.polling = true
	ctx, svc, scope := m.ctx, m.svc.Queue, m.queueScope
	return m, func() tea.Msg { return queueMsg{snapshot: svc.Refresh(ctx), scope: scope} }
}

func (m App) queueUpdated(s queue.Snapshot) (App, tea.Cmd) {
	m.polling = false
	m.pollGeneration++
	m.downloads.apply(s)
	m, note := m.followGrabs(s)
	generation := m.pollGeneration
	return m, tea.Batch(note, tea.Tick(pollInterval(s), func(time.Time) tea.Msg { return queueTickMsg{generation} }))
}

// apply keeps a stale backend's previous rows when the new snapshot has none.
func (d *downloadsModel) apply(s queue.Snapshot) {
	for name := range s.BackendError {
		if !slices.ContainsFunc(s.Items, func(i queue.Item) bool { return i.Backend == name }) {
			for _, old := range d.snapshot.Items {
				if old.Backend == name {
					s.Items = append(s.Items, old)
				}
			}
		}
	}
	d.snapshot, d.loaded = s, true
	d.reselect()
}

func (d downloadsModel) visible() []queue.Item {
	var out []queue.Item
	for _, item := range d.snapshot.Items {
		if d.backend != "" && item.Backend != d.backend {
			continue
		}
		switch d.state {
		case "active":
			if item.State != queue.Downloading && item.State != queue.Queued && item.State != queue.Paused {
				continue
			}
		case "done":
			if item.State != queue.Completed && item.State != queue.Seeding {
				continue
			}
		case "failed":
			if item.State != queue.Failed {
				continue
			}
		}
		out = append(out, item)
	}
	slices.SortStableFunc(out, func(a, b queue.Item) int { return rank(a) - rank(b) })
	return out
}

func rank(i queue.Item) int {
	if r, ok := stateRank[i.State]; ok {
		return r
	}
	return stateRank[queue.Unknown]
}

func (d *downloadsModel) reselect() {
	rows := d.visible()
	if i := slices.IndexFunc(rows, func(i queue.Item) bool { return itemKey(i) == d.selected }); i >= 0 {
		d.cursor = i
	}
	d.cursor = min(max(d.cursor, 0), max(len(rows)-1, 0))
	d.selected = ""
	if d.cursor < len(rows) {
		d.selected = itemKey(rows[d.cursor])
	}
}

func (d downloadsModel) current() (queue.Item, bool) {
	rows := d.visible()
	if d.cursor >= len(rows) {
		return queue.Item{}, false
	}
	return rows[d.cursor], true
}

func cycle(options []string, value string) string {
	return options[(slices.Index(options, value)+1)%len(options)]
}

func (m App) updateDownloads(msg tea.KeyPressMsg) (App, tea.Cmd) {
	d := &m.downloads
	key := msg.String()
	switch key {
	case "esc":
		m.screen = screenHome
		return m, nil
	case "up", "k":
		d.cursor--
	case "down", "j":
		d.cursor++
	default:
		switch action := m.keys.action(key); action {
		case "filter_backend":
			d.backend = cycle(backendFilters, d.backend)
		case "filter_state":
			d.state = cycle(stateFilters, d.state)
		case "refresh":
			return m.poll()
		case "pause", "resume":
			item, ok := d.current()
			if !ok {
				return m, nil
			}
			pause := action == "pause"
			switch {
			case m.svc.Controls[item.Backend] == nil:
				return m.notify(m.displayName(item.Backend) + " controls are not configured")
			case !controllable(item, pause):
				return m.notify(fmt.Sprintf("Cannot %s a %s job", map[bool]string{true: "pause", false: "resume"}[pause], item.State))
			}
			d.confirm, d.target = map[bool]string{true: "pause", false: "resume"}[pause], itemKey(item)
			return m, nil
		default:
			return m, nil
		}
	}
	// Moving within the list: keep the selected identity in step.
	rows := d.visible()
	d.cursor = min(max(d.cursor, 0), max(len(rows)-1, 0))
	d.selected = ""
	if d.cursor < len(rows) {
		d.selected = itemKey(rows[d.cursor])
	}
	return m, nil
}

func controllable(item queue.Item, pause bool) bool {
	if pause {
		return item.State == queue.Downloading || item.State == queue.Queued || item.State == queue.Seeding
	}
	return item.State == queue.Paused
}

// target is the confirmed job as it stands in the latest snapshot.
func (d downloadsModel) targetItem() (queue.Item, bool) {
	for _, item := range d.snapshot.Items {
		if itemKey(item) == d.target {
			return item, true
		}
	}
	return queue.Item{}, false
}

func (m App) answerControl(key string) (App, tea.Cmd) {
	action := m.downloads.confirm
	item, ok := m.downloads.targetItem()
	m.downloads.confirm, m.downloads.target = "", ""
	if key != "y" {
		return m, nil
	}
	controller := m.svc.Controls[item.Backend]
	if !ok || controller == nil || !controllable(item, action == "pause") {
		return m.notify("The job changed before confirmation; nothing was sent")
	}
	run := controller.Pause
	if action == "resume" {
		run = controller.Resume
	}
	ctx, id, title := m.ctx, item.ID, item.Title
	return m, func() tea.Msg {
		control, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return controlMsg{action: action, title: title, err: run(control, id)}
	}
}

func (m App) controlled(msg controlMsg) (App, tea.Cmd) {
	text := fmt.Sprintf("%s: %s", strings.ToUpper(msg.action[:1])+msg.action[1:]+"d", msg.title)
	if msg.err != nil {
		text = fmt.Sprintf("Could not %s %s: %s", msg.action, msg.title, msg.err)
	}
	m, toast := m.notify(text)
	m, poll := m.poll()
	return m, tea.Batch(toast, poll)
}

// libraryText labels a library status; short labels fit the narrow column.
func libraryText(s queue.LibraryStatus, short bool) string {
	labels := map[queue.LibraryStatus][2]string{
		queue.LibraryAvailable:  {"In library", "in library"},
		queue.LibraryPending:    {"Awaiting library", "awaiting"},
		queue.LibraryUnverified: {"Library unverified", "unverified"},
	}
	label, ok := labels[s]
	switch {
	case !ok:
		return ""
	case short:
		return label[1]
	}
	return label[0]
}

func (m *App) downloadsLines(width, height int) []string {
	st := m.style()
	d := &m.downloads
	if m.svc.Queue == nil {
		return []string{st.dim("No downloaders are configured")}
	}
	if !d.loaded {
		return []string{st.dim("Checking downloaders…")}
	}
	counts := map[string]int{}
	for _, item := range d.snapshot.Items {
		counts[item.State]++
	}
	var summary []string
	for _, state := range []string{queue.Downloading, queue.Queued, queue.Paused, queue.Seeding, queue.Completed, queue.Failed} {
		if counts[state] > 0 {
			summary = append(summary, fmt.Sprintf("%d %s", counts[state], state))
		}
	}
	if len(summary) == 0 {
		summary = []string{"No download jobs"}
	}
	filter := "all backends"
	if d.backend != "" {
		filter = m.displayName(d.backend)
	}
	if d.state != "" {
		filter += ", " + d.state
	}
	filterLabel := "  [" + filter + "]"
	room := max(0, width-len("Downloads")-terminal.StringWidth(filterLabel))
	summaryText := terminal.Truncate("  "+strings.Join(summary, " · "), room, "…")
	lines := []string{st.accent("Downloads") + summaryText + st.dim(filterLabel)}
	for _, name := range backendFilters[1:] {
		err := d.snapshot.BackendError[name]
		if err == "" {
			continue
		}
		label := m.displayName(name) + " offline"
		if at, ok := d.snapshot.Observed[name]; ok {
			label += ", showing jobs last seen " + at.Local().Format("15:04:05")
		}
		lines = append(lines, st.warn(label+" ("+err+")"))
	}
	if e := d.snapshot.LibraryError; e != "" {
		lines = append(lines, st.warn("Audiobookshelf: "+e))
	}
	if e := d.snapshot.StoreError; e != "" {
		lines = append(lines, st.warn("Yorkie "+e+"; a restart may show older jobs"))
	}

	rows := d.visible()
	// Wide rows carry their own failure text; narrow ones show the selected
	// row's under the list.
	var reason []string
	if item, ok := d.current(); ok && item.Error != "" && width < 100 {
		reason = wrapLines(item.Error, max(width, 1), 2)
	}
	space := max(height-len(lines)-len(reason), 1)
	if d.cursor < d.offset {
		d.offset = d.cursor
	}
	if d.cursor >= d.offset+space {
		d.offset = d.cursor - space + 1
	}
	d.offset = min(d.offset, max(len(rows)-space, 0))
	for i := d.offset; i < min(len(rows), d.offset+space); i++ {
		row := m.queueRow(rows[i], width, i == d.cursor)
		lines = append(lines, row)
	}
	for _, line := range reason {
		lines = append(lines, st.bad(line))
	}
	return lines
}

func (m App) queueRow(item queue.Item, width int, selected bool) string {
	st := m.style()
	prefix := "  "
	if selected {
		prefix = "› "
	}
	backend := map[string]string{"qbittorrent": "qB ", "sabnzbd": "SAB"}[item.Backend]
	state := item.State
	if item.Stage != "" {
		state = item.Stage
	}
	if lib := libraryText(item.LibraryStatus, width < 100); lib != "" {
		state = lib
	}
	pct := ""
	bar := ""
	if item.Progress != nil {
		pct = fmt.Sprintf("%3.0f%%", min(max(*item.Progress, 0), 1)*100)
		bar = st.progressBar(*item.Progress, 10, selected)
	}
	size := ""
	if item.BytesTotal != nil {
		size = bytesText(*item.BytesTotal)
	}
	eta := ""
	if item.ETASeconds != nil && item.State == queue.Downloading {
		eta = etaText(*item.ETASeconds)
	}
	var cols []string
	if width >= 100 {
		var speeds []string
		if s := speedText(item.DownloadBPS); s != "" {
			speeds = append(speeds, "↓"+s)
		}
		if s := speedText(item.UploadBPS); s != "" {
			speeds = append(speeds, "↑"+s)
		}
		tail := fit(state, 18) + " " + fit(bar, 12) + " " + fit(pct, 4) + " " + fit(size, 9) + " " + fit(strings.Join(speeds, " "), 24) + " " + fit(eta, 6)
		cols = []string{prefix + backend + " ", fit(item.Title, width-cells(prefix)-4-cells(tail)-1), " ", tail}
	} else {
		// Narrow rows keep the bar and percentage; the narrowest give up the
		// state for them while a job is under way.
		tail := fit(state, 12)
		size := 6
		if width < 60 {
			tail, size = "", 4
		}
		switch {
		case item.Progress != nil && !item.Complete:
			tail = strings.TrimSpace(tail)
			if width >= 60 {
				tail = fit(state, 12) + " "
			}
			tail += st.progressBar(*item.Progress, size, selected) + " " + fit(pct, 4)
		case width < 60:
			tail = fit(state, 11)
		default:
			tail += " " + fit("", size+2) + " " + fit(pct, 4)
		}
		cols = []string{prefix + backend + " ", fit(item.Title, width-cells(prefix)-4-cells(tail)-1), " ", tail}
	}
	row := fit(strings.Join(cols, ""), width)
	if item.Error != "" && width >= 100 {
		row = fit(strings.Join(cols[:2], "")+" "+st.bad(state+" · "+item.Error), width)
	}
	if selected && !m.noColor {
		return st.selected(row)
	}
	if item.State == queue.Failed {
		return st.bad(row)
	}
	return row
}
