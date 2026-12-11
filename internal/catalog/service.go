package catalog

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Nomadcxx/yorkie/internal/httpx"
)

var Categories = [...]Category{History, Lecture, SciFi, PostApocalyptic, Political, Science, Philosophy, GeneralFiction, ActionAdventure}

func ParseCategory(raw string) (Category, bool) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "scifi":
		value = string(SciFi)
	case "post-apocalyptic":
		value = string(PostApocalyptic)
	}
	category := Category(value)
	return category, slices.Contains(Categories[:], category)
}

func ParseIdentity(key string) (Identity, bool) {
	source, id, ok := strings.Cut(key, ":")
	return Identity{Source: source, SourceID: id}, ok && source != "" && id != "" && CleanText(key, 512) == key
}

// ErrNoCategories is Latest's answer from a source that only searches, such as
// a Usenet indexer. A browse skips that source.
var ErrNoCategories = errors.New("source has no categories")

type Source interface {
	Name() string
	Search(context.Context, string) ([]Entry, error)
	Latest(context.Context, Category) ([]Entry, error)
	Details(context.Context, Entry) (Entry, error)
}

type SourceStatus struct {
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

type Discovery struct {
	Entries []Entry                 `json:"entries"`
	Sources map[string]SourceStatus `json:"sources"`
}

type Repository interface {
	UpsertSummary(context.Context, Entry, time.Time) error
	OpenEntry(context.Context, Entry, time.Time) error
	Entry(context.Context, Identity) (Entry, error)
	ListEntries(context.Context, Category, string) ([]Entry, error)
	SaveListing(context.Context, Category, string, []string) error
	ListedEntries(context.Context, Category) ([]Entry, error)
	SaveSourceStatus(context.Context, string, SourceStatus) error
	SourceStatuses(context.Context) (map[string]SourceStatus, error)
}

// Enricher looks an entry up elsewhere and returns it with metadata added.
type Enricher interface {
	Enrich(context.Context, Entry) (Entry, error)
}

type Service struct {
	db       Repository
	sources  []Source
	enricher Enricher
}

// UseEnricher fills fields a source leaves empty when an entry is opened.
func (s *Service) UseEnricher(e Enricher) { s.enricher = e }

func NewService(db Repository, sources ...Source) *Service {
	return &Service{db: db, sources: sources}
}

// Listed returns the entries of category's latest successful listing.
func (s *Service) Listed(ctx context.Context, category Category) ([]Entry, error) {
	return s.db.ListedEntries(ctx, category)
}

func (s *Service) Statuses(ctx context.Context) (map[string]SourceStatus, error) {
	return s.db.SourceStatuses(ctx)
}

// Discover publishes whole snapshots as each request finishes. A search asks
// every source once; a browse asks every source for each category. Persisted
// entries supplement the results of a request that failed.
func (s *Service) Discover(ctx context.Context, text string, categories []Category, emit func(Discovery)) (Discovery, error) {
	out := Discovery{Entries: []Entry{}, Sources: map[string]SourceStatus{}}
	if len(s.sources) == 0 {
		return out, errors.New("no catalog sources are configured")
	}
	if len(categories) == 0 {
		categories = []Category{""}
	}
	type result struct {
		name     string
		category Category
		entries  []Entry
		err      error
	}
	results := make(chan result, len(s.sources)*len(categories))
	for _, source := range s.sources {
		for _, category := range categories {
			go func() {
				var entries []Entry
				var err error
				if category == "" {
					entries, err = source.Search(ctx, text)
				} else {
					entries, err = source.Latest(ctx, category)
				}
				results <- result{source.Name(), category, entries, err}
			}()
		}
	}
	succeeded := 0
	seen := map[Identity]bool{}
	stale := map[Category][]Entry{}
	for range cap(results) {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case result := <-results:
			if errors.Is(result.err, ErrNoCategories) {
				continue // a search-only source has no part in a browse
			}
			now := time.Now().UTC()
			status := SourceStatus{CheckedAt: now}
			if result.err == nil {
				succeeded++
				var listed []string
				for _, e := range result.entries {
					e = e.Flatten()
					if e.Source != result.name || e.SourceID == "" || e.Title == "" {
						continue
					}
					listed = append(listed, e.SourceID)
					if seen[e.Identity] {
						continue
					}
					if err := s.db.UpsertSummary(ctx, e, now); err != nil {
						return out, errors.New("could not save catalog entry")
					}
					stored, err := s.db.Entry(ctx, e.Identity)
					if err != nil {
						return out, errors.New("could not read saved catalog entry")
					}
					out.Entries = append(out.Entries, stored.Flatten())
					seen[e.Identity] = true
				}
				if result.category != "" {
					// The listing only feeds Home's counts; a failed save must
					// not cost the user the other results.
					_ = s.db.SaveListing(ctx, result.category, result.name, listed)
				}
				if previous, ok := out.Sources[result.name]; ok && previous.Error != "" {
					// One failed category marks the source for the whole browse.
					status.Error = previous.Error
				}
			} else {
				status.Error = SourceFailure(result.err)
				cached, ok := stale[result.category]
				if !ok {
					var err error
					cached, err = s.db.ListEntries(ctx, result.category, text)
					if err != nil {
						return out, errors.New("could not load cached catalog entries")
					}
					stale[result.category] = cached
				}
				for _, entry := range cached {
					if entry.Source == result.name && !seen[entry.Identity] {
						out.Entries = append(out.Entries, entry.Flatten())
						seen[entry.Identity] = true
					}
				}
			}
			out.Sources[result.name] = status
			if err := s.db.SaveSourceStatus(ctx, result.name, status); err != nil {
				return out, errors.New("could not save source status")
			}
			if emit != nil {
				emit(Discovery{Entries: slices.Clone(out.Entries), Sources: maps.Clone(out.Sources)})
			}
		}
	}
	if succeeded == 0 {
		return out, errors.New("all catalog sources are unavailable")
	}
	return out, nil
}

