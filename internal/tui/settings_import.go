package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/Nomadcxx/yorkie/internal/arrimport"
	"github.com/Nomadcxx/yorkie/internal/config"
)

// The import form's rows: three fields and the action line under them.
const (
	importKindRow = iota
	importURLRow
	importKeyRow
	importFetchRow
	importFormRows
)

// importKinds are the services an import can read, in cycling order.
var importKinds = []string{"prowlarr", "sonarr", "radarr"}

// importState is the open import dialog. Its fields, offers and pending
// replace prompts live here and nowhere else, so nothing of the entered
// key reaches the draft; closing drops the whole struct.
type importState struct {
	dest int // the landing section: secIndexers or secDownloaders
	kind string
	url  string
	key  string
	// row is the cursor: a form row, then an offer index once the list
	// arrives.
	row int
	// fetching and reqID track the in-flight svc.Import call; an answer
	// with another id, or after a close, is dropped.
	fetching bool
	reqID    int
	// offers is true once a fetch answered: the dialog then shows the
	// tick list for its dest.
	offers   bool
	indexers []arrimport.IndexerOffer
	clients  []arrimport.ClientOffer
	ticked   []bool
	// replace queues client offers whose slot holds another URL; each
	// waits for its own y/n above the list.
	replace []arrimport.ClientOffer
	// appliedQB and appliedSab record filled slots, so the focus lands
	// on the first one when the dialog closes.
	appliedQB  bool
	appliedSab bool
}

// importDoneMsg reports a finished fetch.
type importDoneMsg struct {
	id       int
	indexers []arrimport.IndexerOffer
	clients  []arrimport.ClientOffer
	err      error
}

// openImport starts a fresh dialog above the current section.
func (s *settingsModel) openImport() {
	s.imp = &importState{dest: s.section, kind: importKinds[0]}
	s.err = ""
}

// closeImport drops the dialog and every value it held.
func (s *settingsModel) closeImport() {
	s.imp = nil
}

// importDone stores a fetch result, or shows its error with the form open
// for a fix and retry.
func (s settingsModel) importDone(msg importDoneMsg) settingsModel {
	imp := s.imp
	if imp == nil || imp.reqID != msg.id {
		return s
	}
	imp.fetching = false
	if msg.err != nil {
		s.noteErr(oneLine.Replace(msg.err.Error()))
		return s
	}
	imp.indexers, imp.clients = msg.indexers, msg.clients
	imp.offers = true
	imp.ticked = make([]bool, imp.shown())
	imp.row = 0
	return s
}

// shown counts the offers the dialog's dest reads.
func (imp *importState) shown() int {
	if imp.dest == secIndexers {
		return len(imp.indexers)
	}
	return len(imp.clients)
}

// impKey routes presses while the dialog is open. None reach navKey, so
// the section commands stay inert until it closes.
func (s settingsModel) impKey(msg tea.KeyPressMsg, key string, svc Services) (settingsModel, tea.Cmd) {
	imp := s.imp
	if key == "esc" {
		s.closeImport()
		s.err = ""
		return s, nil
	}
	if imp.fetching {
		return s, nil // only esc acts while a fetch is in flight
	}
	if len(imp.replace) > 0 {
		return s.answerReplace(key)
	}
	if imp.offers {
		return s.offersKey(key)
	}
	return s.importFormKey(msg, key, svc)
}

// importFormKey moves the form cursor, cycles the kind and types into the
// URL and API key fields.
func (s settingsModel) importFormKey(msg tea.KeyPressMsg, key string, svc Services) (settingsModel, tea.Cmd) {
	imp := s.imp
	switch key {
	case "up":
		imp.row = max(imp.row-1, 0)
	case "down":
		imp.row = min(imp.row+1, importFormRows-1)
	case "left", "right":
		if imp.row == importKindRow {
			at := max(slices.Index(importKinds, imp.kind), 0)
			step := 1
			if key == "left" {
				step = -1
			}
			imp.kind = importKinds[(at+step+len(importKinds))%len(importKinds)]
		}
	case "enter":
		if imp.row == importFetchRow {
			return s.startFetch(svc)
		}
	case "backspace":
		if v := s.importText(); v != "" {
			r := []rune(v)
			s.setImportText(string(r[:len(r)-1]))
		}
	case "ctrl+u":
		s.setImportText("")
	default:
		if ch := printable(msg, key); ch != "" {
			v := s.importText()
			if cells(v)+cells(ch) <= editMax {
				s.setImportText(v + ch)
			}
		}
	}
	return s, nil
}

