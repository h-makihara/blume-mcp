package fetcher

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/model"
)

func TestFetchMultipleInitialFailureStaysUnready(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotModified} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			store := model.NewSnapshotStore()
			f := newTestFetcher(config.DefaultConfig(), []string{"example.com"}, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
			}))
			snapshot, err := f.FetchMultiple(context.Background(), []model.Instance{{Name: "test", LLMSURL: "http://example.com/llms.txt"}})
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Ready || !snapshot.IsStale || snapshot.Generation != 0 || len(snapshot.Documents) != 0 || snapshot.LastFetchedAt.IsZero() {
				t.Fatalf("initial failure published an unexpected snapshot: %+v", snapshot)
			}
			if !reflect.DeepEqual(snapshot, store.Get()) {
				t.Fatal("returned snapshot differs from the stored snapshot")
			}
		})
	}
}

func TestFetchMultipleEmptyCatalogClearsPreviousDocuments(t *testing.T) {
	store := model.NewSnapshotStore()
	store.Set(&model.Snapshot{
		Generation: 4,
		Ready:      true,
		IsStale:    true,
		Documents:  []model.Document{{InstanceName: "removed", Content: []byte("old")}},
	})
	f := newTestFetcher(config.DefaultConfig(), nil, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatal("empty catalog must not issue requests")
		return nil, nil
	}))
	snapshot, err := f.FetchMultiple(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Ready || snapshot.IsStale || snapshot.Generation != 5 || snapshot.PreviousGeneration != 4 || snapshot.LastFetchedAt.IsZero() {
		t.Fatalf("empty catalog did not publish a ready generation: %+v", snapshot)
	}
	if snapshot.Documents == nil || len(snapshot.Documents) != 0 {
		t.Fatalf("documents = %+v, want non-nil empty slice", snapshot.Documents)
	}
	if !reflect.DeepEqual(snapshot, store.Get()) {
		t.Fatal("returned snapshot differs from the stored snapshot")
	}
}
