package server

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"blume-mcp/dispatcher/internal/model"
)

type runtimeCatalogFunc func(...context.Context) ([]model.Instance, error)

func (f runtimeCatalogFunc) Discover(ctx context.Context) ([]model.Instance, error) {
	return f(ctx)
}

type runtimeFetcherFunc func(context.Context, []model.Instance) (*model.Snapshot, error)

func (f runtimeFetcherFunc) FetchMultiple(ctx context.Context, instances []model.Instance) (*model.Snapshot, error) {
	return f(ctx, instances)
}

func runtimeSnapshot(generation int64, instances []model.Instance) *model.Snapshot {
	docs := make([]model.Document, len(instances))
	for i, instance := range instances {
		docs[i] = model.Document{InstanceName: instance.Name, Content: []byte("# Guides\nquasar quasar quasar astronomy")}
	}
	return &model.Snapshot{
		Generation: generation, Ready: true, Documents: docs,
		LastFetchedAt: time.Date(2026, 9, 4, 21, 0, 0, 0, time.FixedZone("JST", 9*60*60)),
	}
}

func runtimeInstance(name string) model.Instance {
	return model.Instance{
		Name: name, Title: name + " service", Description: "A service", Enabled: true,
		Owner: "platform", Kind: "Component", Environment: "int", Priority: 1,
		Aliases: []string{"cosmos"}, LLMSURL: "http://" + name + ".svc/llms.txt",
		MCPURL: "http://" + name + ".svc/mcp", PublicMCPURL: "https://" + name + ".example.com/mcp",
	}
}

func TestRuntimeInitialState(t *testing.T) {
	r := NewRuntime(nil, nil, 0.2, 0.05)
	v := r.View()
	if v.Ready || v.Stale || v.Generation != "" || len(v.Instances) != 0 {
		t.Fatalf("initial view = %+v", v)
	}
	if _, err := r.Route(context.Background(), "quasar", 1); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Route error = %v, want ErrNotReady", err)
	}
	if err := r.RefreshDocuments(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("RefreshDocuments before discovery = %v, want ErrNotReady", err)
	}
}

func TestRuntimePublishesIndexedCatalogAndClonesOwnership(t *testing.T) {
	instances := []model.Instance{runtimeInstance("zeta"), runtimeInstance("alpha")}
	snapshot := runtimeSnapshot(42, instances)
	r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
		return instances, nil
	}), runtimeFetcherFunc(func(_ context.Context, got []model.Instance) (*model.Snapshot, error) {
		if !reflect.DeepEqual(got, instances) {
			t.Fatalf("fetch instances = %+v, want %+v", got, instances)
		}
		return snapshot, nil
	}), 0.2, 0.05)
	if err := r.RefreshCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	v := r.View()
	if !v.Ready || v.Stale || v.Generation != "2026-09-04T12:00:00Z/42" {
		t.Fatalf("published view = %+v", v)
	}
	if len(v.Instances) != 2 || v.Instances[0].Name != "alpha" || v.Instances[1].Name != "zeta" {
		t.Fatalf("instances are not name sorted: %+v", v.Instances)
	}
	if instances[0].Name != "zeta" {
		t.Fatal("publication sorted the catalog's slice in place")
	}
	// Neither source buffers nor outward-facing slices may alter the published generation.
	instances[0].Name = "changed"
	instances[1].Aliases[0] = "changed"
	snapshot.Documents[0].Content[0] = 'x'
	v.Instances[0].Name = "changed"
	v.Instances[0].Aliases[0] = "changed"
	v = r.View()
	if v.Instances[0].Name != "alpha" || v.Instances[0].Aliases[0] != "cosmos" || v.Instances[1].Name != "zeta" {
		t.Fatalf("published instances were mutated: %+v", v.Instances)
	}
	result, err := r.Route(context.Background(), "quasar", 2)
	if err != nil {
		t.Fatal(err)
	}
	if result.Generation != v.Generation || result.Stale || len(result.Candidates) != 2 {
		t.Fatalf("indexed route = %+v", result)
	}
	if result.Candidates[0].Name != "alpha" || result.Candidates[0].MCPURL != "https://alpha.example.com/mcp" || !strings.Contains(result.Candidates[0].Reason, "llms sections") {
		t.Fatalf("candidate = %+v", result.Candidates[0])
	}
	result.Candidates[0].Name = "changed"
	again, err := r.Route(context.Background(), "quasar", 2)
	if err != nil || again.Candidates[0].Name != "alpha" {
		t.Fatalf("route output mutated runtime: %+v, %v", again, err)
	}
}

