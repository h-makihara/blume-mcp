package fetcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/model"
)

// Fetcher handles fetching llms.txt files.
type Fetcher struct {
	httpClient *http.Client
	cfg        config.Config
	allowList  []string
	snapshot   *model.SnapshotStore
}

// NewFetcher creates a new fetcher.
func NewFetcher(cfg config.Config, allowList []string, snapshot *model.SnapshotStore) *Fetcher {
	return &Fetcher{
		httpClient: &http.Client{
			Timeout: cfg.Timeout,
			CheckRedirect: func(req *http.Request, _ []*http.Request) error {
				if !URLAllowlist(allowList, req.URL.String()) {
					return fmt.Errorf("redirect not allowed")
				}
				return nil
			},
		},
		cfg:       cfg,
		allowList: allowList,
		snapshot:  snapshot,
	}
}

// FetchLLMS fetches llms.txt for a given instance using the provided URL.
// If prevETag and prevLastModified are provided, they are used for conditional request.
func (f *Fetcher) FetchLLMS(ctx context.Context, inst model.Instance, prevETag string, prevLastModified string) (model.Document, error) {
	targetURL := inst.LLMSURL

	// SSRF check: strict domain validation
	parsedURL, err := url.Parse(targetURL)
	if err != nil {
		return model.Document{}, fmt.Errorf("parse url: %w", err)
	}

	if parsedURL.Scheme != "http" || parsedURL.User != nil || parsedURL.Port() != "" || !URLAllowlist(f.allowList, targetURL) {
		return model.Document{}, fmt.Errorf("url not allowed")
	}

	return f.doFetch(ctx, targetURL, inst.Name, prevETag, prevLastModified)
}

// doFetch performs the HTTP fetch with retry logic and content validation.
func (f *Fetcher) doFetch(ctx context.Context, targetURL, instName, prevETag, prevLastModified string) (model.Document, error) {
	var lastErr error
	for i := 0; i < 3; i++ { // 1 initial + 2 retries
		req, err := http.NewRequestWithContext(ctx, "GET", targetURL, nil)
		if err != nil {
			return model.Document{}, fmt.Errorf("create request: %w", err)
		}

		if prevETag != "" {
			req.Header.Set("If-None-Match", prevETag)
		}
		if prevLastModified != "" {
			req.Header.Set("If-Modified-Since", prevLastModified)
		}

		resp, err := f.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("fetch %s: network error", instName)
			if i < 2 {
				select {
				case <-ctx.Done():
					return model.Document{}, ctx.Err()
				case <-time.After(backoff(i) + jitter()):
					continue
				}
			}
			return model.Document{}, lastErr
		}

		// Retry 429 and 5xx with backoff
		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && resp.StatusCode < 600) {
			resp.Body.Close()
			lastErr = fmt.Errorf("fetch %s: status %d", instName, resp.StatusCode)
			if i < 2 {
				select {
				case <-ctx.Done():
					return model.Document{}, ctx.Err()
				case <-time.After(backoff(i) + jitter()):
					continue
				}
			}
			return model.Document{}, lastErr
		}

		if resp.StatusCode == http.StatusNotModified {
			resp.Body.Close()
			return model.Document{InstanceName: instName}, ErrNotModified
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return model.Document{}, fmt.Errorf("fetch %s: status %d", instName, resp.StatusCode)
		}

		contentType := resp.Header.Get("Content-Type")
		mediaType, _, err := parseMediaType(contentType)
		if err != nil {
			resp.Body.Close()
			return model.Document{}, fmt.Errorf("invalid content type: %w", err)
		}

		if mediaType != "text/plain" && mediaType != "text/markdown" {
			resp.Body.Close()
			return model.Document{}, fmt.Errorf("invalid content type: %s", mediaType)
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, int64(f.cfg.MaxContentSize)+1))
		resp.Body.Close()
		if err != nil {
			return model.Document{}, fmt.Errorf("read body: %w", err)
		}

		if len(body) > f.cfg.MaxContentSize {
			return model.Document{}, fmt.Errorf("content exceeds %d bytes", f.cfg.MaxContentSize)
		}

		return model.Document{
			InstanceName: instName,
			Content:      body,
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
		}, nil
	}

	return model.Document{}, lastErr
}

var ErrNotModified = errors.New("not modified")

