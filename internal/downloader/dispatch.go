package downloader

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/grab"
	"github.com/Nomadcxx/yorkie/internal/queue"
	"github.com/Nomadcxx/yorkie/internal/store"
)

var ErrPending = errors.New("submission outcome is unresolved. Check the selected downloader before retrying")

type Resolver interface {
	Name() string
	Artifact(context.Context, catalog.Entry) (artifact.Artifact, error)
}

type Target struct {
	Name, Category, Scope string
	Client                interface {
		Add(context.Context, artifact.Artifact) (string, error)
	}
}

type Receipt struct {
	Backend  string `json:"backend"`
	RemoteID string `json:"remote_id"`
	Category string `json:"category"`
	// Already marks an earlier send: nothing new was submitted.
	Already bool `json:"already_sent,omitempty"`
}

type Dispatcher struct {
	db           *store.DB
	torrent, nzb Target
	sources      []Resolver
}

func NewDispatcher(db *store.DB, torrent, nzb Target, sources ...Resolver) *Dispatcher {
	return &Dispatcher{db: db, torrent: torrent, nzb: nzb, sources: sources}
}

// Submit is invoked after the caller has obtained explicit confirmation.
func (d *Dispatcher) Submit(ctx context.Context, id catalog.Identity) (Receipt, error) {
	lock, err := d.db.LockSubmissions(false)
	if errors.Is(err, store.ErrSubmissionInProgress) {
		return Receipt{}, errors.New("manual release in progress; try again after it finishes")
	}
	if err != nil {
		return Receipt{}, errors.New("could not lock submission state")
	}
	defer lock.Close()

	entry, target, err := d.entry(ctx, id)
	if err != nil {
		return Receipt{}, err
	}
	existing, err := d.db.Submission(ctx, id)
	if err == nil {
		return d.reconcile(ctx, id, target, existing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Receipt{}, errors.New("could not read submission state")
	}

	var resolver Resolver
	for _, source := range d.sources {
		if source.Name() == id.Source {
			resolver = source
			break
		}
	}
	if resolver == nil {
		return Receipt{}, errors.New("source is not configured for this entry")
	}

	var resolved artifact.Artifact
	if entry.Kind == catalog.KindTorrent {
		resolved, err = fetch(ctx, resolver, entry)
		if errors.Is(err, artifact.ErrUnsupportedTorrentVersion) {
			return Receipt{}, artifact.ErrUnsupportedTorrentVersion
		}
		if err != nil {
			return Receipt{}, errors.New(catalog.SourceFailure(err))
		}
		if resolved.Kind != entry.Kind || resolved.InfoHash == "" || len(resolved.Bytes) == 0 {
			return Receipt{}, errors.New("source did not return a validated torrent")
		}
	}
	err = d.db.Reserve(ctx, id, target.Name, target.Category, resolved.InfoHash, target.Scope, time.Now().UTC())
	if errors.Is(err, store.ErrAlreadyReserved) {
		return Receipt{}, ErrPending
	}
	if err != nil {
		return Receipt{}, errors.New("could not reserve submission")
	}

	if entry.Kind == catalog.KindNZB {
		resolved, err = fetch(ctx, resolver, entry)
		if errors.Is(err, artifact.ErrResolutionUncertain) {
			return Receipt{}, ErrPending
		}
		if err != nil {
			return Receipt{}, d.release(ctx, id, errors.New(catalog.SourceFailure(err)))
		}
		if resolved.Kind != entry.Kind || len(resolved.Bytes) == 0 {
			return Receipt{}, d.release(ctx, id, errors.New("source did not return a validated NZB"))
		}
	}
	backend := displayName(target.Name)
	grab.Report(ctx, "send", "Sending to "+backend+"…", grab.Running)
	remoteID, err := target.Client.Add(ctx, resolved)
	if errors.Is(err, ErrRejected) {
		grab.Report(ctx, "send", backend+" did not accept it", grab.Failed)
		return Receipt{}, d.release(ctx, id, err)
	}
	if err != nil || remoteID == "" || (resolved.InfoHash != "" && resolved.InfoHash != remoteID) {
		receipt, err := d.reconcile(ctx, id, target, store.Submission{Backend: target.Name, Category: target.Category, Scope: target.Scope, ExpectedRemoteID: resolved.InfoHash})
		reportSent(ctx, backend, err)
		return receipt, err
	}
	receipt, err := d.record(ctx, id, target, remoteID)
	reportSent(ctx, backend, err)
	return receipt, err
}

// entry loads an entry and the downloader its kind goes to.
func (d *Dispatcher) entry(ctx context.Context, id catalog.Identity) (catalog.Entry, Target, error) {
	entry, err := d.db.Entry(ctx, id)
	if err != nil {
		return entry, Target{}, errors.New("catalog entry was not found")
	}
	target := d.torrent
	if entry.Kind == catalog.KindNZB {
		target = d.nzb
	}
	if target.Client == nil {
		return entry, target, errors.New("downloader is not configured for this entry")
	}
	return entry, target, nil
}

// SentState is what became of an earlier submission.
type SentState int

const (
	NotSent SentState = iota
	// Held is a reservation whose outcome was never confirmed.
	Held
	// Active is a job the downloader is still working on or has paused.
	Active
	FailedJob
	Finished
	// Gone is a job the downloader no longer lists.
	Gone
	// Elsewhere was sent to a downloader that is not the configured one.
	Elsewhere
)

type Previous struct {
	State   SentState
	Backend string
}

// Status reports what became of an entry's earlier submission, asking the
// downloader about its job. It changes nothing except to confirm a held
// torrent that did arrive.
func (d *Dispatcher) Status(ctx context.Context, id catalog.Identity) (Previous, error) {
	previous, _, err := d.status(ctx, id)
	return previous, err
}

func (d *Dispatcher) status(ctx context.Context, id catalog.Identity) (Previous, store.Submission, error) {
	existing, err := d.db.Submission(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Previous{}, existing, nil
	}
	if err != nil {
		return Previous{}, existing, errors.New("could not read submission state")
	}
	previous := Previous{State: Held, Backend: existing.Backend}
	target := d.torrent
	if existing.Backend == d.nzb.Name {
		target = d.nzb
	}
	if existing.RemoteID == "" {
		receipt, err := d.reconcile(ctx, id, target, existing)
		if err != nil {
			return previous, existing, nil
		}
		existing.RemoteID = receipt.RemoteID
	}
	finder, ok := target.Client.(interface {
		Find(context.Context, string) (queue.Item, bool, error)
	})
	if !ok || existing.Backend != target.Name || existing.Scope != target.Scope {
		previous.State = Elsewhere
		return previous, existing, nil
	}
	item, found, err := finder.Find(ctx, existing.RemoteID)
	if err != nil {
		return previous, existing, err
	}
	switch {
	case !found:
		previous.State = Gone
	case item.State == queue.Failed:
		previous.State = FailedJob
	case item.Complete || item.State == queue.Completed || item.State == queue.Seeding:
		previous.State = Finished
	default:
		previous.State = Active
	}
	return previous, existing, nil
}

// Resubmit clears an earlier submission and sends the entry again. The caller
// has shown the user its Status and obtained confirmation. A job that is
// still active is never sent twice.
func (d *Dispatcher) Resubmit(ctx context.Context, id catalog.Identity) (Receipt, error) {
	if _, _, err := d.entry(ctx, id); err != nil {
		return Receipt{}, err
	}
	if err := d.clear(ctx, id); err != nil {
		return Receipt{}, err
	}
	return d.Submit(ctx, id)
}

func (d *Dispatcher) clear(ctx context.Context, id catalog.Identity) error {
	// The exclusive lock keeps a send in flight, here or in another Yorkie,
	// from having its reservation cleared under it.
	lock, err := d.db.LockSubmissions(true)
	if errors.Is(err, store.ErrSubmissionInProgress) {
		return errors.New("another download is being sent; try again when it finishes")
	}
	if err != nil {
		return errors.New("could not lock submission state")
	}
	defer lock.Close()
	previous, existing, err := d.status(ctx, id)
	if err != nil {
		return fmt.Errorf("could not check %s; nothing was sent", displayName(previous.Backend))
	}
	switch {
	case previous.State == NotSent:
		return nil
	case previous.State == Active:
		return ErrStillActive
	case existing.RemoteID == "":
		err = d.db.Release(ctx, id)
	default:
		err = d.db.Forget(ctx, id, existing.RemoteID)
	}
	if err != nil {
		return errors.New("could not clear the earlier submission")
	}
	return nil
}

// fetch resolves an entry, reporting it as one step. abook.link reports its
// own, because it unlocks and then searches.
func fetch(ctx context.Context, resolver Resolver, entry catalog.Entry) (artifact.Artifact, error) {
	if resolver.Name() == "abooklink" {
		return resolver.Artifact(ctx, entry)
	}
	source := displayName(resolver.Name())
	grab.Report(ctx, "fetch", "Fetching from "+source+"…", grab.Running)
	resolved, err := resolver.Artifact(ctx, entry)
	if err != nil {
		grab.Report(ctx, "fetch", source+" did not provide it", grab.Failed)
		return resolved, err
	}
	grab.Report(ctx, "fetch", "Fetched from "+source, grab.Done)
	return resolved, nil
}

func reportSent(ctx context.Context, backend string, err error) {
	if err != nil {
		grab.Report(ctx, "send", "Unconfirmed by "+backend, grab.Failed)
		return
	}
	grab.Report(ctx, "send", "Sent to "+backend, grab.Done)
}

// displayName is a built-in service as users know it. Indexers keep the name
// they were given.
func displayName(name string) string {
	if d, ok := map[string]string{"audiobookbay": "AudioBookBay", "qbittorrent": "qBittorrent", "sabnzbd": "SABnzbd"}[name]; ok {
		return d
	}
	return name
}

func (d *Dispatcher) reconcile(ctx context.Context, id catalog.Identity, target Target, existing store.Submission) (Receipt, error) {
	if existing.RemoteID != "" {
		return Receipt{Backend: existing.Backend, RemoteID: existing.RemoteID, Category: existing.Category, Already: true}, nil
	}
	if existing.Scope != target.Scope || existing.Backend != target.Name || existing.Category != target.Category || existing.ExpectedRemoteID == "" {
		return Receipt{}, ErrPending
	}
	finder, ok := target.Client.(interface {
		Lookup(context.Context, string) (bool, error)
	})
	if !ok {
		return Receipt{}, ErrPending
	}
	found, err := finder.Lookup(ctx, existing.ExpectedRemoteID)
	if err != nil || !found {
		return Receipt{}, ErrPending
	}
	return d.record(ctx, id, target, existing.ExpectedRemoteID)
}

func (d *Dispatcher) record(ctx context.Context, id catalog.Identity, target Target, remoteID string) (Receipt, error) {
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := d.db.Acknowledge(save, id, remoteID, time.Now().UTC()); err != nil {
		existing, err := d.db.Submission(save, id)
		if err != nil || existing.RemoteID != remoteID {
			return Receipt{}, ErrPending
		}
	}
	return Receipt{Backend: target.Name, RemoteID: remoteID, Category: target.Category}, nil
}

func (d *Dispatcher) release(ctx context.Context, id catalog.Identity, cause error) error {
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := d.db.Release(save, id); err != nil {
		return ErrPending
	}
	return cause
}
