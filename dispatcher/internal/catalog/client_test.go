package catalog

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"blume-mcp/dispatcher/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testClient(t *testing.T, body string) *Client {
	t.Helper()
	allowList := []string{"blume-mcp-int.svc.cluster.local"}
	c := NewClient(config.Config{BackstageBaseURL: "http://backstage.invalid", Environment: "int", Timeout: time.Second}, allowList)
	c.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	return c
}

func TestDiscoverGeneratedComponent(t *testing.T) {
	body := `[{"apiVersion":"backstage.io/v1alpha1","kind":"Component","metadata":{"name":"blume-mcp-agent","title":"Agent","description":"Agent documentation","annotations":{"blume-mcp.openai.example/enabled":"true","blume-mcp.openai.example/environment":"int","blume-mcp.openai.example/llms-url":"http://blume-agent.blume-mcp-int.svc.cluster.local/llms.txt","blume-mcp.openai.example/mcp-url":"http://blume-agent.blume-mcp-int.svc.cluster.local/mcp","blume-mcp.openai.example/public-mcp-url":"https://agent.int.mcp.example.com/mcp","blume-mcp.openai.example/priority":"100","blume-mcp.openai.example/aliases":"agent,エージェント"}},"spec":{"type":"mcp-server","owner":"group:default/platform-team"}}]`

	instances, err := testClient(t, body).Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) != 1 {
		t.Fatalf("got %d instances, want 1", len(instances))
	}
	got := instances[0]
	if got.Name != "blume-mcp-agent" || got.Owner != "group:default/platform-team" || got.Environment != "int" {
		t.Fatalf("unexpected instance: %+v", got)
	}
	if got.Priority != 100 || len(got.Aliases) != 2 || got.Aliases[1] != "エージェント" {
		t.Fatalf("annotations not parsed: %+v", got)
	}
	if got.Description != "Agent documentation" {
		t.Fatalf("Description = %q, want Agent documentation", got.Description)
	}
	if got.MCPURL != "http://blume-agent.blume-mcp-int.svc.cluster.local/mcp" {
		t.Fatalf("internal MCP URL = %q", got.MCPURL)
	}
	if got.PublicMCPURL != "https://agent.int.mcp.example.com/mcp" {
		t.Fatalf("public MCP URL = %q", got.PublicMCPURL)
	}
}

