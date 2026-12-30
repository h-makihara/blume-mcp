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

func TestRedirectValidatorScope(t *testing.T) {
	store := model.NewSnapshotStore()
	phase := 0
	f := newTestFetcher(config.DefaultConfig(), []string{"example.com"}, store, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		response := func(code int, body string, header http.Header) *http.Response {
			return &http.Response{Request: req, StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: header}
		}
		if req.URL.Host == "entry.example.com" && phase < 2 {
			if req.Header.Get("If-None-Match") != "" {
				t.Error("redirect response validator reused on entry")
			}
			host := "a"
			if phase == 1 {
				host = "b"
			}
			return response(http.StatusFound, "", http.Header{"Location": {"http://" + host + ".example.com/llms.txt"}}), nil
		}
		if req.URL.Host != "entry.example.com" {
			if req.Header.Get("If-None-Match") != "" || req.Header.Get("If-Modified-Since") != "" {
				return response(304, "", nil), nil
			}
			return response(200, req.URL.Host, http.Header{"Content-Type": {"text/plain"}, "Etag": {"same-version"}, "Last-Modified": {"old-date"}}), nil
		}
		if phase == 3 {
			if req.Header.Get("If-None-Match") != "direct" {
				t.Error("direct validator missing")
			}
			return response(304, "", nil), nil
		}
		if req.Header.Get("If-None-Match") != "" {
			t.Error("foreign validator applied to direct resource")
		}
		return response(200, "direct", http.Header{"Content-Type": {"text/plain"}, "Etag": {"direct"}}), nil
	}))
	instances := []model.Instance{{Name: "same", LLMSURL: "http://entry.example.com/llms.txt"}}
	for i, want := range []string{"a.example.com", "b.example.com", "direct", "direct"} {
		phase = i
		snapshot, err := f.FetchMultiple(context.Background(), instances)
		if err != nil || snapshot.IsStale || len(snapshot.Documents) != 1 || string(snapshot.Documents[0].Content) != want {
			t.Fatalf("phase %d: want %s, got %+v, %v", i, want, snapshot, err)
		}
	}
}
