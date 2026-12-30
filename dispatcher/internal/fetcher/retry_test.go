package fetcher

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/model"
)

type trackedBody struct {
	io.Reader
	closed bool
}

func (b *trackedBody) Close() error {
	b.closed = true
	return nil
}

func TestFetchLLMSRetriesTransientFailures(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int // Zero represents a network failure.
		wantErr  string
	}{
		{name: "network recovery", statuses: []int{0, http.StatusOK}},
		{name: "rate limit recovery", statuses: []int{http.StatusTooManyRequests, http.StatusOK}},
		{name: "server recovery", statuses: []int{http.StatusInternalServerError, http.StatusOK}},
		{name: "retry limit", statuses: []int{http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusServiceUnavailable}, wantErr: "status 503"},
		{name: "network retry limit", statuses: []int{0, 0, 0}, wantErr: "network error"},
		{name: "client error", statuses: []int{http.StatusBadRequest}, wantErr: "status 400"},
		{name: "not modified", statuses: []int{http.StatusNotModified}, wantErr: "not modified"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attempts := 0
			var bodies []*trackedBody
			f := newTestFetcher(config.DefaultConfig(), []string{"example.com"}, model.NewSnapshotStore(), roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if attempts >= len(tt.statuses) {
					t.Fatal("unexpected retry")
				}
				if req.Header.Get("If-None-Match") != "cached-tag" || req.Header.Get("If-Modified-Since") != "cached-date" {
					t.Fatal("conditional headers were lost")
				}
				status := tt.statuses[attempts]
				attempts++
				if status == 0 {
					return nil, errors.New("network unavailable")
				}
				body := &trackedBody{Reader: strings.NewReader("fresh content")}
				bodies = append(bodies, body)
				return &http.Response{
					StatusCode: status,
					Header:     http.Header{"Content-Type": {"text/plain; charset=utf-8"}},
					Body:       body,
				}, nil
			}))

			doc, err := f.FetchLLMS(context.Background(), model.Instance{Name: "test", LLMSURL: "http://example.com/llms.txt"}, "cached-tag", "cached-date")
			if tt.wantErr == "" {
				if err != nil || string(doc.Content) != "fresh content" {
					t.Fatalf("FetchLLMS() = %+v, %v; want fresh content", doc, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("FetchLLMS() error = %v, want %q", err, tt.wantErr)
			}
			if attempts != len(tt.statuses) {
				t.Errorf("attempts = %d, want %d", attempts, len(tt.statuses))
			}
			for i, body := range bodies {
				if !body.closed {
					t.Errorf("response body %d was not closed", i)
				}
			}
		})
	}
}

func TestFetchLLMSCancelsBeforeRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := 0
	f := newTestFetcher(config.DefaultConfig(), []string{"example.com"}, model.NewSnapshotStore(), roundTripFunc(func(req *http.Request) (*http.Response, error) {
		attempts++
		cancel()
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
	}))
	_, err := f.FetchLLMS(ctx, model.Instance{Name: "test", LLMSURL: "http://example.com/llms.txt"}, "", "")
	if !errors.Is(err, context.Canceled) || attempts != 1 {
		t.Fatalf("FetchLLMS() error = %v, attempts = %d; want cancellation after one attempt", err, attempts)
	}
}
