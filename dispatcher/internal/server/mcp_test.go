package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"blume-mcp/dispatcher/internal/mcpclient"
	"blume-mcp/dispatcher/internal/model"
)

type toolCallerFunc func(context.Context, string, string, json.RawMessage) (mcpclient.Result, error)

func (f toolCallerFunc) CallTool(ctx context.Context, endpoint, tool string, params json.RawMessage) (mcpclient.Result, error) {
	return f(ctx, endpoint, tool, params)
}

func mcpRequest(handler http.Handler, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "http://dispatcher.example/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func testMCPReader() httpReader {
	instances := []model.Instance{
		{Name: "agent", Enabled: true, MCPURL: "http://agent.internal/mcp", PublicMCPURL: "https://agent.example/mcp"},
		{Name: "server", Enabled: true, MCPURL: "http://server.internal/mcp", PublicMCPURL: "https://server.example/mcp"},
	}
	return httpReader{view: View{Generation: "g1", Ready: true, Stale: true, Instances: instances}, route: func(context.Context, string, int) (RouteResult, error) {
		return RouteResult{Generation: "g1", Stale: true, Instances: instances, Candidates: []model.Candidate{{Name: "agent"}, {Name: "server"}, {Name: "never-called"}}}, nil
	}}
}

func TestMCPProtocolAndInputValidation(t *testing.T) {
	handler := NewHandler(testMCPReader(), 3)
	for _, tt := range []struct {
		name, body string
		headers    map[string]string
		status     int
		fragment   string
	}{
		{"initialize", `{"jsonrpc":"2.0","id":"a","method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`, nil, 200, `"protocolVersion":"2025-06-18"`},
		{"notification", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil, 202, ""},
		{"tools", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil, 200, `"readOnlyHint":true`},
		{"list", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_mcp_servers","arguments":{}}}`, nil, 200, "agent.example"},
		{"unknown method", `{"jsonrpc":"2.0","id":1,"method":"write"}`, nil, 200, `"code":-32601`},
		{"unknown tool", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"write"}}`, nil, 200, `"code":-32602`},
		{"empty query", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":{"query":" "}}}`, nil, 200, `"code":-32602`},
		{"unknown argument", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":{"query":"agent","url":"http://evil"}}}`, nil, 200, `"code":-32602`},
		{"bad path", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_page","arguments":{"server":"agent","path":"https://evil/"}}}`, nil, 200, `"code":-32602`},
		{"malformed", `{`, nil, 400, `"code":-32700`},
		{"batch", `[]`, nil, 400, `"code":-32600`},
		{"null id", `{"jsonrpc":"2.0","id":null,"method":"ping"}`, nil, 400, `"code":-32600`},
		{"oversize", strings.Repeat("x", maxRouteRequestBytes+1), nil, 413, "request too large"},
		{"origin", `{}`, map[string]string{"Origin": "https://evil.example"}, 403, "origin not allowed"},
		{"version", `{}`, map[string]string{"MCP-Protocol-Version": "bad"}, 400, "unsupported protocol"},
		{"accept", `{}`, map[string]string{"Accept": "application/json"}, 406, "accept"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := mcpRequest(handler, tt.body, tt.headers)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.fragment) {
				t.Fatalf("%d: %s", w.Code, w.Body)
			}
			if strings.Contains(w.Body.String(), ".internal") {
				t.Fatal("internal endpoint leaked")
			}
		})
	}
	if w := performHTTP(handler, http.MethodGet, "/mcp", ""); w.Code != 405 {
		t.Fatalf("GET = %d", w.Code)
	}
}

func TestMCPSearchBoundedParallelPartialResults(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{}, 2)
	caller := toolCallerFunc(func(ctx context.Context, endpoint, tool string, params json.RawMessage) (mcpclient.Result, error) {
		calls.Add(1)
		started <- struct{}{}
		if tool != "search_docs" || string(params) != `{"query":"agent"}` {
			return mcpclient.Result{}, errors.New("wrong call")
		}
		for calls.Load() < 2 {
			select {
			case <-ctx.Done():
				return mcpclient.Result{}, ctx.Err()
			case <-time.After(time.Millisecond):
			}
		}
		if strings.Contains(endpoint, "server.internal") {
			return mcpclient.Result{}, context.DeadlineExceeded
		}
		return mcpclient.Result{Content: []mcpclient.Content{{Type: "text", Text: `[{"route":"/authentication","title":"Authentication"}]`}}}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result := aggregateSearch(ctx, testMCPReader(), caller, "agent")
	if calls.Load() != 2 || result.IsError {
		t.Fatalf("calls = %d, result = %+v", calls.Load(), result)
	}
	var payload struct {
		Generation string              `json:"generation"`
		Stale      bool                `json:"stale"`
		Partial    bool                `json:"partial"`
		Results    []map[string]any    `json:"results"`
		Errors     []map[string]string `json:"errors"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Generation != "g1" || !payload.Stale || !payload.Partial || len(payload.Results) != 1 || payload.Results[0]["server"] != "agent" || payload.Errors[0]["error"] != "downstream timeout" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestMCPSearchEmptyAndFailed(t *testing.T) {
	reader := testMCPReader()
	result := aggregateSearch(context.Background(), reader, nil, "agent")
	if !result.IsError {
		t.Fatal("all failed search marked successful")
	}
	reader.route = func(context.Context, string, int) (RouteResult, error) { return RouteResult{Generation: "empty"}, nil }
	result = aggregateSearch(context.Background(), reader, nil, "unknown")
	if result.IsError || !strings.Contains(result.Content[0].Text, `"results":[]`) {
		t.Fatalf("empty result = %+v", result)
	}
}

func TestMCPGetPageUsesCatalogEndpointAndMapsPath(t *testing.T) {
	caller := toolCallerFunc(func(_ context.Context, endpoint, tool string, params json.RawMessage) (mcpclient.Result, error) {
		if endpoint != "http://agent.internal/mcp" || tool != "get_page" || string(params) != `{"route":"/authentication"}` {
			t.Fatalf("call = %s %s %s", endpoint, tool, params)
		}
		return mcpclient.Result{Content: []mcpclient.Content{{Type: "text", Text: "# Page"}}}, nil
	})
	result, failure := callAggregateTool(context.Background(), testMCPReader(), caller, 3, "get_page", json.RawMessage(`{"server":"agent","path":"/authentication"}`))
	if failure != nil || !strings.Contains(fmt.Sprint(result), "# Page") {
		t.Fatalf("result = %v, failure = %v", result, failure)
	}
}

// Exercise the HTTP entry point using the official SDK already used by Blume.
func TestMCPWithOfficialSDK(t *testing.T) {
	if os.Getenv("BLUME_MCP_SDK_TEST") != "1" {
		t.Skip("run make integration-test with Node dependencies installed")
	}
	caller := toolCallerFunc(func(_ context.Context, _ string, tool string, _ json.RawMessage) (mcpclient.Result, error) {
		text := "# Authentication"
		if tool == "search_docs" {
			text = `[{"route":"/authentication","title":"Authentication"}]`
		}
		return mcpclient.Result{Content: []mcpclient.Content{{Type: "text", Text: text}}}, nil
	})
	httpServer := httptest.NewServer(NewHandler(testMCPReader(), 3, caller))
	defer httpServer.Close()
	cmd := exec.Command("node", "../../../blume-runtime/scripts/dispatcher-client.mjs", httpServer.URL+"/mcp")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("SDK interoperability: %v\n%s", err, output)
	}
}
