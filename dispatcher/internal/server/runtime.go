package server

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"blume-mcp/dispatcher/internal/index"
	"blume-mcp/dispatcher/internal/model"
	"blume-mcp/dispatcher/internal/router"
)

var (
	ErrNotReady           = errors.New("runtime not ready")
	ErrRefreshUnavailable = errors.New("refresh snapshot unavailable")
)

// Catalog discovers the enabled MCP instances.
type Catalog interface {
	Discover(context.Context) ([]model.Instance, error)
}

// Fetcher builds a document snapshot for the supplied catalog.
type Fetcher interface {
	FetchMultiple(context.Context, []model.Instance) (*model.Snapshot, error)
}

// RouteResult pairs routing results with the generation that produced them.
type RouteResult struct {
	Generation string
	Stale      bool
	Candidates []model.Candidate
	Instances  []model.Instance // endpoints from the same generation as Candidates
}

// View is an owned copy of the currently published runtime metadata.
type View struct {
	Generation string
	Ready      bool
	Stale      bool
	Instances  []model.Instance
}

type routeService interface {
	Route(context.Context, string, int) ([]model.Candidate, error)
}

// state and everything reachable from it are immutable after publication.
type state struct {
	generation string
	ready      bool
	stale      bool
	instances  []model.Instance
	router     routeService
}

// Runtime serializes refreshes while allowing reads of the last complete generation.
type Runtime struct {
	mu             sync.Mutex
	current        atomic.Pointer[state]
	catalog        Catalog
	fetcher        Fetcher
	minScore       float64
	ambiguityDelta float64
	// lastInstances is protected by mu. Nil means discovery has not succeeded;
	// a non-nil empty slice records a successfully discovered empty catalog.
	lastInstances []model.Instance
	catalogStale  bool // protected by mu; cleared only by successful discovery
}

// NewRuntime creates an initially unready runtime with the supplied score settings.
func NewRuntime(catalog Catalog, fetcher Fetcher, minScore, ambiguityDelta float64) *Runtime {
	r := &Runtime{catalog: catalog, fetcher: fetcher, minScore: minScore, ambiguityDelta: ambiguityDelta}
	r.current.Store(&state{})
	return r
}

// RefreshCatalog discovers instances, then builds and publishes their routing generation.
func (r *Runtime) RefreshCatalog(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		r.catalogStale = true
		r.markStale()
		return err
	}
	instances, err := r.catalog.Discover(ctx)
	if err != nil {
		r.catalogStale = true
		r.markStale()
		return fmt.Errorf("discover catalog: %w", err)
	}
	// Remember successful discovery even if fetching or building later fails.
	// The retry set owns its backing storage independently of both dependencies.
	r.lastInstances = cloneInstances(instances)
	r.catalogStale = false
	return r.refreshDocuments(ctx)
}

// RefreshDocuments rebuilds routing from the last successfully discovered catalog.
func (r *Runtime) RefreshDocuments(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.refreshDocuments(ctx)
}

// refreshDocuments and markStale are called only while mu is held.
func (r *Runtime) refreshDocuments(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		r.markStale()
		return err
	}
	if r.lastInstances == nil {
		return ErrNotReady
	}
	snapshot, err := r.fetcher.FetchMultiple(ctx, cloneInstances(r.lastInstances))
	if err != nil {
		r.markStale()
		return fmt.Errorf("fetch documents: %w", err)
	}
	if err := ctx.Err(); err != nil {
		r.markStale()
		return err
	}
	if snapshot == nil || !snapshot.Ready || snapshot.Generation <= 0 || snapshot.LastFetchedAt.IsZero() {
		r.markStale()
		if r.current.Load().ready {
			return ErrRefreshUnavailable
		}
		return ErrNotReady
	}
	generation := snapshot.LastFetchedAt.UTC().Format(time.RFC3339) + "/" + strconv.FormatInt(snapshot.Generation, 10)
	if current := r.current.Load(); current.ready && current.generation == generation {
		// A stale fetch snapshot belongs to its original endpoint metadata.
		if r.catalogStale || snapshot.IsStale {
			r.markStale()
		}
		return nil
	}
	// Never replace the index that readers of an older generation still use.
	nextIndex := index.NewMemoryIndex()
	if err := nextIndex.Replace(ctx, generation, snapshot.Documents); err != nil {
		r.markStale()
		return fmt.Errorf("build index: %w", err)
	}
	instances := cloneInstances(r.lastInstances)
	sort.Slice(instances, func(i, j int) bool { return instances[i].Name < instances[j].Name })
	next := &state{
		generation: generation,
		ready:      true,
		stale:      r.catalogStale || snapshot.IsStale,
		instances:  instances,
		router:     router.New(nextIndex, instances, r.minScore, r.ambiguityDelta),
	}
	if err := ctx.Err(); err != nil {
		r.markStale()
		return err
	}
	r.current.Store(next)
	return nil
}

func (r *Runtime) markStale() {
	next := *r.current.Load()
	next.stale = true
	r.current.Store(&next)
}

// Route uses exactly one published state for both routing and result metadata.
func (r *Runtime) Route(ctx context.Context, query string, topK int) (RouteResult, error) {
	current := r.current.Load()
	if !current.ready || current.router == nil {
		return RouteResult{}, ErrNotReady
	}
	candidates, err := current.router.Route(ctx, query, topK)
	if err != nil {
		return RouteResult{}, err
	}
	return RouteResult{
		Generation: current.generation,
		Stale:      current.stale,
		Candidates: append([]model.Candidate(nil), candidates...),
		Instances:  cloneInstances(current.instances),
	}, nil
}

// View returns name-sorted metadata without exposing the published backing slices.
func (r *Runtime) View() View {
	current := r.current.Load()
	return View{
		Generation: current.generation,
		Ready:      current.ready,
		Stale:      current.stale,
		Instances:  cloneInstances(current.instances),
	}
}

func cloneInstances(instances []model.Instance) []model.Instance {
	cloned := make([]model.Instance, len(instances))
	copy(cloned, instances)
	for i := range cloned {
		cloned[i].Aliases = append([]string(nil), cloned[i].Aliases...)
	}
	return cloned
}
