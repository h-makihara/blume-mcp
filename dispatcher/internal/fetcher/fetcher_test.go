package fetcher

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/model"
)

// roundTripFunc is a custom http.RoundTripper that delegates calls to a function.
type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newTestFetcher(cfg config.Config, allowList []string, store *model.SnapshotStore, rt http.RoundTripper) *Fetcher {
	client := &http.Client{
		Timeout:   cfg.Timeout,
		Transport: rt,
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			if !URLAllowlist(allowList, req.URL.String()) {
				return nil
			}
			return nil
		},
	}
	return &Fetcher{
		httpClient: client,
		cfg:        cfg,
		allowList:  allowList,
		snapshot:   store,
	}
}

func TestFetcherFetchSuccess(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MaxContentSize = 1024
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("Hello, world!")),
		}, nil
	}))

	inst := model.Instance{
		Name:    "test",
		LLMSURL: "http://example.com/llms.txt",
	}

	doc, err := f.FetchLLMS(context.Background(), inst, "", "")
	if err != nil {
		t.Fatalf("FetchLLMS() error = %v", err)
	}

	if string(doc.Content) != "Hello, world!" {
		t.Errorf("Content = %v, want Hello, world!", doc.Content)
	}
}

func TestFetcherFetch304PreservesOldDoc(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MaxContentSize = 1024
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("If-None-Match") == "\"old-etag\"" {
			return &http.Response{
				StatusCode: http.StatusNotModified,
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("new content")),
		}, nil
	}))

	inst := model.Instance{Name: "test", LLMSURL: "http://example.com/llms.txt"}

	// First fetch with empty ETag to ensure 200 OK
	doc, err := f.FetchLLMS(context.Background(), inst, "", "")
	if err != nil {
		t.Fatalf("FetchLLMS() error = %v", err)
	}
	if !strings.Contains(string(doc.Content), "new content") {
		t.Errorf("Content = %v, want new content", doc.Content)
	}

	// Second fetch with 304
	doc, err = f.FetchLLMS(context.Background(), inst, "\"old-etag\"", "")
	if err == nil {
		t.Fatal("expected error for 304, got nil")
	}
	if err != ErrNotModified {
		t.Fatalf("expected ErrNotModified, got %v", err)
	}
}

func TestFetcherFetchMultiplePartialFailure(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MaxContentSize = 1024
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/fail") {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	}))

	inst1 := model.Instance{Name: "ok", LLMSURL: "http://example.com/ok"}
	inst2 := model.Instance{Name: "fail", LLMSURL: "http://example.com/fail"}

	snap, err := f.FetchMultiple(context.Background(), []model.Instance{inst1, inst2})
	if err != nil {
		t.Fatalf("FetchMultiple() error = %v", err)
	}

	if snap.IsStale != true {
		t.Errorf("IsStale = %v, want true", snap.IsStale)
	}

	// On first run with no previous docs, only successfully fetched docs are returned
	if len(snap.Documents) != 1 {
		t.Errorf("Documents count = %v, want 1", len(snap.Documents))
	}

	// Check that the successful instance preserved the new content
	for _, doc := range snap.Documents {
		if doc.InstanceName == "ok" && string(doc.Content) != "ok" {
			t.Errorf("Document[ok].Content = %v, want ok", doc.Content)
		}
	}
}

func TestFetcherFetchMultipleCachedFailureIsStale(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MaxContentSize = 1024
	store := model.NewSnapshotStore()
	requests := 0
	f := newTestFetcher(cfg, []string{"example.com"}, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("cached")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	}))

	instances := []model.Instance{{Name: "cached", LLMSURL: "http://example.com/llms.txt"}}
	first, err := f.FetchMultiple(context.Background(), instances)
	if err != nil {
		t.Fatalf("first FetchMultiple() error = %v", err)
	}
	if first.IsStale {
		t.Fatal("first snapshot is stale after successful fetch")
	}

	second, err := f.FetchMultiple(context.Background(), instances)
	if err != nil {
		t.Fatalf("second FetchMultiple() error = %v", err)
	}
	stored := store.Get()
	for name, snapshot := range map[string]*model.Snapshot{"returned": second, "stored": stored} {
		if !snapshot.IsStale {
			t.Errorf("%s snapshot IsStale = false, want true", name)
		}
		if len(snapshot.Documents) != 1 || string(snapshot.Documents[0].Content) != "cached" {
			t.Errorf("%s snapshot Documents = %+v, want cached document", name, snapshot.Documents)
		}
	}
}