func TestRuntimeRefreshFailuresPreserveGeneration(t *testing.T) {
	for _, ready := range []bool{false, true} {
		for _, stage := range []string{"catalog", "documents"} {
			t.Run(fmt.Sprintf("ready=%v/%s", ready, stage), func(t *testing.T) {
				failure := errors.New("refresh failed")
				fail := !ready
				instances := []model.Instance{runtimeInstance("alpha")}
				r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
					if fail && stage == "catalog" {
						return nil, failure
					}
					return instances, nil
				}), runtimeFetcherFunc(func(_ context.Context, got []model.Instance) (*model.Snapshot, error) {
					if fail && stage == "documents" {
						return nil, failure
					}
					return runtimeSnapshot(1, got), nil
				}), 0.2, 0.05)
				if ready {
					if err := r.RefreshCatalog(context.Background()); err != nil {
						t.Fatal(err)
					}
				}
				before := r.View()
				fail = true
				refresh := r.RefreshCatalog
				if ready && stage == "documents" {
					refresh = r.RefreshDocuments
				}
				if err := refresh(context.Background()); !errors.Is(err, failure) {
					t.Fatalf("refresh error = %v", err)
				}
				after := r.View()
				if after.Ready != ready || after.Generation != before.Generation || !reflect.DeepEqual(after.Instances, before.Instances) {
					t.Fatalf("refresh replaced generation: before=%+v after=%+v", before, after)
				}
				if ready {
					result, err := r.Route(context.Background(), "quasar", 1)
					if err != nil || !after.Stale || !result.Stale || result.Generation != before.Generation || len(result.Candidates) != 1 {
						t.Fatalf("stale routing = %+v, %v; view=%+v", result, err, after)
					}
				}
			})
		}
	}
}

func TestRuntimeDocumentRefreshRetriesLatestDiscoveredCatalog(t *testing.T) {
	instances := []model.Instance{runtimeInstance("alpha")}
	discoveries, fetches := 0, 0
	fail := false
	r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
		discoveries++
		return instances, nil
	}), runtimeFetcherFunc(func(_ context.Context, got []model.Instance) (*model.Snapshot, error) {
		fetches++
		if fail {
			// A dependency must not be able to corrupt the serialized retry set.
			got[0].Name = "corrupted"
			got[0].Aliases[0] = "corrupted"
			return nil, errors.New("documents unavailable")
		}
		return runtimeSnapshot(int64(fetches), got), nil
	}), 0.2, 0.05)
	if err := r.RefreshCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := r.View()
	instances = []model.Instance{runtimeInstance("beta")}
	fail = true
	if err := r.RefreshCatalog(context.Background()); err == nil {
		t.Fatal("failed fetch returned nil")
	}
	if got := r.View(); got.Generation != before.Generation || got.Instances[0].Name != "alpha" || !got.Stale {
		t.Fatalf("incomplete catalog was published: %+v", got)
	}
	instances[0].Name = "source changed"
	instances[0].Aliases[0] = "source changed"
	fail = false
	if err := r.RefreshDocuments(context.Background()); err != nil {
		t.Fatal(err)
	}
	v := r.View()
	if discoveries != 2 || fetches != 3 || v.Generation != "2026-09-04T12:00:00Z/3" || v.Stale || v.Instances[0].Name != "beta" || v.Instances[0].Aliases[0] != "cosmos" {
		t.Fatalf("document retry: discoveries=%d fetches=%d view=%+v", discoveries, fetches, v)
	}
	result, err := r.Route(context.Background(), "quasar", 1)
	if err != nil || len(result.Candidates) != 1 || result.Candidates[0].Name != "beta" {
		t.Fatalf("retried catalog routing = %+v, %v", result, err)
	}
}

func TestRuntimeNonPublishableSnapshots(t *testing.T) {
	for _, ready := range []bool{false, true} {
		for _, invalid := range []string{"nil", "not ready", "zero generation", "negative generation", "zero timestamp"} {
			t.Run(fmt.Sprintf("ready=%v/%s", ready, invalid), func(t *testing.T) {
				instances := []model.Instance{runtimeInstance("alpha")}
				snapshot := runtimeSnapshot(1, instances)
				r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
					return instances, nil
				}), runtimeFetcherFunc(func(context.Context, []model.Instance) (*model.Snapshot, error) {
					return snapshot, nil
				}), 0.2, 0.05)
				if ready {
					if err := r.RefreshCatalog(context.Background()); err != nil {
						t.Fatal(err)
					}
				}
				before := r.View()
				snapshot = runtimeSnapshot(2, instances)
				switch invalid {
				case "nil":
					snapshot = nil
				case "not ready":
					snapshot.Ready = false
				case "zero generation":
					snapshot.Generation = 0
				case "negative generation":
					snapshot.Generation = -1
				case "zero timestamp":
					snapshot.LastFetchedAt = time.Time{}
				}
				wantErr := ErrNotReady
				if ready {
					wantErr = ErrRefreshUnavailable
				}
				if err := r.RefreshCatalog(context.Background()); !errors.Is(err, wantErr) {
					t.Fatalf("refresh = %v, want %v", err, wantErr)
				}
				after := r.View()
				if after.Ready != ready || !after.Stale || after.Generation != before.Generation || !reflect.DeepEqual(after.Instances, before.Instances) {
					t.Fatalf("invalid snapshot replaced runtime: %+v", after)
				}
			})
		}
	}
}