func (s *Service) Open(ctx context.Context, id Identity) (Entry, error) {
	entry, err := s.db.Entry(ctx, id)
	if err != nil {
		return Entry{}, errors.New("catalog entry was not found")
	}
	if entry.DetailsFetchedAt != nil {
		return entry.Flatten(), nil
	}
	for _, source := range s.sources {
		if source.Name() != id.Source {
			continue
		}
		detail, err := source.Details(ctx, entry)
		if err != nil {
			return Entry{}, errors.New(SourceFailure(err))
		}
		if detail.Identity != id {
			return Entry{}, errors.New("source returned details for a different entry")
		}
		detail = s.enrich(ctx, detail)
		if err := s.db.OpenEntry(ctx, detail.Flatten(), time.Now().UTC()); err != nil {
			return Entry{}, errors.New("could not save details")
		}
		entry, err := s.db.Entry(ctx, id)
		return entry.Flatten(), err
	}
	return Entry{}, errors.New("catalog source is not configured")
}

// enrich fills the entry's empty cover, author, narrator and description from
// the enricher. The lookup is best effort: a failure leaves the entry as is.
func (s *Service) enrich(ctx context.Context, e Entry) Entry {
	if s.enricher == nil || (e.CoverURL != "" && e.Author != "" && e.Narrator != "" && e.Description != "") {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	found, err := s.enricher.Enrich(ctx, e)
	if err != nil {
		return e
	}
	for _, field := range []struct {
		have  *string
		found string
	}{
		{&e.CoverURL, found.CoverURL}, {&e.Author, found.Author}, {&e.Narrator, found.Narrator}, {&e.Description, found.Description},
	} {
		if *field.have == "" {
			*field.have = field.found
		}
	}
	return e
}

// PublicError carries text a source wrote itself and vouches is safe to show;
// never a service's response text.
type PublicError struct{ Text string }

func (e *PublicError) Error() string { return e.Text }

func SourceFailure(err error) string {
	var pub *PublicError
	if errors.As(err, &pub) && pub.Text != "" {
		return pub.Text
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	for _, failure := range []error{httpx.ErrBlocked, httpx.ErrUnauthorized, httpx.ErrNotFound, httpx.ErrRateLimited, httpx.ErrTemporary, httpx.ErrResponseTooLarge, httpx.ErrRedirect, context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, failure) {
			return failure.Error()
		}
	}
	return "source request failed"
}

// Printable replaces control and bidirectional-control characters with
// spaces, keeping newlines.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) || (unicode.IsControl(r) && r != '\n') {
			return ' '
		}
		return r
	}, s)
}

// CleanText is Printable text cut to limit runes and trimmed.
func CleanText(s string, limit int) string {
	s = Printable(s)
	var count int
	for i := range s {
		if count == limit {
			return strings.TrimSpace(s[:i])
		}
		count++
	}
	return strings.TrimSpace(s)
}
