package fetcher

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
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
	f := NewFetcher(cfg, allowList, store)
	f.httpClient.Transport = rt
	return f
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
		if req.URL.Host == "fail.example.com" {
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

	inst1 := model.Instance{Name: "ok", LLMSURL: "http://ok.example.com/llms.txt"}
	inst2 := model.Instance{Name: "fail", LLMSURL: "http://fail.example.com/llms.txt"}

	snap, err := f.FetchMultiple(context.Background(), []model.Instance{inst1, inst2})
	if err != nil {
		t.Fatalf("FetchMultiple() error = %v", err)
	}

	if !snap.IsStale {
		t.Errorf("IsStale = %v, want true", snap.IsStale)
	}

	// With no previous docs, only successfully fetched docs are returned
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
		if !snapshot.Ready || snapshot.Generation != first.Generation || !snapshot.LastFetchedAt.Equal(first.LastFetchedAt) {
			t.Errorf("%s snapshot publication changed on full failure: first=%+v second=%+v", name, first, snapshot)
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
		if req.URL.Host == "a.example.com" {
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
		{Name: "a", LLMSURL: "http://a.example.com/llms.txt"},
		{Name: "b", LLMSURL: "http://b.example.com/llms.txt"},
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

func TestFetcherFetchMultiplePartialFailureWithPreviousDocs(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	cfg.MaxContentSize = 1024
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	prevDoc1 := model.Document{InstanceName: "ok", SourceURL: "http://ok.example.com/llms.txt", Content: []byte("prev-ok"), ETag: "\"prev-ok-etag\""}
	prevDoc2 := model.Document{InstanceName: "fail", SourceURL: "http://fail.example.com/llms.txt", Content: []byte("prev-fail"), ETag: "\"prev-fail-etag\""}
	store.Set(&model.Snapshot{Generation: 1, Documents: []model.Document{prevDoc1, prevDoc2}})

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "fail.example.com" {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("new-ok")),
		}, nil
	}))

	inst1 := model.Instance{Name: "ok", LLMSURL: "http://ok.example.com/llms.txt"}
	inst2 := model.Instance{Name: "fail", LLMSURL: "http://fail.example.com/llms.txt"}

	snap, err := f.FetchMultiple(context.Background(), []model.Instance{inst1, inst2})
	if err != nil {
		t.Fatalf("FetchMultiple() error = %v", err)
	}

	if !snap.IsStale {
		t.Errorf("IsStale = %v, want true", snap.IsStale)
	}

	// Both previous docs should be preserved for failed instance, new doc for successful
	if len(snap.Documents) != 2 {
		t.Errorf("Documents count = %v, want 2", len(snap.Documents))
	}

	// Verify store contents
	storedSnap := store.Get()
	if storedSnap.Generation != 2 {
		t.Errorf("Stored Generation = %v, want 2", storedSnap.Generation)
	}
	if len(storedSnap.Documents) != 2 {
		t.Errorf("Stored Documents count = %v, want 2", len(storedSnap.Documents))
	}
	if storedSnap.IsStale != true {
		t.Errorf("Stored IsStale = %v, want true", storedSnap.IsStale)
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
	prevDoc := model.Document{InstanceName: "test", SourceURL: "http://example.com/llms.txt", Content: []byte("old"), ETag: "\"old-etag\""}

	// Simulate previous snapshot
	store.Set(&model.Snapshot{Generation: 1, Documents: []model.Document{prevDoc}})

	snap, err := f.FetchMultiple(context.Background(), []model.Instance{inst})
	if err != nil {
		t.Fatalf("FetchMultiple() error = %v", err)
	}

	if snap.Ready != true {
		t.Errorf("Ready = %v, want true", snap.Ready)
	}

	if snap.IsStale != false {
		t.Errorf("IsStale = %v, want false", snap.IsStale)
	}

	if len(snap.Documents) != 1 {
		t.Errorf("Documents count = %v, want 1", len(snap.Documents))
	}

	if !bytes.Equal(snap.Documents[0].Content, []byte("old")) {
		t.Errorf("Content = %v, want old", snap.Documents[0].Content)
	}

	// Verify store was updated correctly
	storedSnap := store.Get()
	if storedSnap.Generation != 2 {
		t.Errorf("Stored Generation = %v, want 2", storedSnap.Generation)
	}
	if storedSnap.IsStale != false {
		t.Errorf("Stored IsStale = %v, want false", storedSnap.IsStale)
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

func TestFetcherRedirectRejection(t *testing.T) {
	f := NewFetcher(config.DefaultConfig(), []string{"allowed.com"}, model.NewSnapshotStore())
	req, err := http.NewRequest(http.MethodGet, "http://evil.com/llms.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = f.httpClient.CheckRedirect(req, nil)
	if err == nil {
		t.Fatal("expected error for redirect to disallowed host, got nil")
	}
	if !strings.Contains(err.Error(), "redirect url not allowed") {
		t.Errorf("error = %v, want 'redirect url not allowed'", err)
	}
}

func TestFetcherRedirectFullURLValidation(t *testing.T) {
	allowList := []string{"example.com"}

	tests := []struct {
		name       string
		redirectTo string
		reject     bool
	}{
		{
			name:       "https redirect",
			redirectTo: "https://example.com/llms.txt",
			reject:     true,
		},
		{
			name:       "userinfo redirect",
			redirectTo: "http://user:pass@example.com/llms.txt",
			reject:     true,
		},
		{
			name:       "port redirect",
			redirectTo: "http://example.com:8080/llms.txt",
			reject:     true,
		},
		{
			name:       "different host redirect",
			redirectTo: "http://other.com/llms.txt",
			reject:     true,
		},
		{
			name:       "allowed host redirect",
			redirectTo: "http://svc.example.com/llms.txt",
			reject:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.redirectTo)
			if err != nil {
				t.Fatalf("failed to parse URL: %v", err)
			}
			req := &http.Request{URL: u}
			err = validateRedirect(req, allowList)
			if !tt.reject && err != nil {
				t.Errorf("expected no rejection, got: %v", err)
			}
			if tt.reject && err == nil {
				t.Errorf("expected rejection, got nil")
			}
		})
	}
}

func TestFetchLLMSPathValidation(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	}))

	inst := model.Instance{Name: "test", LLMSURL: "http://example.com/wrong"}
	_, err := f.FetchLLMS(context.Background(), inst, "", "")
	if err == nil {
		t.Fatal("expected error for /wrong path, got nil")
	}
}

func TestRedirectPathValidation(t *testing.T) {
	allowList := []string{"example.com"}
	redirectURL := "http://example.com/wrong"
	u, _ := url.Parse(redirectURL)
	req := &http.Request{URL: u}
	err := validateRedirect(req, allowList)
	if err == nil {
		t.Fatal("expected error for /wrong redirect path, got nil")
	}
}

func TestFetchLLMSSvcExampleAcceptance(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Timeout = 5 * time.Second
	allowList := []string{"example.com"}
	store := model.NewSnapshotStore()

	f := newTestFetcher(cfg, allowList, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	}))

	inst := model.Instance{Name: "test", LLMSURL: "http://svc.example.com/llms.txt"}
	doc, err := f.FetchLLMS(context.Background(), inst, "", "")
	if err != nil {
		t.Fatalf("expected no error for svc.example.com, got %v", err)
	}
	if string(doc.Content) != "ok" {
		t.Errorf("Content = %v, want ok", doc.Content)
	}
}