// importText and setImportText read and write the text under the form
// cursor; the kind and fetch rows hold none.
func (s settingsModel) importText() string {
	switch s.imp.row {
	case importURLRow:
		return s.imp.url
	case importKeyRow:
		return s.imp.key
	}
	return ""
}

func (s settingsModel) setImportText(v string) {
	switch s.imp.row {
	case importURLRow:
		s.imp.url = v
	case importKeyRow:
		s.imp.key = v
	}
}

// pasteImport appends pasted text to the focused URL or API key row under
// the same cell cap as typing; the kind and fetch rows take nothing. The
// key row keeps rendering only its length.
func (s settingsModel) pasteImport(text string) settingsModel {
	imp := s.imp
	if imp.fetching || imp.offers || len(imp.replace) > 0 {
		return s // the list and the prompts take keys, not pasted text
	}
	for _, r := range text {
		v := s.importText()
		if cells(v)+cells(string(r)) > editMax {
			break
		}
		s.setImportText(v + string(r))
	}
	return s
}

// startFetch runs svc.Import once. Prowlarr serves no download clients, so
// from the Downloaders dialog it never calls the seam.
func (s settingsModel) startFetch(svc Services) (settingsModel, tea.Cmd) {
	imp := s.imp
	if svc.Import == nil || (imp.dest == secDownloaders && imp.kind == "prowlarr") {
		return s, nil
	}
	s.nextID++
	id := s.nextID
	imp.reqID = id
	imp.fetching = true
	imp.offers = false
	s.err = ""
	kind, url, key := imp.kind, imp.url, imp.key
	return s, func() tea.Msg {
		indexers, clients, err := svc.Import(context.Background(), kind, url, key)
		return importDoneMsg{id: id, indexers: indexers, clients: clients, err: err}
	}
}

// offersKey moves the tick cursor and applies the ticked offers.
func (s settingsModel) offersKey(key string) (settingsModel, tea.Cmd) {
	imp := s.imp
	switch key {
	case "up":
		imp.row = max(imp.row-1, 0)
	case "down":
		imp.row = min(imp.row+1, max(imp.shown()-1, 0))
	case "space":
		if imp.row < len(imp.ticked) {
			imp.ticked[imp.row] = !imp.ticked[imp.row]
		}
	case "enter":
		if imp.dest == secIndexers {
			return s.applyIndexers(), nil
		}
		return s.applyClients(), nil
	}
	return s, nil
}

// applyIndexers updates existing same-URL entries and appends the rest,
// then focuses the first one the import touched.
func (s settingsModel) applyIndexers() settingsModel {
	imp := s.imp
	first := -1
	taken := make([]string, 0, len(s.draft.Indexers)+len(imp.ticked))
	for _, ix := range s.draft.Indexers {
		taken = append(taken, ix.Name)
	}
	for i, offer := range imp.indexers {
		if i >= len(imp.ticked) || !imp.ticked[i] {
			continue
		}
		if at := s.matchIndexer(offer.URL); at >= 0 {
			ix := &s.draft.Indexers[at]
			ix.Label = offer.Name
			ix.Categories = importCategories(offer)
			if offer.APIKey != "" {
				ix.APIKey = offer.APIKey
			} else if offer.NeedsKey && ix.APIKey == "" {
				s.needSecret[indexerTarget+ix.Name+"\x00API key"] = true
			}
			first = minAt(first, at)
			continue
		}
		name := arrimport.Slug(offer.Name, taken)
		s.draft.Indexers = append(s.draft.Indexers, config.Indexer{
			Name: name, Label: offer.Name, URL: offer.URL, APIKey: offer.APIKey,
			Categories: importCategories(offer),
		})
		taken = append(taken, name)
		first = minAt(first, len(s.draft.Indexers)-1)
		if offer.NeedsKey && offer.APIKey == "" {
			s.needSecret[indexerTarget+name+"\x00API key"] = true
		}
	}
	s.section, s.field, s.open, s.listFocus = secIndexers, max(first, 0), -1, false
	s.closeImport()
	s.err = ""
	return s
}

