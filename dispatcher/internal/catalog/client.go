package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/model"
)

const (
	// Annotation keys
	AnnotationEnabled      = "blume-mcp.openai.example/enabled"
	AnnotationEnvironment  = "blume-mcp.openai.example/environment"
	AnnotationLLMSURL      = "blume-mcp.openai.example/llms-url"
	AnnotationMCPURL       = "blume-mcp.openai.example/mcp-url"
	AnnotationPublicMCPURL = "blume-mcp.openai.example/public-mcp-url"
)

// Client interacts with Backstage Catalog API.
type Client struct {
	httpClient *http.Client
	baseURL    string
	token      string
	cfg        config.Config
}

// Component represents a Backstage Catalog Component.
type Component struct {
	APIVersion string                 `json:"apiVersion"`
	Kind       string                 `json:"kind"`
	Metadata   map[string]interface{} `json:"metadata"`
	Spec       map[string]interface{} `json:"spec"`
}

// NewClient creates a new catalog client.
func NewClient(cfg config.Config) *Client {
	return &Client{
		httpClient: &http.Client{
			Timeout: cfg.Timeout,
		},
		baseURL: cfg.BackstageBaseURL,
		token:   cfg.CatalogToken,
		cfg:     cfg,
	}
}

// Discover fetches and filters instances from Backstage Catalog.
func (c *Client) Discover(contexts ...context.Context) ([]model.Instance, error) {
	ctx := context.Background()
	if len(contexts) > 0 && contexts[0] != nil {
		ctx = contexts[0]
	}
	urlStr := fmt.Sprintf("%s/api/catalog/entities", c.baseURL)

	// Retry logic: max 2 retries with exponential backoff + jitter
	var lastErr error
	for i := 0; i < 3; i++ {
		if i > 0 {
			backoff := time.Duration(100) * time.Millisecond * time.Duration(1<<(i-1)) // 100ms, 200ms
			jitter := time.Duration(rand.Int63n(50)) * time.Millisecond
			time.Sleep(backoff + jitter)
		}

		req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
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

		// Handle retryable status codes with backoff
		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && resp.StatusCode < 600) {
			resp.Body.Close()
			lastErr = fmt.Errorf("catalog API error: status %d", resp.StatusCode)
			if i < 2 {
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("catalog API error: status %d", resp.StatusCode)
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("read catalog response: %w", err)
		}

		// Backstage /entities returns an array directly
		var items []Component
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("parse catalog: %w", err)
		}

		var instances []model.Instance
		for _, comp := range items {
			if comp.Kind != "Component" {
				continue
			}
			if typ, _ := comp.Spec["type"].(string); typ != "mcp-server" {
				continue
			}

			enabled, env := c.parseAnnotations(comp)
			if !enabled {
				continue
			}

			if c.cfg.Environment != "" && env != c.cfg.Environment {
				continue
			}

			instance, err := c.parseComponent(comp, env)
			if err != nil {
				// Skip invalid components without panicking
				continue
			}

			instances = append(instances, instance)
		}

		return instances, nil
	}

	return nil, lastErr
}

// parseAnnotations extracts enabled and environment from component annotations.
func (c *Client) parseAnnotations(comp Component) (bool, string) {
	annMap := getAnnotations(comp.Metadata)
	if annMap == nil {
		return false, ""
	}

	// Check enabled annotation — must be strictly "true"
	enabledVal, ok := annMap[AnnotationEnabled]
	if !ok {
		return false, ""
	}
	enabledStr, ok := enabledVal.(string)
	if !ok || enabledStr != "true" {
		return false, ""
	}

	// Extract environment
	envVal, ok := annMap[AnnotationEnvironment]
	if !ok {
		return true, "" // Default to empty if missing
	}
	env, ok := envVal.(string)
	if !ok {
		return true, ""
	}
	return true, env
}

