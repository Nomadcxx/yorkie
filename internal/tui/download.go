package tui

import (
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
)

type submittedMsg struct {
	key     string
	receipt downloader.Receipt
	err     error
}

func (m App) askDownload() (App, tea.Cmd) {
	e, ok := m.results.current()
	switch {
	case !ok:
		return m, nil
	case m.svc.Dispatcher == nil:
		return m.notify("No downloader is configured")
	case m.results.submitting[e.Key()]:
		return m.notify("Already sending this entry")
	}
	ctx, dispatcher := m.ctx, m.svc.Dispatcher
	return m, func() tea.Msg {
		previous, err := dispatcher.Status(ctx, e.Identity)
		return statusMsg{key: e.Key(), previous: previous, err: err}
	}
}

// statusMsg says what became of an earlier send of the entry d was pressed on.
type statusMsg struct {
	key      string
	previous downloader.Previous
	err      error
}

// statusKnown opens the prompt, unless the user has moved on.
func (m App) statusKnown(msg statusMsg) (App, tea.Cmd) {
	e, ok := m.results.current()
	if !ok || e.Key() != msg.key || m.screen != screenResults || m.editing || m.results.confirm != nil || m.results.submitting[msg.key] {
		return m, nil
	}
	backend := m.displayName(msg.previous.Backend)
	switch {
	case msg.err != nil && msg.previous.Backend == "":
		return m.notify("Download failed: " + msg.err.Error())
	case msg.err != nil:
		return m.notify("Could not check " + backend + "; nothing was sent")
	case msg.previous.State == downloader.Active:
		return m.notify("Already downloading in " + backend)
	}
	m.results.confirm, m.results.previous = &e, msg.previous
	return m, nil
}

// resendNote explains an earlier send, or is empty for a first one.
func (m App) resendNote() string {
	backend := m.displayName(m.results.previous.Backend)
	switch m.results.previous.State {
	case downloader.Held:
		return "Yorkie could not confirm the last send. Check " + backend + " first."
	case downloader.FailedJob:
		return "This failed in " + backend + "."
	case downloader.Finished:
		return backend + " already finished this."
	case downloader.Gone:
		return backend + " no longer lists this."
	case downloader.Elsewhere:
		return "This was sent to a different downloader setup."
	}
	return ""
}

// confirmPrompt names the target downloader and the account-side action.
func (m App) confirmPrompt() []string {
	e := *m.results.confirm
	target := fmt.Sprintf("to qBittorrent (%s)", m.config.QBittorrentCategory)
	if e.Kind == catalog.KindNZB {
		target = fmt.Sprintf("to SABnzbd (%s)", m.config.SABnzbdCategory)
	}
	verb, keys := "Download", "y download · any other key cancels"
	var notes []string
	if note := m.resendNote(); note != "" {
		verb, keys, notes = "Send again", "y send again · any other key cancels", []string{note}
	}
	if e.Source == "abooklink" {
		notes = append(notes, "This thanks the topic on abook.link if it is still locked.")
	}
	return prompt(m.width, verb, e.Title, target, append(notes, keys)...)
}

func (m App) answerDownload(key string) (App, tea.Cmd) {
	id := m.results.confirm.Key()
	m.results.confirm = nil
	if key != "y" {
		return m, nil
	}
	i := slices.IndexFunc(m.results.entries, func(e catalog.Entry) bool { return e.Key() == id })
	if i < 0 {
		return m.notify("Entry changed, not submitted")
	}
	e := m.results.entries[i]
	if m.results.submitting == nil {
		m.results.submitting = map[string]bool{}
	}
	m.results.submitting[id] = true
	submit := m.svc.Dispatcher.Submit
	if m.results.previous.State != downloader.NotSent {
		submit = m.svc.Dispatcher.Resubmit
	}
	return m.startGrab(e, submit)
}

func (m App) submitted(msg submittedMsg) (App, tea.Cmd) {
	delete(m.results.submitting, msg.key)
	m, note := m.grabSent(msg)
	if msg.err != nil {
		return m, note
	}
	for i := range m.results.entries {
		if m.results.entries[i].Key() == msg.key && m.results.entries[i].DownloadedAt == nil {
			now := time.Now()
			m.results.entries[i].DownloadedAt = &now
		}
	}
	m, poll := m.poll()
	return m, tea.Batch(note, poll)
}