// minAt folds an affected index into the first one, -1 until the first hit.
func minAt(first, i int) int {
	if first < 0 {
		return i
	}
	return min(first, i)
}

// matchIndexer finds an indexer whose URL equals the offer's, ignoring a
// trailing slash.
func (s settingsModel) matchIndexer(url string) int {
	for i, ix := range s.draft.Indexers {
		if sameURL(ix.URL, url) {
			return i
		}
	}
	return -1
}

// importCategories reads an offer's categories, defaulting to the
// audiobook box.
func importCategories(offer arrimport.IndexerOffer) []int {
	if len(offer.Categories) == 0 {
		return []int{3030}
	}
	return slices.Clone(offer.Categories)
}

// sameURL compares two endpoints with any trailing slash removed.
func sameURL(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/")
}

// applyClients fills the empty slots at once and queues a prompt for each
// slot that holds another URL. Only the first ticked offer of a kind is
// used, and the list says so while it is ticked.
func (s settingsModel) applyClients() settingsModel {
	imp := s.imp
	for _, kind := range []string{"qbittorrent", "sabnzbd"} {
		used := false
		for i, offer := range imp.clients {
			if i >= len(imp.ticked) || !imp.ticked[i] || offer.Kind != kind {
				continue
			}
			if used {
				continue
			}
			used = true
			slot := s.clientURL(kind)
			if slot == "" || sameURL(slot, offer.URL) {
				s.fillClient(kind, offer)
				continue
			}
			imp.replace = append(imp.replace, offer)
		}
	}
	if len(imp.replace) > 0 {
		s.err = ""
		return s
	}
	return s.finishClients()
}

// answerReplace fills or skips the head of the prompt queue.
func (s settingsModel) answerReplace(key string) (settingsModel, tea.Cmd) {
	imp := s.imp
	switch key {
	case "y":
		offer := imp.replace[0]
		s.fillClient(offer.Kind, offer)
		imp.replace = imp.replace[1:]
	case "n":
		imp.replace = imp.replace[1:]
	default:
		return s, nil
	}
	if len(imp.replace) == 0 {
		return s.finishClients(), nil
	}
	return s, nil
}

// finishClients closes the dialog with the cursor on the first client slot
// the import filled.
func (s settingsModel) finishClients() settingsModel {
	imp := s.imp
	field := 0
	if !imp.appliedQB && imp.appliedSab {
		field = 5
	}
	s.section, s.field, s.listFocus = secDownloaders, field, false
	s.closeImport()
	s.err = ""
	return s
}

// clientURL reads a slot's current endpoint.
func (s settingsModel) clientURL(kind string) string {
	if kind == "qbittorrent" {
		return s.draft.QBittorrentURL
	}
	return s.draft.SABnzbdURL
}

// fillClient writes an offer into its slot, keeping Yorkie's category and
// path root, and marks the secret rows the offer left empty.
func (s settingsModel) fillClient(kind string, offer arrimport.ClientOffer) {
	d := s.draft
	if kind == "qbittorrent" {
		d.QBittorrentURL, d.QBittorrentUsername, d.QBittorrentPassword = offer.URL, offer.Username, offer.Password
		s.imp.appliedQB = true
		if offer.NeedsSecret && d.QBittorrentPassword == "" {
			s.needSecret["qbittorrent\x00Password"] = true
		}
		return
	}
	d.SABnzbdURL, d.SABnzbdAPIKey = offer.URL, offer.APIKey
	d.SABnzbdUsername, d.SABnzbdPassword = offer.Username, offer.Password
	s.imp.appliedSab = true
	if !offer.NeedsSecret {
		return
	}
	if d.SABnzbdAPIKey == "" {
		s.needSecret["sabnzbd\x00API key"] = true
	}
	if d.SABnzbdPassword == "" {
		s.needSecret["sabnzbd\x00Password"] = true
	}
}

// replacePrompt is the y/n line for the queued offer, kept as a note so a
// narrow terminal wraps it instead of clipping it.
func (s settingsModel) replacePrompt() string {
	offer := s.imp.replace[0]
	return "Replace " + serviceNames[offer.Kind] + " " + s.clientURL(offer.Kind) + " with " + offer.URL + "? y/n"
}