// FetchMultiple fetches llms.txt for multiple instances.
// Preserves previous documents for failed/304 instances.
// On first run full failure: returns empty snapshot with Ready=false.
// On subsequent runs full failure: preserves existing snapshot.
func (f *Fetcher) FetchMultiple(ctx context.Context, instances []model.Instance) (*model.Snapshot, error) {
	currentSnapshot := f.snapshot.Get()
	var newDocs []model.Document
	var hasFailed bool
	var hasNotModified bool
	failedCount := 0

	for _, inst := range instances {
		// Find previous document for this instance
		var prevDoc *model.Document
		var prevETag string
		var prevLastModified string
		for i, doc := range currentSnapshot.Documents {
			if doc.InstanceName == inst.Name {
				prevDoc = &currentSnapshot.Documents[i]
				prevETag = prevDoc.ETag
				prevLastModified = prevDoc.LastModified
				break
			}
		}

		doc, err := f.FetchLLMS(ctx, inst, prevETag, prevLastModified)
		if err != nil {
			// Check for 304
			if errors.Is(err, ErrNotModified) {
				if prevDoc != nil {
					doc = *prevDoc
					hasNotModified = true
				} else {
					failedCount++
					hasFailed = true
					continue
				}
			} else {
				// Other error
				hasFailed = true
				if prevDoc != nil {
					doc = *prevDoc
				} else {
					failedCount++
					continue
				}
			}
		}

		newDocs = append(newDocs, doc)
	}

	// If we have a complete set of docs, create new snapshot
	if len(newDocs) == len(instances) {
		newGen := currentSnapshot.Generation + 1
		if currentSnapshot.Generation == 0 {
			newGen = 1
		}

		newSnapshot := &model.Snapshot{
			Generation:         newGen,
			PreviousGeneration: currentSnapshot.Generation,
			Documents:          newDocs,
			LastFetchedAt:      time.Now(),
			IsStale:            hasFailed || hasNotModified,
			Ready:              true,
		}

		f.snapshot.Set(newSnapshot)
		return newSnapshot, nil
	}

	// Partial failure: publish whatever was collected, mark as stale
	if len(newDocs) > 0 {
		newGen := currentSnapshot.Generation + 1
		if currentSnapshot.Generation == 0 {
			newGen = 1
		}

		newSnapshot := &model.Snapshot{
			Generation:         newGen,
			PreviousGeneration: currentSnapshot.Generation,
			Documents:          newDocs,
			LastFetchedAt:      time.Now(),
			IsStale:            true,
			Ready:              true,
		}
		f.snapshot.Set(newSnapshot)
		return newSnapshot, nil
	}

	// Full failure on first run: only set Ready=false if no previous snapshot exists
	if currentSnapshot.Generation == 0 {
		return &model.Snapshot{Generation: 0, Documents: []model.Document{}, LastFetchedAt: time.Now(), Ready: false, IsStale: true}, nil
	}

	// Full failure on subsequent run: preserve existing snapshot
	// Return the existing snapshot marked as stale
	return &model.Snapshot{
		Generation: currentSnapshot.Generation,
		Documents:  currentSnapshot.Documents,
		IsStale:    true,
		Ready:      currentSnapshot.Ready,
	}, nil
}

// parseMediaType extracts the media type from a Content-Type header.
func parseMediaType(contentType string) (string, string, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", "", err
	}
	return mediaType, params["charset"], nil
}

// urlAllowedByList checks if the URL is allowed by the allowlist.
func urlAllowedByList(allowList []string, targetURL string) bool {
	parsedURL, err := url.Parse(targetURL)
	if err != nil {
		return false
	}

	host := parsedURL.Hostname()
	if len(allowList) == 0 {
		return false
	}

	for _, allowed := range allowList {
		allowed = strings.TrimSpace(strings.TrimSuffix(allowed, "."))
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}

	return false
}

// URLAllowlist checks if a target URL is allowed by the allowlist.
func URLAllowlist(allowList []string, targetURL string) bool {
	parsedURL, err := url.Parse(targetURL)
	if err != nil {
		return false
	}
	if parsedURL.Scheme != "http" || parsedURL.User != nil || parsedURL.Port() != "" || parsedURL.Hostname() == "" {
		return false
	}

	return urlAllowedByList(allowList, targetURL)
}

func backoff(i int) time.Duration {
	return time.Duration(100) * time.Millisecond * time.Duration(1<<uint(i))
}

func jitter() time.Duration {
	return time.Duration(rand.Int63n(50)) * time.Millisecond
}
