package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"blume-mcp/dispatcher/internal/model"
)

type httpReader struct {
	route func(context.Context, string, int) (RouteResult, error)
	view  View
}

func (r httpReader) Route(ctx context.Context, query string, topK int) (RouteResult, error) {
	return r.route(ctx, query, topK)
}

func (r httpReader) View() View { return r.view }

func newHTTPHandler(t *testing.T, reader httpReader) http.Handler {
	t.Helper()
	return NewHandler(reader, 3)
}

func performHTTP(handler http.Handler, method, target, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, strings.NewReader(body)))
	return recorder
}

func decodeHTTPJSON(t *testing.T, recorder *httptest.ResponseRecorder, target any) {
	t.Helper()
	if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
		t.Fatalf("decode response %q: %v", recorder.Body.String(), err)
	}
}

func TestHTTPRoute(t *testing.T) {
	var gotQuery string
	var gotTopK int
	handler := newHTTPHandler(t, httpReader{
		route: func(_ context.Context, query string, topK int) (RouteResult, error) {
			gotQuery, gotTopK = query, topK
			return RouteResult{
				Generation: "2026-09-04T12:00:00Z/42",
				Stale:      true,
				Candidates: []model.Candidate{{
					Name: "agent", Score: 3.5, Reason: "name", MCPURL: "https://agent.example.com/mcp",
				}},
			}, nil
		},
	})

	recorder := performHTTP(handler, http.MethodPost, "/v1/route", `{"query":"  Agent authentication  ","topK":2}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if gotQuery != "Agent authentication" || gotTopK != 2 {
		t.Fatalf("Route(%q, %d), want (%q, %d)", gotQuery, gotTopK, "Agent authentication", 2)
	}
	var response struct {
		Generation string `json:"generation"`
		Stale      bool   `json:"stale"`
		Candidates []struct {
			Name   string  `json:"name"`
			Score  float64 `json:"score"`
			Reason string  `json:"reason"`
			MCPURL string  `json:"mcpUrl"`
		} `json:"candidates"`
	}
	decodeHTTPJSON(t, recorder, &response)
	if response.Generation != "2026-09-04T12:00:00Z/42" || !response.Stale || len(response.Candidates) != 1 {
		t.Fatalf("response = %+v", response)
	}
	if candidate := response.Candidates[0]; candidate.Name != "agent" || candidate.Score != 3.5 || candidate.Reason != "name" || candidate.MCPURL != "https://agent.example.com/mcp" {
		t.Fatalf("candidate = %+v", candidate)
	}
}

func TestHTTPRouteUsesDefaultTopKAndReturnsNonNilCandidates(t *testing.T) {
	var gotTopK int
	handler := newHTTPHandler(t, httpReader{
		route: func(_ context.Context, _ string, topK int) (RouteResult, error) {
			gotTopK = topK
			return RouteResult{}, nil
		},
	})

	for _, body := range []string{`{"query":"agent"}`, `{"query":"agent","topK":0}`} {
		recorder := performHTTP(handler, http.MethodPost, "/v1/route", body)
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
		}
		if gotTopK != 3 {
			t.Fatalf("topK = %d, want default 3", gotTopK)
		}
		var response struct {
			Candidates json.RawMessage `json:"candidates"`
		}
		decodeHTTPJSON(t, recorder, &response)
		if string(response.Candidates) != "[]" {
			t.Fatalf("candidates = %s, want []", response.Candidates)
		}
	}
}

func TestHTTPRouteErrors(t *testing.T) {
	t.Run("not ready", func(t *testing.T) {
		handler := newHTTPHandler(t, httpReader{route: func(context.Context, string, int) (RouteResult, error) {
			return RouteResult{}, ErrNotReady
		}})
		recorder := performHTTP(handler, http.MethodPost, "/v1/route", `{"query":"agent"}`)
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
		}
	})

	t.Run("route failure is generic", func(t *testing.T) {
		handler := newHTTPHandler(t, httpReader{route: func(context.Context, string, int) (RouteResult, error) {
			return RouteResult{}, errors.New("fetch http://internal.example/token-secret failed")
		}})
		recorder := performHTTP(handler, http.MethodPost, "/v1/route", `{"query":"agent"}`)
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
		}
		if strings.Contains(recorder.Body.String(), "internal.example") || strings.Contains(recorder.Body.String(), "token-secret") {
			t.Fatalf("internal error leaked: %s", recorder.Body.String())
		}
	})
}

func TestHTTPRouteRejectsInvalidInput(t *testing.T) {
	handler := newHTTPHandler(t, httpReader{route: func(context.Context, string, int) (RouteResult, error) {
		return RouteResult{}, nil
	}})

	cases := []struct {
		name string
		body string
	}{
		{name: "malformed JSON", body: `{"query":`},
		{name: "unknown field", body: `{"query":"agent","extra":true}`},
		{name: "second JSON value", body: `{"query":"agent"} {}`},
		{name: "blank query", body: `{"query":" \t "}`},
		{name: "negative topK", body: `{"query":"agent","topK":-1}`},
		{name: "topK above maximum", body: `{"query":"agent","topK":11}`},
		{name: "null is not an object", body: `null`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := performHTTP(handler, http.MethodPost, "/v1/route", tc.body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
		})
	}

	recorder := performHTTP(handler, http.MethodPost, "/v1/route", `{"query":"`+strings.Repeat("a", 64*1024)+`"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("oversized status = %d, want %d: %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
}

func TestHTTPRoutePropagatesCanceledRequest(t *testing.T) {
	called := false
	handler := newHTTPHandler(t, httpReader{route: func(ctx context.Context, _ string, _ int) (RouteResult, error) {
		called = true
		return RouteResult{}, ctx.Err()
	}})
	request := httptest.NewRequest(http.MethodPost, "/v1/route", strings.NewReader(`{"query":"agent"}`))
	ctx, cancel := context.WithCancel(request.Context())
	cancel()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request.WithContext(ctx))
	if !called {
		t.Fatal("Route was not called")
	}
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

func TestHTTPInstances(t *testing.T) {
	instances := []model.Instance{
		{Name: "zeta", Title: "Zeta", Description: "zeta description", Enabled: true, Priority: 1, Aliases: nil, LLMSURL: "http://zeta.internal/llms.txt", MCPURL: "http://zeta.internal/mcp", PublicMCPURL: "https://zeta.example.com/mcp", Owner: "secret"},
		{Name: "disabled", Title: "Disabled", Description: "must not be exposed", Enabled: false, LLMSURL: "http://disabled.internal/llms.txt", MCPURL: "http://disabled.internal/mcp", PublicMCPURL: "https://disabled.example.com/mcp"},
		{Name: "alpha", Title: "Alpha", Description: "alpha description", Enabled: true, Priority: 2, Aliases: []string{"a"}, LLMSURL: "http://alpha.internal/llms.txt", MCPURL: "http://alpha.internal/mcp", PublicMCPURL: "https://alpha.example.com/mcp"},
	}
	handler := newHTTPHandler(t, httpReader{
		route: func(context.Context, string, int) (RouteResult, error) { return RouteResult{}, nil },
		view: View{
			Generation: "generation-7", Ready: true, Stale: true,
			Instances: instances,
		},
	})
	recorder := performHTTP(handler, http.MethodGet, "/v1/instances", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if body := recorder.Body.String(); strings.Contains(body, ".internal") || strings.Contains(body, "secret") || strings.Contains(body, "llms") || strings.Contains(body, "disabled") {
		t.Fatalf("internal instance data leaked: %s", body)
	}
	var response struct {
		Generation string `json:"generation"`
		Ready      bool   `json:"ready"`
		Stale      bool   `json:"stale"`
		Instances  []struct {
			Name    string   `json:"name"`
			Aliases []string `json:"aliases"`
			MCPURL  string   `json:"mcpUrl"`
		} `json:"instances"`
	}
	decodeHTTPJSON(t, recorder, &response)
	if response.Generation != "generation-7" || !response.Ready || !response.Stale || len(response.Instances) != 2 {
		t.Fatalf("response = %+v", response)
	}
	if response.Instances[0].Name != "alpha" || response.Instances[1].Name != "zeta" {
		t.Fatalf("instances not sorted: %+v", response.Instances)
	}
	if response.Instances[0].MCPURL != "https://alpha.example.com/mcp" || response.Instances[1].Aliases == nil {
		t.Fatalf("public URL or non-nil aliases missing: %+v", response.Instances)
	}
	if instances[0].Name != "zeta" || instances[1].Name != "disabled" || instances[2].Name != "alpha" {
		t.Fatalf("View instances were mutated: %+v", instances)
	}
}

func TestHTTPInstancesReturnsNonNilEmptyArrayBeforeReadiness(t *testing.T) {
	handler := newHTTPHandler(t, httpReader{
		route: func(context.Context, string, int) (RouteResult, error) { return RouteResult{}, nil },
	})
	recorder := performHTTP(handler, http.MethodGet, "/v1/instances", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var response struct {
		Instances json.RawMessage `json:"instances"`
	}
	decodeHTTPJSON(t, recorder, &response)
	if string(response.Instances) != "[]" {
		t.Fatalf("instances = %s, want []", response.Instances)
	}
}

func TestHTTPHealthReadinessAndMethods(t *testing.T) {
	ready := newHTTPHandler(t, httpReader{
		route: func(context.Context, string, int) (RouteResult, error) { return RouteResult{}, nil },
		view:  View{Ready: true},
	})
	notReady := newHTTPHandler(t, httpReader{
		route: func(context.Context, string, int) (RouteResult, error) { return RouteResult{}, nil },
	})

	for _, tc := range []struct {
		name    string
		handler http.Handler
		method  string
		target  string
		want    int
		status  string
	}{
		{name: "health", handler: ready, method: http.MethodGet, target: "/healthz", want: http.StatusOK, status: "ok"},
		{name: "ready", handler: ready, method: http.MethodGet, target: "/readyz", want: http.StatusOK, status: "ready"},
		{name: "not ready", handler: notReady, method: http.MethodGet, target: "/readyz", want: http.StatusServiceUnavailable, status: "not_ready"},
		{name: "route wrong method", handler: ready, method: http.MethodGet, target: "/v1/route", want: http.StatusMethodNotAllowed},
		{name: "instances wrong method", handler: ready, method: http.MethodPost, target: "/v1/instances", want: http.StatusMethodNotAllowed},
		{name: "health wrong method", handler: ready, method: http.MethodPost, target: "/healthz", want: http.StatusMethodNotAllowed},
		{name: "ready wrong method", handler: ready, method: http.MethodPost, target: "/readyz", want: http.StatusMethodNotAllowed},
		{name: "unknown path", handler: ready, method: http.MethodGet, target: "/unknown", want: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := performHTTP(tc.handler, tc.method, tc.target, "")
			if recorder.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tc.want, recorder.Body.String())
			}
			if tc.status != "" && !strings.Contains(recorder.Body.String(), `"status":"`+tc.status+`"`) {
				t.Fatalf("body = %s, want status %q", recorder.Body.String(), tc.status)
			}
		})
	}
}
