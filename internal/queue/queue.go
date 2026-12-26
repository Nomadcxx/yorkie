package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Nomadcxx/yorkie/internal/audiobookshelf"
)

const PollInterval = 10 * time.Second

const (
	Queued      = "queued"
	Downloading = "downloading"
	Paused      = "paused"
	Seeding     = "seeding"
	Completed   = "completed"
	Failed      = "failed"
	Unknown     = "unknown"
)

type LibraryStatus string

const (
	LibraryPending    LibraryStatus = "pending"
	LibraryUnverified LibraryStatus = "unverified"
	LibraryAvailable  LibraryStatus = "available"
	LibraryDisabled   LibraryStatus = "disabled"
)

type Item struct {
	Backend string `json:"backend"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	State   string `json:"state"`
	// Stage names the work after the download, such as "unpacking".
	Stage         string        `json:"stage,omitempty"`
	Complete      bool          `json:"complete"`
	Progress      *float64      `json:"progress,omitempty"`
	BytesTotal    *int64        `json:"bytes_total,omitempty"`
	BytesDone     *int64        `json:"bytes_done,omitempty"`
	DownloadBPS   *int64        `json:"download_bps,omitempty"`
	UploadBPS     *int64        `json:"upload_bps,omitempty"`
	ETASeconds    *int64        `json:"eta_seconds,omitempty"`
	Category      string        `json:"category,omitempty"`
	Error         string        `json:"error,omitempty"`
	FinalPath     string        `json:"-"`
	LibraryStatus LibraryStatus `json:"library_status,omitempty"`
	LibraryItemID string        `json:"library_item_id,omitempty"`
}

// Snapshot is one queue view. A backend listed in BackendError is stale: its
// items, if any, are the last good ones observed at Observed.
type Snapshot struct {
	Items        []Item               `json:"items"`
	BackendError map[string]string    `json:"backend_errors,omitempty"`
	Observed     map[string]time.Time `json:"backend_observed_at,omitempty"`
	LibraryError string               `json:"library_error,omitempty"`
	StoreError   string               `json:"store_error,omitempty"`
}

// Controller is a backend's per-item queue control.
type Controller interface {
	Pause(context.Context, string) error
	Resume(context.Context, string) error
}

type Backend struct {
	Name string
	// Scope identifies the instance and category, so a profile switch never
	// restores another instance's snapshot.
	Scope    string
	PathRoot string
	Reader   interface {
		Items(context.Context) ([]Item, error)
	}
}

// Store keeps each backend's last successful snapshot across restarts.
type Store interface {
	SaveQueueSnapshot(ctx context.Context, scope string, observed time.Time, data []byte) error
	QueueSnapshot(ctx context.Context, scope string) (time.Time, []byte, error)
}

type Service struct {
	mu        sync.Mutex
	abs       *audiobookshelf.Client
	pathRoot  string
	backends  []Backend
	store     Store
	lastItems [][]Item
	observed  []time.Time
	saved     []savedSnapshot
	confirmed map[string]libraryMatch
}

// savedSnapshot is the last write per backend; an unchanged queue is only
// rewritten once a minute, which keeps its "last seen" time close.
type savedSnapshot struct {
	data []byte
	at   time.Time
}

const resaveAfter = time.Minute

// ponytail: reuse a successful match for five minutes. Use an indexed path
// lookup if full library scans get expensive.
const libraryRecheckAfter = 5 * time.Minute

type libraryMatch struct {
	id        string
	checkedAt time.Time
}

func New(abs *audiobookshelf.Client, pathRoot string, backends ...Backend) *Service {
	return &Service{abs: abs, pathRoot: pathRoot, backends: backends, lastItems: make([][]Item, len(backends)), observed: make([]time.Time, len(backends)), saved: make([]savedSnapshot, len(backends))}
}

func (s *Service) UseStore(store Store) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store = store
}

// storedItem keeps the completion path that Item omits from output, so
// library checks resume after a restart.
type storedItem struct {
	Item
	Path string `json:"final_path,omitempty"`
}

func (b Backend) storeScope() string { return b.Name + " " + b.Scope }

func (s *Service) save(ctx context.Context, backend int, observed time.Time, items []Item) error {
	stored := make([]storedItem, len(items))
	for i, item := range items {
		stored[i] = storedItem{item, item.FinalPath}
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	last := s.saved[backend]
	if bytes.Equal(data, last.data) && observed.Sub(last.at).Abs() < resaveAfter {
		return nil
	}
	if err := s.store.SaveQueueSnapshot(ctx, s.backends[backend].storeScope(), observed, data); err != nil {
		return err
	}
	s.saved[backend] = savedSnapshot{data, observed}
	return nil
}

func (s *Service) load(ctx context.Context, b Backend) ([]Item, time.Time) {
	observed, data, err := s.store.QueueSnapshot(ctx, b.storeScope())
	var stored []storedItem
	if err != nil || json.Unmarshal(data, &stored) != nil {
		return nil, time.Time{}
	}
	items := make([]Item, len(stored))
	for i, item := range stored {
		items[i] = item.Item
		items[i].FinalPath = item.Path
	}
	return items, observed
}

func (s *Service) Refresh(ctx context.Context) Snapshot {
	return s.refreshAt(ctx, time.Now())
}

func (s *Service) refreshAt(ctx context.Context, now time.Time) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := Snapshot{Items: []Item{}, BackendError: make(map[string]string), Observed: make(map[string]time.Time)}
	type result struct {
		items []Item
		err   error
	}
	results := make([]result, len(s.backends))
	var pending sync.WaitGroup
	for i, backend := range s.backends {
		pending.Go(func() { results[i].items, results[i].err = backend.Reader.Items(ctx) })
	}
	pending.Wait()

	var paths []string
	mapped := make(map[int]string)
	confirmed := make(map[string]libraryMatch)
	for i, backend := range s.backends {
		if results[i].err != nil {
			out.BackendError[backend.Name] = results[i].err.Error()
			if s.observed[i].IsZero() && s.store != nil {
				s.lastItems[i], s.observed[i] = s.load(ctx, backend)
			}
		} else {
			s.lastItems[i], s.observed[i] = results[i].items, time.Now().UTC()
			if s.store != nil {
				if err := s.save(ctx, i, s.observed[i], results[i].items); err != nil {
					out.StoreError = "could not save the queue snapshot"
				}
			}
		}
		if !s.observed[i].IsZero() {
			out.Observed[backend.Name] = s.observed[i]
		}
		for _, item := range s.lastItems[i] {
			item.Backend = backend.Name
			item.Title = cleanText(item.Title)
			// Errors quote poster-controlled filenames.
			item.Error, item.Category = truncate(cleanText(item.Error), 300), cleanText(item.Category)
			if item.Complete {
				p := mappedPath(item.FinalPath, backend.PathRoot, s.pathRoot)
				match := s.confirmed[p]
				switch {
				case s.abs == nil:
					item.LibraryStatus = LibraryDisabled
				case p == "":
					item.LibraryStatus = LibraryUnverified
					out.LibraryError = "completed path missing or outside the configured mount"
				case match.id != "" && now.Sub(match.checkedAt) < libraryRecheckAfter:
					item.LibraryStatus, item.LibraryItemID = LibraryAvailable, match.id
					confirmed[p] = match
				default:
					item.LibraryStatus = LibraryPending
					mapped[len(out.Items)] = p
					paths = append(paths, p)
				}
			}
			out.Items = append(out.Items, item)
		}
	}
	if len(paths) > 0 {
		lookupCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		matches, err := s.abs.Find(lookupCtx, paths)
		cancel()
		if err != nil {
			out.LibraryError = err.Error()
		}
		for i, p := range mapped {
			if id := matches[p]; id != "" {
				out.Items[i].LibraryStatus, out.Items[i].LibraryItemID = LibraryAvailable, id
				confirmed[p] = libraryMatch{id: id, checkedAt: now}
			} else if err != nil {
				out.Items[i].LibraryStatus = LibraryUnverified
			}
		}
	}
	s.confirmed = confirmed
	return out
}

func mappedPath(finalPath, from, to string) string {
	if !path.IsAbs(finalPath) || strings.ContainsRune(finalPath, 0) {
		return ""
	}
	p := path.Clean(finalPath)
	if p == "/" {
		return ""
	}
	if from == "" {
		return p
	}
	prefix := strings.TrimSuffix(path.Clean(from), "/") + "/"
	p, ok := strings.CutPrefix(p, prefix)
	if !ok || p == "" || !path.IsAbs(to) {
		return ""
	}
	return path.Join(to, p)
}

func cleanText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, s))
}

func truncate(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}

// ETAText is a remaining time in its two largest units.
func ETAText(seconds int64) string {
	switch {
	case seconds < 0:
		return ""
	case seconds >= 100*24*3600:
		return "∞"
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	default:
		return fmt.Sprintf("%dh%02dm", seconds/3600, seconds%3600/60)
	}
}

// Text is the shared human-readable queue view.
func (s Snapshot) Text() string {
	var out strings.Builder
	if len(s.Items) == 0 {
		if len(s.BackendError) == 0 {
			out.WriteString("No download jobs\n")
		}
	}
	for _, item := range s.Items {
		status := item.State
		if item.Stage != "" {
			status = item.Stage
		}
		if item.Progress != nil && !item.Complete && item.State != Failed {
			status += fmt.Sprintf(" %.0f%%", min(max(*item.Progress, 0), 1)*100)
		}
		if item.ETASeconds != nil && item.State == Downloading {
			if eta := ETAText(*item.ETASeconds); eta != "" {
				status += ", " + eta + " left"
			}
		}
		switch item.LibraryStatus {
		case LibraryPending:
			status = "Complete, awaiting Audiobookshelf"
		case LibraryUnverified:
			status = "Complete, Audiobookshelf unverified"
		case LibraryAvailable:
			status = "Available in Audiobookshelf"
		}
		fmt.Fprintf(&out, "%s [%s] %s\n", status, item.Backend, item.Title)
	}
	for _, name := range []string{"qbittorrent", "sabnzbd"} {
		if err := s.BackendError[name]; err != "" {
			if at, ok := s.Observed[name]; ok {
				fmt.Fprintf(&out, "%s offline, showing jobs last seen %s (%s)\n", name, at.Local().Format(time.DateTime), err)
			} else {
				fmt.Fprintf(&out, "%s offline, no jobs observed yet (%s)\n", name, err)
			}
		}
	}
	if s.LibraryError != "" {
		fmt.Fprintf(&out, "Audiobookshelf check: %s\n", s.LibraryError)
	}
	if s.StoreError != "" {
		fmt.Fprintln(&out, s.StoreError)
	}
	return strings.TrimRight(out.String(), "\n")
}