// formPane renders the dialog in place of the section form while it is
// open.
func (s settingsModel) formPane(width, avail int, st style) []string {
	if s.imp != nil {
		return s.importLines(width, avail, st)
	}
	return s.formLines(width, avail, st)
}

// importLines renders the dialog: the form, or the tick list with its
// first-client note, keeping the cursor inside avail lines. The replace
// prompt itself shows as a note under the panels.
func (s settingsModel) importLines(width, avail int, st style) []string {
	imp := s.imp
	if avail < 1 {
		avail = 1
	}
	var lines []string
	cursor := 0
	if imp.offers {
		lines = imp.offerLines(st, width)
		cursor = min(imp.row, max(len(lines)-1, 0))
		if note := imp.dupKindNote(); note != "" {
			lines = append(lines, st.dim(fit("  "+note, width)))
		}
	} else {
		labelW := min(max(4, cells("API key")), max(width-12, 4))
		valueW := max(width-2-labelW-1, 4)
		for row := range importFormRows {
			marker := "  "
			if row == imp.row {
				marker, cursor = st.accent("▸ "), row
			}
			lines = append(lines, fit(marker+fit(importLabels[row], labelW)+" "+
				fit(imp.formValue(row, st, valueW), valueW), width))
		}
		if imp.fetching {
			lines = append(lines, st.dim(fit("  fetching…", width)))
		}
		if imp.dest == secDownloaders && imp.kind == "prowlarr" {
			lines = append(lines, st.dim(fit("  Prowlarr has no download clients to import", width)))
		}
	}
	from := 0
	if cursor >= avail {
		from = cursor - avail + 1
	}
	if from > len(lines) {
		from = len(lines)
	}
	return lines[from:]
}

// importLabels name the dialog's form rows.
var importLabels = [importFormRows]string{"Kind", "URL", "API key", "Fetch"}

// formValue renders one form row's value. The API key shows a length
// only; the typed text never reaches the screen.
func (imp *importState) formValue(row int, st style, valueW int) string {
	switch row {
	case importKindRow:
		return imp.kind
	case importURLRow:
		if imp.url == "" {
			return st.dim("not set")
		}
		return clipTail(imp.url, valueW)
	case importKeyRow:
		if imp.key == "" {
			return st.dim("not set")
		}
		return st.accent(fmt.Sprintf("%d chars█", len([]rune(imp.key))))
	default:
		return st.dim("enter")
	}
}

// offerTexts spells out one line per shown offer: the service names a
// client by its kind, indexers stand on their own name.
func (imp *importState) offerTexts() []string {
	var out []string
	if imp.dest == secIndexers {
		for _, offer := range imp.indexers {
			out = append(out, offerEntry(offer.Name, offer.URL, offer.NeedsKey))
		}
		return out
	}
	for _, offer := range imp.clients {
		out = append(out, offerEntry(serviceNames[offer.Kind]+" · "+offer.Name, offer.URL, offer.NeedsSecret))
	}
	return out
}

// offerEntry formats an offer: name, endpoint and the key flag.
func offerEntry(name, url string, needs bool) string {
	text := name
	if url != "" {
		text += " · " + url
	}
	if needs {
		text += " · key needed"
	}
	return oneLine.Replace(text)
}

// offerLines renders the tick list: a box, then the offer text.
func (imp *importState) offerLines(st style, width int) []string {
	var out []string
	for i, text := range imp.offerTexts() {
		marker := "  "
		if i == imp.row {
			marker = st.accent("▸ ")
		}
		box := "[ ]"
		if i < len(imp.ticked) && imp.ticked[i] {
			box = st.accent("[x]")
		}
		out = append(out, fit(marker+box+" "+text, width))
	}
	return out
}

// dupKindNote says that ticking a second client of one kind has no
// further effect, while both are ticked.
func (imp *importState) dupKindNote() string {
	if imp.dest != secDownloaders {
		return ""
	}
	seen := map[string]bool{}
	for i, offer := range imp.clients {
		if i >= len(imp.ticked) || !imp.ticked[i] {
			continue
		}
		if seen[offer.Kind] {
			return "only the first " + serviceNames[offer.Kind] + " client is used"
		}
		seen[offer.Kind] = true
	}
	return ""
}