// getAnnotations safely extracts the annotations map from component metadata.
func getAnnotations(metadata map[string]interface{}) map[string]interface{} {
	if metadata == nil {
		return nil
	}
	annotations := metadata["annotations"]
	if annotations == nil {
		return nil
	}
	annMap, ok := annotations.(map[string]interface{})
	if !ok {
		return nil
	}
	return annMap
}

// parseComponent converts a Backstage Component to model.Instance.
func (c *Client) parseComponent(comp Component, env string) (model.Instance, error) {
	metadata := comp.Metadata
	spec := comp.Spec

	name, _ := metadata["name"].(string)
	title, _ := metadata["title"].(string)
	description, _ := metadata["description"].(string)
	owner, _ := spec["owner"].(string)

	// Safely extract URLs from annotations
	annMap := getAnnotations(metadata)
	var llmsURL, mcpURL, publicMCPURL string
	var priority int
	var aliases []string
	if annMap != nil {
		llmsURL, _ = annMap[AnnotationLLMSURL].(string)
		mcpURL, _ = annMap[AnnotationMCPURL].(string)
		publicMCPURL, _ = annMap[AnnotationPublicMCPURL].(string)
		if p, ok := annMap["blume-mcp.openai.example/priority"].(string); ok {
			var err error
			priority, err = strconv.Atoi(p)
			if err != nil {
				return model.Instance{}, fmt.Errorf("invalid priority")
			}
		}
		if a, ok := annMap["blume-mcp.openai.example/aliases"].(string); ok {
			for _, v := range strings.Split(a, ",") {
				if v = strings.TrimSpace(v); v != "" {
					aliases = append(aliases, v)
				}
			}
		}
	}

	if name == "" || llmsURL == "" || mcpURL == "" || publicMCPURL == "" {
		return model.Instance{}, fmt.Errorf("missing required fields: name, llms-url, mcp-url, public-mcp-url")
	}
	if !validURL(llmsURL, "/llms.txt", c.cfg.AllowedFetchHostSuffix, env) || !validURL(mcpURL, "/mcp", c.cfg.AllowedFetchHostSuffix, env) {
		return model.Instance{}, fmt.Errorf("invalid endpoint")
	}
	if !validPublicMCPURL(publicMCPURL) {
		return model.Instance{}, fmt.Errorf("invalid public MCP endpoint")
	}

	return model.Instance{
		Name:         name,
		Title:        title,
		Description:  description,
		Owner:        owner,
		Kind:         comp.Kind,
		LLMSURL:      llmsURL,
		MCPURL:       mcpURL,
		PublicMCPURL: publicMCPURL,
		Enabled:      true,
		Environment:  env,
		Priority:     priority,
		Aliases:      aliases,
	}, nil
}

func validPublicMCPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil &&
		u.Hostname() != "" && u.Fragment == "" && u.RawQuery == "" && !u.ForceQuery &&
		u.Path == "/mcp"
}

func getString(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

// validURL validates that a URL is safe to fetch from.
// It checks scheme (http only), port (none), path, and allows either:
// 1. Explicit allowlist suffix (e.g., "cluster.local")
// 2. Standard Kubernetes cluster domain with namespace validation
func validURL(raw, path string, allowedSuffix string, environment string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Port() != "" || u.Path != path || u.Hostname() == "" {
		return false
	}

	h := u.Hostname()

	// Check explicit allowlist (domain suffix)
	if allowedSuffix != "" {
		if h == allowedSuffix || strings.HasSuffix(h, "."+allowedSuffix) {
			return true
		}
	}

	// Check environment-specific Kubernetes cluster domain
	// Standard K8s DNS: <name>.<namespace>.svc.cluster.local
	// For env-based namespaces: namespace = blume-mcp-<env>
	if environment != "" {
		if strings.HasSuffix(h, ".svc.cluster.local") {
			parts := strings.Split(h, ".")
			if len(parts) >= 4 && parts[len(parts)-3] == "svc" {
				namespace := parts[len(parts)-4]
				if namespace == "blume-mcp-"+environment {
					return true
				}
			}
		}
	}

	return false
}