func TestFetcherFetchMultipleStoresPartialSnapshotForNextRefresh(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MaxContentSize = 1024
	store := model.NewSnapshotStore()
	aRequests := 0
	f := newTestFetcher(cfg, []string{"example.com"}, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/a" {
			aRequests++
			if aRequests == 1 {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("a-first")),
				}, nil
			}
			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		if aRequests == 1 {
			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("b-second")),
		}, nil
	}))

	instances := []model.Instance{
		{Name: "a", LLMSURL: "http://example.com/a"},
		{Name: "b", LLMSURL: "http://example.com/b"},
	}
	first, err := f.FetchMultiple(context.Background(), instances)
	if err != nil {
		t.Fatalf("first FetchMultiple() error = %v", err)
	}
	second, err := f.FetchMultiple(context.Background(), instances)
	if err != nil {
		t.Fatalf("second FetchMultiple() error = %v", err)
	}

	if second.Generation <= first.Generation {
		t.Errorf("second generation = %d, want greater than first generation %d", second.Generation, first.Generation)
	}
	stored := store.Get()
	for name, snapshot := range map[string]*model.Snapshot{"returned": second, "stored": stored} {
		if snapshot.Generation != second.Generation || snapshot.PreviousGeneration != first.Generation {
			t.Errorf("%s snapshot generations = (%d, %d), want (%d, %d)", name, snapshot.Generation, snapshot.PreviousGeneration, second.Generation, first.Generation)
		}
		if !snapshot.IsStale {
			t.Errorf("%s snapshot IsStale = false, want true", name)
		}
		documents := make(map[string]string, len(snapshot.Documents))
		for _, doc := range snapshot.Documents {
			documents[doc.InstanceName] = string(doc.Content)
		}
		if len(documents) != 2 || documents["a"] != "a-first" || documents["b"] != "b-second" {
			t.Errorf("%s snapshot documents = %v, want cached a and fresh b", name, documents)
		}
	}
}

func TestFetcherFetchMultiple304DoesNotFail(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MaxContentSize = 1024
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotModified,
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	}))

	inst := model.Instance{Name: "test", LLMSURL: "http://example.com/llms.txt"}
	prevDoc := model.Document{InstanceName: "test", Content: []byte("old"), ETag: "\"old-etag\""}

	// Simulate previous snapshot
	store.Set(&model.Snapshot{Generation: 1, Documents: []model.Document{prevDoc}})

	snap, err := f.FetchMultiple(context.Background(), []model.Instance{inst})
	if err != nil {
		t.Fatalf("FetchMultiple() error = %v", err)
	}

	if snap.Ready != true {
		t.Errorf("Ready = %v, want true", snap.Ready)
	}

	if snap.IsStale != true {
		t.Errorf("IsStale = %v, want true", snap.IsStale)
	}

	if len(snap.Documents) != 1 {
		t.Errorf("Documents count = %v, want 1", len(snap.Documents))
	}

	if !bytes.Equal(snap.Documents[0].Content, []byte("old")) {
		t.Errorf("Content = %v, want old", snap.Documents[0].Content)
	}
}

func TestFetcherFetchMaxContentSize(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MaxContentSize = 1024
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader(strings.Repeat("a", 2048))),
		}, nil
	}))

	inst := model.Instance{Name: "test", LLMSURL: "http://example.com/llms.txt"}

	_, err := f.FetchLLMS(context.Background(), inst, "", "")
	if err == nil {
		t.Fatal("expected error for oversized content, got nil")
	}

	if !strings.Contains(err.Error(), "content exceeds") {
		t.Errorf("error = %v, want 'content exceeds'", err)
	}
}

func TestFetcherFetchTimeout(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 10 * time.Millisecond
	cfg.MaxContentSize = 1024
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		select {
		case <-time.After(50 * time.Millisecond):
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("ok")),
			}, nil
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}))

	inst := model.Instance{Name: "test", LLMSURL: "http://example.com/llms.txt"}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()

	_, err := f.FetchLLMS(ctx, inst, "", "")
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
}

func TestURLAllowlistDotBoundary(t *testing.T) {
	allowList := []string{"example.com"}

	tests := []struct {
		url     string
		allowed bool
	}{
		{"http://svc.example.com/path", true},
		{"http://example.com/path", true},
		{"http://notexample.com/path", false},
		{"http://example.com.evil.com/path", false},
		{"https://example.com/path", false},
		{"http://example.com:8080/path", false},
	}

	for _, tt := range tests {
		got := URLAllowlist(allowList, tt.url)
		if got != tt.allowed {
			t.Errorf("URLAllowlist(%q) = %v, want %v", tt.url, got, tt.allowed)
		}
	}
}
