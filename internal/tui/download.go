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
	m.results.confirm = &e
	return m, nil
}

// confirmPrompt names the target downloader and the account-side action.
func (m App) confirmPrompt() []string {
	e := *m.results.confirm
	target := fmt.Sprintf("to qBittorrent (%s)", m.config.QBittorrentCategory)
	if e.Kind == catalog.KindNZB {
		target = fmt.Sprintf("to SABnzbd (%s)", m.config.SABnzbdCategory)
	}
	keys := "y download · any other key cancels"
	if e.Source == "abooklink" {
		return prompt(m.width, "Download", e.Title, target, "This thanks the topic on abook.link if it is still locked.", keys)
	}
	return prompt(m.width, "Download", e.Title, target, keys)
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
	ctx, dispatcher := m.ctx, m.svc.Dispatcher
	submit := func() tea.Msg {
		receipt, err := dispatcher.Submit(ctx, e.Identity)
		return submittedMsg{key: id, receipt: receipt, err: err}
	}
	m, toast := m.notify("Sending " + e.Title + "…")
	return m, tea.Batch(toast, submit)
}

func (m App) submitted(msg submittedMsg) (App, tea.Cmd) {
	delete(m.results.submitting, msg.key)
	if msg.err != nil {
		return m.notify("Download failed: " + msg.err.Error())
	}
	for i := range m.results.entries {
		if m.results.entries[i].Key() == msg.key && m.results.entries[i].DownloadedAt == nil {
			now := time.Now()
			m.results.entries[i].DownloadedAt = &now
		}
	}
	m, toast := m.notify(fmt.Sprintf("Sent to %s (%s) as %s", m.displayName(msg.receipt.Backend), msg.receipt.Category, msg.receipt.RemoteID))
	m, poll := m.poll()
	return m, tea.Batch(toast, poll)
}