func TestRuntimePublishesStaleAndEmptySnapshots(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(fmt.Sprintf("empty=%v", empty), func(t *testing.T) {
			instances := []model.Instance{runtimeInstance("alpha")}
			if empty {
				instances = nil
			}
			r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
				return instances, nil
			}), runtimeFetcherFunc(func(_ context.Context, got []model.Instance) (*model.Snapshot, error) {
				snapshot := runtimeSnapshot(1, got)
				snapshot.IsStale = true
				return snapshot, nil
			}), 0.2, 0.05)
			if err := r.RefreshCatalog(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := r.RefreshDocuments(context.Background()); err != nil {
				t.Fatalf("empty discovered catalog must support document refresh: %v", err)
			}
			v := r.View()
			result, err := r.Route(context.Background(), "quasar", 1)
			if !v.Ready || !v.Stale || v.Generation != "2026-09-04T12:00:00Z/1" || err != nil || !result.Stale || len(result.Candidates) != len(instances) {
				t.Fatalf("stale publication: view=%+v result=%+v err=%v", v, result, err)
			}
		})
	}
}

func TestRuntimeCanceledContext(t *testing.T) {
	for _, stage := range []string{"before catalog", "during catalog", "during fetch", "documents", "route"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cancelCatalog, cancelFetch := false, false
			r := NewRuntime(runtimeCatalogFunc(func(contexts ...context.Context) ([]model.Instance, error) {
				if len(contexts) != 1 {
					t.Fatal("catalog must receive refresh context")
				}
				if cancelCatalog {
					cancel()
				}
				return []model.Instance{runtimeInstance("alpha")}, nil
			}), runtimeFetcherFunc(func(_ context.Context, instances []model.Instance) (*model.Snapshot, error) {
				if cancelFetch {
					cancel()
				}
				return runtimeSnapshot(2, instances), nil
			}), 0.2, 0.05)
			if err := r.RefreshCatalog(context.Background()); err != nil {
				t.Fatal(err)
			}
			before := r.View()
			var err error
			switch stage {
			case "during catalog":
				cancelCatalog = true
				err = r.RefreshCatalog(ctx)
			case "during fetch":
				cancelFetch = true
				err = r.RefreshDocuments(ctx)
			case "before catalog":
				cancel()
				err = r.RefreshCatalog(ctx)
			case "documents":
				cancel()
				err = r.RefreshDocuments(ctx)
			case "route":
				cancel()
				_, err = r.Route(ctx, "quasar", 1)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled operation = %v", err)
			}
			after := r.View()
			if after.Generation != before.Generation || !after.Ready || !reflect.DeepEqual(after.Instances, before.Instances) {
				t.Fatalf("cancellation replaced generation: %+v", after)
			}
		})
	}
}

func TestRuntimeKeepsPublishedStateDuringBuild(t *testing.T) {
	instances := []model.Instance{runtimeInstance("alpha")}
	entered, release := make(chan struct{}), make(chan struct{})
	block := false
	r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
		return instances, nil
	}), runtimeFetcherFunc(func(_ context.Context, got []model.Instance) (*model.Snapshot, error) {
		if block {
			close(entered)
			<-release
			return runtimeSnapshot(2, got), nil
		}
		return runtimeSnapshot(1, got), nil
	}), 0.2, 0.05)
	if err := r.RefreshCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	old := r.current.Load()
	instances = []model.Instance{runtimeInstance("beta")}
	block = true
	finished := make(chan error, 1)
	go func() { finished <- r.RefreshCatalog(context.Background()) }()
	<-entered
	v := r.View()
	result, err := r.Route(context.Background(), "quasar", 1)
	// Unblock before asserting so a test failure cannot strand the refresh goroutine.
	close(release)
	refreshErr := <-finished
	if err != nil || refreshErr != nil || v.Generation != "2026-09-04T12:00:00Z/1" || v.Instances[0].Name != "alpha" || result.Generation != v.Generation || result.Candidates[0].Name != "alpha" {
		t.Fatalf("read during build: view=%+v result=%+v err=%v refresh=%v", v, result, err, refreshErr)
	}
	if got := r.View(); got.Generation != "2026-09-04T12:00:00Z/2" || got.Instances[0].Name != "beta" {
		t.Fatalf("completed build did not publish: %+v", got)
	}
	oldResult, err := old.router.Route(context.Background(), "quasar", 1)
	if err != nil || len(oldResult) != 1 || oldResult[0].Name != "alpha" {
		t.Fatalf("refresh mutated old router/index: %+v, %v", oldResult, err)
	}
}

