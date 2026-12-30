package fetcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"mime"
	"net/http"
	"time"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/model"
	"blume-mcp/dispatcher/internal/urlpolicy"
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
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return fmt.Errorf("redirect limit exceeded")
				}
				if err := validateRedirect(req, allowList); err != nil {
					return err
				}
				// Validators identify the requested resource, not another redirect target.
				req.Header.Del("If-None-Match")
				req.Header.Del("If-Modified-Since")
				return nil
			},
		},
		cfg:       cfg,
		allowList: allowList,
		snapshot:  snapshot,
	}
}

// validateRedirect performs full URL validation on redirect targets.
func validateRedirect(req *http.Request, allowList []string) error {
	if !urlpolicy.ValidEndpoint(req.URL.String(), "/llms.txt", allowList) {
		return fmt.Errorf("redirect url not allowed")
	}
	return nil
}

// FetchLLMS fetches llms.txt for a given instance using the provided URL.
func (f *Fetcher) FetchLLMS(ctx context.Context, inst model.Instance, prevETag string, prevLastModified string) (model.Document, error) {
	targetURL := inst.LLMSURL

	if !urlpolicy.ValidEndpoint(targetURL, "/llms.txt", f.allowList) {
		return model.Document{}, fmt.Errorf("url not allowed")
	}

	doc, err := f.doFetch(ctx, targetURL, inst.Name, prevETag, prevLastModified)
	if err == nil {
		doc.SourceURL = targetURL
	}
	return doc, err
}

// doFetch retries network errors, rate limits, and server errors up to twice.
func (f *Fetcher) doFetch(ctx context.Context, targetURL, instName, prevETag, prevLastModified string) (model.Document, error) {
	var lastErr error
	for i := 0; i < 3; i++ {
		if err := ctx.Err(); err != nil {
			return model.Document{}, err
		}
		if i > 0 {
			select {
			case <-ctx.Done():
				return model.Document{}, ctx.Err()
			case <-time.After(retryDelay(i - 1)):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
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
			if ctx.Err() != nil {
				return model.Document{}, ctx.Err()
			}
			lastErr = fmt.Errorf("fetch %s: network error", instName)
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && resp.StatusCode < 600) {
			resp.Body.Close()
			lastErr = fmt.Errorf("fetch %s: status %d", instName, resp.StatusCode)
			continue
		}

		redirected := resp.Request != nil && resp.Request.URL.String() != targetURL
		if resp.StatusCode == http.StatusNotModified && (redirected || (prevETag == "" && prevLastModified == "") || (resp.Request != nil && resp.Request.Header.Get("If-None-Match") == "" && resp.Request.Header.Get("If-Modified-Since") == "")) {
			resp.Body.Close()
			return model.Document{}, fmt.Errorf("unsolicited not modified response")
		}
		doc, err := f.readDocument(resp, instName)
		if redirected {
			// Do not cache validators obtained from a different URL for the entry.
			doc.ETag, doc.LastModified = "", ""
		}
		return doc, err
	}

	return model.Document{}, lastErr
}

// readDocument owns the response body and validates it before returning content.
func (f *Fetcher) readDocument(resp *http.Response, instName string) (model.Document, error) {
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return model.Document{InstanceName: instName}, ErrNotModified
	}
	if resp.StatusCode != http.StatusOK {
		return model.Document{}, fmt.Errorf("fetch %s: status %d", instName, resp.StatusCode)
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return model.Document{}, fmt.Errorf("invalid content type: %w", err)
	}
	if mediaType != "text/plain" && mediaType != "text/markdown" {
		return model.Document{}, fmt.Errorf("invalid content type: %s", mediaType)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(f.cfg.MaxContentSize)+1))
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

// ErrNotModified signals that the caller should reuse the cached document.
var ErrNotModified = errors.New("not modified")

func retryDelay(attempt int) time.Duration {
	backoff := 100 * time.Millisecond * time.Duration(1<<uint(attempt))
	jitter := time.Duration(rand.Int63n(50)) * time.Millisecond
	return backoff + jitter
}
