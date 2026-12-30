package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"blume-mcp/dispatcher/internal/config"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, typ, data string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {typ}}, Body: io.NopCloser(strings.NewReader(data))}
}

func TestClientHandshakeAndToolCall(t *testing.T) {
	for _, sse := range []bool{false, true} {
		t.Run(fmt.Sprint(sse), func(t *testing.T) {
			cfg := config.DefaultConfig()
			client := NewClient(cfg, []string{"internal"})
			var methods []string
			client.httpClient.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "http://agent.internal/mcp" {
					t.Fatalf("unexpected URL: %s", r.URL)
				}
				if r.Header.Get("Authorization") != "" {
					t.Fatal("credentials forwarded")
				}
				if r.Method == http.MethodDelete {
					methods = append(methods, "DELETE")
					return response(200, "application/json", ""), nil
				}
				var request struct {
					ID     int             `json:"id"`
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				methods = append(methods, request.Method)
				if request.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != "test-session" {
					t.Fatal("missing negotiated session")
				}
				if r.Header.Get("MCP-Protocol-Version") != ProtocolVersion {
					t.Fatal("missing negotiated version")
				}
				if request.Method == "notifications/initialized" {
					return response(202, "application/json", ""), nil
				}
				payload := `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"test","version":"1"}}`
				if request.Method == "tools/call" {
					var params struct {
						Name      string            `json:"name"`
						Arguments map[string]string `json:"arguments"`
					}
					json.Unmarshal(request.Params, &params)
					if params.Name != "get_page" || params.Arguments["route"] != "/authentication" {
						t.Fatalf("params: %s", request.Params)
					}
					payload = `{"content":[{"type":"text","text":"# Authentication"}]}`
				}
				body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, request.ID, payload)
				typ := "application/json"
				if sse {
					typ = "text/event-stream"
					body = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\ndata: " + body + "\n\n"
				}
				res := response(200, typ, body)
				if request.Method == "initialize" {
					res.Header.Set("Mcp-Session-Id", "test-session")
				}
				return res, nil
			})
			got, err := client.CallTool(context.Background(), "http://agent.internal/mcp", "get_page", json.RawMessage(`{"route":"/authentication"}`))
			if err != nil || len(got.Content) != 1 || got.Content[0].Text != "# Authentication" {
				t.Fatalf("result = %+v, %v", got, err)
			}
			if strings.Join(methods, ",") != "initialize,notifications/initialized,tools/call,DELETE" {
				t.Fatalf("methods = %v", methods)
			}
		})
	}
}

func TestClientRejectsUntrustedEndpointsAndToolsBeforeNetwork(t *testing.T) {
	client := NewClient(config.DefaultConfig(), []string{"internal"})
	client.httpClient.Transport = transportFunc(func(*http.Request) (*http.Response, error) { t.Fatal("network called"); return nil, nil })
	for _, endpoint := range []string{"https://public.example/mcp", "http://agent.internal.evil/mcp", "http://agent.internal:8080/mcp", "http://user@agent.internal/mcp", "http://agent.internal/other"} {
		if _, err := client.CallTool(context.Background(), endpoint, "get_page", json.RawMessage(`{}`)); err == nil {
			t.Fatalf("accepted %s", endpoint)
		}
	}
	if _, err := client.CallTool(context.Background(), "http://agent.internal/mcp", "write", json.RawMessage(`{}`)); err == nil {
		t.Fatal("write tool accepted")
	}
}

func TestClientBoundsResponsesRejectsRedirectsAndSanitizesErrors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{"redirect", 302, "secret"}, {"server error", 500, "secret"},
		{"oversize", 200, strings.Repeat("x", 300)}, {"wrong id", 200, `{"jsonrpc":"2.0","id":22,"result":{}}`},
		{"rpc error", 200, `{"jsonrpc":"2.0","id":1,"error":{"message":"secret"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.MaxContentSize = 256
			client := NewClient(cfg, []string{"internal"})
			calls := 0
			client.httpClient.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
				calls++
				res := response(tt.status, "application/json", tt.body)
				res.Header.Set("Location", "http://external.example/mcp")
				return res, nil
			})
			_, err := client.CallTool(context.Background(), "http://agent.internal/mcp", "get_page", json.RawMessage(`{}`))
			if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "secret") || calls != 1 {
				t.Fatalf("err = %v, calls = %d", err, calls)
			}
		})
	}
}

func TestClientPropagatesDeadline(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MCPCallTimeout = 5 * time.Millisecond
	client := NewClient(cfg, []string{"internal"})
	client.httpClient.Transport = transportFunc(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	_, err := client.CallTool(context.Background(), "http://agent.internal/mcp", "get_page", json.RawMessage(`{}`))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v", err)
	}
}

func TestClientWithBlumeRuntime(t *testing.T) {
	endpoint := os.Getenv("BLUME_MCP_RUNTIME_URL")
	if endpoint == "" {
		t.Skip("run make integration-test to start the Blume runtime")
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(config.DefaultConfig(), []string{"internal"})
	transport := client.httpClient.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, u.Host)
	}
	result, err := client.CallTool(context.Background(), "http://agent.internal/mcp", "search_docs", json.RawMessage(`{"query":"Agentの認証設定"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Content[0].Text, "/authentication") {
		t.Fatalf("search = %+v", result)
	}
	result, err = client.CallTool(context.Background(), "http://agent.internal/mcp", "get_page", json.RawMessage(`{"route":"/authentication"}`))
	if err != nil || !strings.Contains(fmt.Sprint(result), "認証") {
		t.Fatalf("page = %+v, err = %v", result, err)
	}
}