type runtimeRouteFunc func(context.Context, string, int) ([]model.Candidate, error)

func (f runtimeRouteFunc) Route(ctx context.Context, query string, topK int) ([]model.Candidate, error) {
	return f(ctx, query, topK)
}

func TestRuntimeRouteRetainsOneStateAndCopiesCandidates(t *testing.T) {
	failure := errors.New("catalog unavailable")
	r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
		return nil, failure
	}), nil, 0.2, 0.05)
	entered, release := make(chan struct{}), make(chan struct{})
	candidates := []model.Candidate{{Name: "alpha", Score: 1, Reason: "name", MCPURL: "https://alpha.example.com/mcp"}}
	r.current.Store(&state{
		generation: "2026-09-04T12:00:00Z/1", ready: true,
		router: runtimeRouteFunc(func(context.Context, string, int) ([]model.Candidate, error) {
			close(entered)
			<-release
			return candidates, nil
		}),
	})
	type outcome struct {
		result RouteResult
		err    error
	}
	finished := make(chan outcome, 1)
	go func() {
		result, err := r.Route(context.Background(), "alpha", 1)
		finished <- outcome{result, err}
	}()
	<-entered
	err := r.RefreshCatalog(context.Background())
	close(release)
	got := <-finished
	if !errors.Is(err, failure) || !r.View().Stale || got.err != nil || got.result.Stale || got.result.Generation != "2026-09-04T12:00:00Z/1" || len(got.result.Candidates) != 1 {
		t.Fatalf("in-flight route mixed states: %+v, %v", got, err)
	}
	got.result.Candidates[0].Name = "caller mutation"
	if candidates[0].Name != "alpha" {
		t.Fatal("Route exposed the service's candidate backing slice")
	}
}

func TestRuntimeConcurrentRefreshAndReads(t *testing.T) {
	// The fake counters deliberately rely on Runtime serializing both dependency paths.
	discoveries, fetches := 0, 0
	r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
		discoveries++
		if discoveries%7 == 0 {
			return nil, errors.New("catalog unavailable")
		}
		return []model.Instance{runtimeInstance(fmt.Sprintf("instance-%d", discoveries))}, nil
	}), runtimeFetcherFunc(func(_ context.Context, instances []model.Instance) (*model.Snapshot, error) {
		fetches++
		if fetches%5 == 0 {
			return nil, errors.New("fetch unavailable")
		}
		var generation int64
		if _, err := fmt.Sscanf(instances[0].Name, "instance-%d", &generation); err != nil {
			return nil, err
		}
		return runtimeSnapshot(generation, instances), nil
	}), 0.2, 0.05)
	if err := r.RefreshCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for worker := 0; worker < 6; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				switch worker {
				case 0, 1:
					_ = r.RefreshCatalog(context.Background())
				case 2:
					_ = r.RefreshDocuments(context.Background())
				default:
					v := r.View()
					if !v.Ready || v.Generation == "" || len(v.Instances) != 1 {
						t.Errorf("incomplete ready view: %+v", v)
						return
					}
					v.Instances[0].Aliases[0] = "caller mutation"
					result, err := r.Route(context.Background(), "quasar", 1)
					if err != nil || len(result.Candidates) != 1 {
						t.Errorf("concurrent route = %+v, %v", result, err)
						return
					}
					generation := strings.TrimPrefix(result.Generation, "2026-09-04T12:00:00Z/")
					if result.Candidates[0].Name != "instance-"+generation {
						t.Errorf("mixed generations: %+v", result)
					}
					result.Candidates[0].Name = "caller mutation"
				}
			}
		}(worker)
	}
	wg.Wait()
}

func TestCatalogOutageSurvivesDocumentRefresh(t *testing.T) {
	fail := false
	generation := int64(0)
	instances := []model.Instance{runtimeInstance("alpha")}
	r := NewRuntime(runtimeCatalogFunc(func(...context.Context) ([]model.Instance, error) {
		if fail {
			return nil, errors.New("catalog unavailable")
		}
		return instances, nil
	}), runtimeFetcherFunc(func(_ context.Context, got []model.Instance) (*model.Snapshot, error) {
		generation++
		return runtimeSnapshot(generation, got), nil
	}), 0.2, 0.05)
	ctx := context.Background()
	if err := r.RefreshCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := r.RefreshCatalog(ctx); err == nil {
		t.Fatal("expected catalog error")
	}
	if err := r.RefreshDocuments(ctx); err != nil {
		t.Fatal(err)
	}
	if !r.View().Stale {
		t.Fatal("document refresh hid catalog failure")
	}
	fail = false
	if err := r.RefreshCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if r.View().Stale {
		t.Fatal("recovered catalog still stale")
	}
}
