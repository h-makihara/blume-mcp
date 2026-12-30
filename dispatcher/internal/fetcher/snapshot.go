package fetcher

import (
	"context"
	"errors"
	"fmt"
	"time"

	"blume-mcp/dispatcher/internal/model"
)

// FetchMultiple refreshes documents, reusing cached content on 304 or failure.
// Only fresh content, a reusable 304, or an empty catalog advances the generation.
func (f *Fetcher) FetchMultiple(ctx context.Context, instances []model.Instance) (*model.Snapshot, error) {
	previous := f.snapshot.Get()
	previousDocs := make(map[string]model.Document, len(previous.Documents))
	for _, doc := range previous.Documents {
		previousDocs[doc.InstanceName] = doc
	}

	documents := make([]model.Document, 0, len(instances))
	hasSuccess := false
	hasFailure := false
	for _, inst := range instances {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cached, hasCached := previousDocs[inst.Name]
		if !hasCached || cached.SourceURL != inst.LLMSURL {
			cached = model.Document{}
			hasCached = false
		}
		doc, err := f.FetchLLMS(ctx, inst, cached.ETag, cached.LastModified)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch {
		case err == nil:
			documents = append(documents, doc)
			hasSuccess = true
		case errors.Is(err, ErrNotModified) && hasCached:
			documents = append(documents, cached)
			hasSuccess = true
		default:
			hasFailure = true
			if hasCached {
				documents = append(documents, cached)
			}
		}
	}

	var next *model.Snapshot
	switch {
	case len(instances) == 0 || hasSuccess:
		next = &model.Snapshot{
			Generation:         previous.Generation + 1,
			PreviousGeneration: previous.Generation,
			Documents:          documents,
			LastFetchedAt:      time.Now(),
			Ready:              true,
			IsStale:            hasFailure,
		}
	case previous.Generation == 0:
		// Initial failure cannot make the dispatcher ready.
		next = &model.Snapshot{
			Documents:     []model.Document{},
			LastFetchedAt: time.Now(),
			IsStale:       hasFailure,
		}
	default:
		// Only a complete compatible previous snapshot may survive total failure.
		if len(documents) != len(previous.Documents) {
			return nil, fmt.Errorf("refresh failed with incompatible cached sources")
		}
		// Total failure preserves the previous generation and fetch timestamp.
		next = previous
		next.IsStale = true
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.snapshot.Set(next)
	return next, nil
}
