package fetcher

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/model"
)

func TestNoReuseAcrossChangedEndpoint(t *testing.T) {
	store := model.NewSnapshotStore()
	f := newTestFetcher(config.DefaultConfig(), []string{"example.com"}, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "a.example.com" {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}, "Etag": {"old"}}, Body: io.NopCloser(strings.NewReader("old"))}, nil
		}
		if req.Header.Get("If-None-Match") != "" {
			t.Error("previous endpoint validator forwarded")
		}
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(""))}, nil
	}))
	first, err := f.FetchMultiple(context.Background(), []model.Instance{{Name: "same", LLMSURL: "http://a.example.com/llms.txt"}})
	if err != nil || !first.Ready {
		t.Fatalf("first fetch: %v", err)
	}
	_, err = f.FetchMultiple(context.Background(), []model.Instance{{Name: "same", LLMSURL: "http://b.example.com/llms.txt"}})
	if err == nil {
		t.Fatal("total failure with changed source must not produce a relabelled generation")
	}
	if store.Get().Generation != first.Generation {
		t.Fatal("failed refresh changed generation")
	}
}

func TestCancellationDoesNotPublish(t *testing.T) {
	store := model.NewSnapshotStore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := 0
	f := newTestFetcher(config.DefaultConfig(), []string{"example.com"}, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		cancel()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}}, Body: io.NopCloser(strings.NewReader("partial"))}, nil
	}))
	_, err := f.FetchMultiple(ctx, []model.Instance{{Name: "a", LLMSURL: "http://a.example.com/llms.txt"}, {Name: "b", LLMSURL: "http://b.example.com/llms.txt"}})
	if err == nil || requests != 1 || store.Get().Generation != 0 {
		t.Fatalf("cancelled refresh: err=%v requests=%d generation=%d", err, requests, store.Get().Generation)
	}
}
