package abooklink

import (
	"context"
	"errors"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/grab"
)

// NZBFinder resolves an unlocked release's search code to validated NZB bytes.
type NZBFinder interface {
	Find(ctx context.Context, code string) ([]byte, error)
}

// Artifact runs only after a confirmed download. It unlocks the release via
// the developer API (which thanks the post when needed), then resolves the
// returned search string to an NZB.
func (p *Provider) Artifact(ctx context.Context, entry catalog.Entry) (artifact.Artifact, error) {
	if entry.Source != name || !validID(entry.SourceID) {
		return artifact.Artifact{}, errors.New("invalid abook.link discussion ID")
	}
	if p.finder == nil {
		return artifact.Artifact{}, errors.New("no NZB indexer is configured")
	}
	if err := p.acquire(ctx); err != nil {
		return artifact.Artifact{}, err
	}
	defer p.release()

	grab.Report(ctx, "unlock", "Unlocking on abook.link…", grab.Running)
	unlocked, err := p.postUnlock(ctx, entry.SourceID)
	if err != nil {
		grab.Report(ctx, "unlock", "abook.link did not unlock it", grab.Failed)
		return artifact.Artifact{}, err
	}
	grab.Report(ctx, "unlock", "Unlocked on abook.link", grab.Done)
	search := strings.TrimSpace(unlocked.SearchString)
	password := strings.TrimSpace(deref(unlocked.Password))
	data, err := p.finder.Find(ctx, search)
	if err != nil {
		return artifact.Artifact{}, err
	}
	return artifact.Artifact{
		Kind:     catalog.KindNZB,
		Filename: artifact.JobName(entry.Title, "abooklink-"+entry.SourceID) + ".nzb",
		Bytes:    data,
		Password: password,
	}, nil
}
