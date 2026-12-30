package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/model"
)

// Client interacts with Backstage Catalog API.
type Client struct {
	httpClient *http.Client
	baseURL    string
	token      string
	cfg        config.Config
	allowList  []string
}

// NewClient creates a new catalog client.
func NewClient(cfg config.Config, allowList []string) *Client {
	return &Client{
		httpClient: &http.Client{
			Timeout: cfg.Timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) == 0 || len(via) >= 10 || req.URL.User != nil {
					return http.ErrUseLastResponse
				}
				start := via[0].URL
				if req.URL.Scheme != start.Scheme || !strings.EqualFold(req.URL.Host, start.Host) {
					// Never send a catalog credential to a different origin.
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
		baseURL:   cfg.BackstageBaseURL,
		token:     cfg.CatalogToken,
		cfg:       cfg,
		allowList: allowList,
	}
}

// Discover fetches and filters instances from Backstage Catalog.
func (c *Client) Discover(ctx context.Context) ([]model.Instance, error) {
	components, err := c.fetchComponents(ctx)
	if err != nil {
		return nil, err
	}

	var instances []model.Instance
	seen := make(map[string]bool)
	for _, comp := range components {
		if comp.Kind != "Component" || getString(comp.Spec, "type") != "mcp-server" {
			continue
		}
		annotations := getAnnotations(comp.Metadata)
		if getString(annotations, AnnotationEnabled) != "true" {
			continue
		}
		env := getString(annotations, AnnotationEnvironment)
		if c.cfg.Environment != "" && env != c.cfg.Environment {
			continue
		}

		instance, err := c.parseComponent(comp, env)
		if err != nil {
			continue
		}
		if seen[instance.Name] {
			return nil, fmt.Errorf("duplicate catalog instance name")
		}
		seen[instance.Name] = true
		instances = append(instances, instance)
	}
	return instances, nil
}

// fetchComponents retries transient failures before decoding the catalog response.
func (c *Client) fetchComponents(ctx context.Context) ([]Component, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	urlStr := fmt.Sprintf("%s/api/catalog/entities", c.baseURL)

	var lastErr error
	for i := 0; i < 3; i++ {
		if i > 0 {
			backoff := time.Duration(100) * time.Millisecond * time.Duration(1<<(i-1))
			jitter := time.Duration(rand.Int63n(50)) * time.Millisecond
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff + jitter):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}

		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("fetch catalog: %w", err)
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && resp.StatusCode < 600) {
			resp.Body.Close()
			lastErr = fmt.Errorf("catalog API error: status %d", resp.StatusCode)
			continue
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("catalog API error: status %d", resp.StatusCode)
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024+1))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("read catalog response: %w", err)
		}

		if len(body) > 10*1024*1024 {
			return nil, fmt.Errorf("catalog exceeds response limit")
		}
		var items []Component
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("parse catalog: %w", err)
		}

		if items == nil {
			return nil, fmt.Errorf("catalog must be a JSON array")
		}
		return items, nil
	}

	return nil, lastErr
}