func TestDiscoverFiltersInvalidComponents(t *testing.T) {
	validURLs := `"blume-mcp.openai.example/llms-url":"http://blume-agent.blume-mcp-int.svc.cluster.local/llms.txt","blume-mcp.openai.example/mcp-url":"http://blume-agent.blume-mcp-int.svc.cluster.local/mcp","blume-mcp.openai.example/public-mcp-url":"https://agent.int.mcp.example.com/mcp"`
	tests := []struct{ name, component string }{
		{"non-component", `{"kind":"API","metadata":{"name":"api"}}`},
		{"annotations-missing", `{"kind":"Component","metadata":{"name":"missing"},"spec":{}}`},
		{"annotations-wrong-type", `{"kind":"Component","metadata":{"name":"wrong","annotations":[]},"spec":{}}`},
		{"disabled", `{"kind":"Component","metadata":{"name":"disabled","annotations":{"blume-mcp.openai.example/enabled":"false"}},"spec":{}}`},
		{"environment-missing", `{"kind":"Component","metadata":{"name":"missing-env","annotations":{"blume-mcp.openai.example/enabled":"true",` + validURLs + `}},"spec":{}}`},
		{"wrong-environment", `{"kind":"Component","metadata":{"name":"prd","annotations":{"blume-mcp.openai.example/enabled":"true","blume-mcp.openai.example/environment":"prd",` + validURLs + `}},"spec":{}}`},
		{"malformed-priority", `{"kind":"Component","metadata":{"name":"priority","annotations":{"blume-mcp.openai.example/enabled":"true","blume-mcp.openai.example/environment":"int","blume-mcp.openai.example/priority":"high",` + validURLs + `}},"spec":{}}`},
		{"malformed-url", `{"kind":"Component","metadata":{"name":"url","annotations":{"blume-mcp.openai.example/enabled":"true","blume-mcp.openai.example/environment":"int","blume-mcp.openai.example/llms-url":"http://localhost/llms.txt","blume-mcp.openai.example/mcp-url":"http://localhost/mcp"}},"spec":{}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			instances, err := testClient(t, "["+tt.component+"]").Discover(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(instances) != 0 {
				t.Fatalf("got %+v, want component filtered", instances)
			}
		})
	}
}

func TestValidPublicMCPURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "valid", raw: "https://public.example/mcp", want: true},
		{name: "http scheme", raw: "http://public.example/mcp"},
		{name: "user information", raw: "https://user:password@public.example/mcp"},
		{name: "fragment", raw: "https://public.example/mcp#fragment"},
		{name: "empty query delimiter", raw: "https://public.example/mcp?"},
		{name: "missing host", raw: "https:///mcp"},
		{name: "wrong path", raw: "https://public.example/other"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validPublicMCPURL(tt.raw); got != tt.want {
				t.Fatalf("validPublicMCPURL(%q) = %t, want %t", tt.raw, got, tt.want)
			}
		})
	}
}

func TestDiscoverPropagatesContextAndDoesNotExposeBody(t *testing.T) {
	allowList := []string{}
	c := NewClient(config.Config{BackstageBaseURL: "http://backstage.invalid", Timeout: time.Second}, allowList)
	c.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Context().Err() == nil {
			t.Fatal("request context was not canceled")
		}
		return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("secret response body")), Request: r}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Discover(ctx)
	if err == nil {
		t.Fatal("expected catalog error")
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "backstage.invalid") {
		t.Fatalf("error exposes internal detail: %v", err)
	}
}

func TestDiscoverCancelsOnContextDoneDuringBackoff(t *testing.T) {
	allowList := []string{}
	ctx, cancel := context.WithCancel(context.Background())
	c := NewClient(config.Config{BackstageBaseURL: "http://backstage.invalid", Timeout: time.Second}, allowList)
	reqCount := 0
	triggerCancel := make(chan struct{})
	c.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		reqCount++
		if reqCount == 1 {
			close(triggerCancel)
			return &http.Response{StatusCode: http.StatusInternalServerError, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("[]")), Request: r}, nil
	})

	go func() {
		<-triggerCancel
		cancel()
	}()

	instances, err := c.Discover(ctx)
	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if len(instances) != 0 {
		t.Fatalf("expected no instances, got %d", len(instances))
	}
	if reqCount != 1 {
		t.Fatalf("expected exactly 1 request, got %d", reqCount)
	}
}

func TestCatalogRejectsNullAndOversizedArray(t *testing.T) {
	for _, body := range []string{"null", "[]" + strings.Repeat(" ", 10*1024*1024)} {
		if _, err := testClient(t, body).Discover(context.Background()); err == nil {
			t.Fatal("invalid catalog accepted")
		}
	}
}

func TestDuplicateEnabledNamesRejected(t *testing.T) {
	entity := `{"kind":"Component","metadata":{"name":"same","annotations":{"blume-mcp.openai.example/enabled":"true","blume-mcp.openai.example/environment":"int","blume-mcp.openai.example/llms-url":"http://a.blume-mcp-int.svc.cluster.local/llms.txt","blume-mcp.openai.example/mcp-url":"http://a.blume-mcp-int.svc.cluster.local/mcp","blume-mcp.openai.example/public-mcp-url":"https://a.example.com/mcp"}},"spec":{"type":"mcp-server"}}`
	if _, err := testClient(t, "["+entity+","+entity+"]").Discover(context.Background()); err == nil {
		t.Fatal("duplicate instance accepted")
	}
}

func TestCatalogRedirectDoesNotForwardBearerToAnotherOrigin(t *testing.T) {
	c := NewClient(config.Config{BackstageBaseURL: "http://catalog.example.invalid", CatalogToken: "synthetic-token", Timeout: time.Second}, nil)
	requests := 0
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.URL.Host != "catalog.example.invalid" {
			t.Error("cross-origin redirect issued")
			return &http.Response{Request: req, StatusCode: 200, Body: io.NopCloser(strings.NewReader("[]"))}, nil
		}
		return &http.Response{Request: req, StatusCode: 302, Header: http.Header{"Location": {"http://child.catalog.example.invalid/api/catalog/entities"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if _, err := c.Discover(context.Background()); err == nil {
		t.Fatal("cross-origin redirect accepted")
	}
	if requests != 1 {
		t.Fatalf("unexpected requests: %d", requests)
	}
}

func TestCatalogSameOriginRedirect(t *testing.T) {
	c := NewClient(config.Config{BackstageBaseURL: "http://catalog.example.invalid", CatalogToken: "synthetic-token", Timeout: time.Second}, nil)
	requests := 0
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Error("same-origin credential lost")
		}
		if requests == 1 {
			return &http.Response{Request: req, StatusCode: 302, Header: http.Header{"Location": {"/redirected"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{Request: req, StatusCode: 200, Body: io.NopCloser(strings.NewReader("[]"))}, nil
	})
	if _, err := c.Discover(context.Background()); err != nil || requests != 2 {
		t.Fatalf("same-origin redirect: %v, %d", err, requests)
	}
}
