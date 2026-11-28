package downloader

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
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

	entry, err := d.db.Entry(ctx, id)
	if err != nil {
		return Receipt{}, errors.New("catalog entry was not found")
	}
	target := d.torrent
	if entry.Kind == catalog.KindNZB {
		target = d.nzb
	}
	if target.Client == nil {
		return Receipt{}, errors.New("downloader is not configured for this entry")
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
		resolved, err = resolver.Artifact(ctx, entry)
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
		resolved, err = resolver.Artifact(ctx, entry)
		if errors.Is(err, artifact.ErrResolutionUncertain) {
			return Receipt{}, ErrPending
		}
		if errors.Is(err, artifact.ErrNotIndexed) {
			return Receipt{}, d.release(ctx, id, artifact.ErrNotIndexed)
		}
		if err != nil {
			return Receipt{}, d.release(ctx, id, errors.New(catalog.SourceFailure(err)))
		}
		if resolved.Kind != entry.Kind || len(resolved.Bytes) == 0 {
			return Receipt{}, d.release(ctx, id, errors.New("source did not return a validated NZB"))
		}
	}
	remoteID, err := target.Client.Add(ctx, resolved)
	if errors.Is(err, ErrRejected) {
		return Receipt{}, d.release(ctx, id, ErrRejected)
	}
	if err != nil || remoteID == "" || (resolved.InfoHash != "" && resolved.InfoHash != remoteID) {
		return d.reconcile(ctx, id, target, store.Submission{Backend: target.Name, Category: target.Category, Scope: target.Scope, ExpectedRemoteID: resolved.InfoHash})
	}
	return d.record(ctx, id, target, remoteID)
}

func (d *Dispatcher) reconcile(ctx context.Context, id catalog.Identity, target Target, existing store.Submission) (Receipt, error) {
	if existing.RemoteID != "" {
		return Receipt{Backend: existing.Backend, RemoteID: existing.RemoteID, Category: existing.Category}, nil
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
