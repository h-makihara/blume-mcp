// Package mcpclient calls the two read-only tools used by the dispatcher.
package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"blume-mcp/dispatcher/internal/config"
	"blume-mcp/dispatcher/internal/urlpolicy"
)

const ProtocolVersion = "2025-06-18"

var ErrUnavailable = errors.New("downstream MCP unavailable")

type Content struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type Result struct {
	Content []Content `json:"content"`
	IsError bool      `json:"isError,omitempty"`
}

type Client struct {
	httpClient *http.Client
	allowList  []string
	timeout    time.Duration
	maxBytes   int64
}

func NewClient(cfg config.Config, allowList []string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // cluster endpoints must not traverse environment proxies
	return &Client{
		httpClient: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		allowList:  append([]string(nil), allowList...), timeout: cfg.MCPCallTimeout, maxBytes: int64(cfg.MaxContentSize),
	}
}

// Each operation owns its short-lived session, so callers and replicas never
// share session state. Context covers initialize, notification and tool call.
func (c *Client) CallTool(ctx context.Context, endpoint, tool string, arguments json.RawMessage) (Result, error) {
	if !urlpolicy.ValidEndpoint(endpoint, "/mcp", c.allowList) || (tool != "search_docs" && tool != "get_page") {
		return Result{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	init, session, err := c.post(ctx, endpoint, "", ProtocolVersion, 1, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion, "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "blume-dispatcher", "version": "1.0.0"},
	})
	if err != nil {
		return Result{}, err
	}
	var initialized struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(init, &initialized) != nil || !SupportedVersion(initialized.ProtocolVersion) {
		return Result{}, ErrUnavailable
	}
	if session != "" {
		defer func() {
			// Best-effort cleanup stays inside the caller's deadline.
			req, _ := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
			req.Header.Set("Mcp-Session-Id", session)
			req.Header.Set("MCP-Protocol-Version", initialized.ProtocolVersion)
			if response, err := c.httpClient.Do(req); err == nil {
				response.Body.Close()
			}
		}()
	}
	if _, _, err := c.post(ctx, endpoint, session, initialized.ProtocolVersion, 0, "notifications/initialized", nil); err != nil {
		return Result{}, err
	}
	data, _, err := c.post(ctx, endpoint, session, initialized.ProtocolVersion, 2, "tools/call", map[string]any{"name": tool, "arguments": arguments})
	if err != nil {
		return Result{}, err
	}
	var result Result
	if json.Unmarshal(data, &result) != nil || result.Content == nil || result.IsError {
		return Result{}, ErrUnavailable
	}
	for _, content := range result.Content {
		if content.Type != "text" {
			return Result{}, ErrUnavailable
		}
	}
	return result, nil
}

func SupportedVersion(version string) bool {
	return version == ProtocolVersion || version == "2025-03-26"
}

func (c *Client) post(ctx context.Context, endpoint, session, version string, id int, method string, params any) (json.RawMessage, string, error) {
	message := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != 0 {
		message["id"] = id
	}
	if params != nil {
		message["params"] = params
	}
	body, err := json.Marshal(message)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "", ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", version)
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	response, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", ErrUnavailable
	}
	defer response.Body.Close()
	if id == 0 {
		if response.StatusCode != http.StatusAccepted {
			return nil, "", ErrUnavailable
		}
		return nil, "", nil
	}
	if response.StatusCode != http.StatusOK {
		return nil, "", ErrUnavailable
	}
	reader := &io.LimitedReader{R: response.Body, N: c.maxBytes + 1}
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	var data []byte
	switch mediaType {
	case "application/json":
		data, err = io.ReadAll(reader)
	case "text/event-stream":
		data, err = readEvent(reader, id, c.maxBytes)
	default:
		return nil, "", ErrUnavailable
	}
	if err != nil || reader.N <= 0 {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", ErrUnavailable
	}
	var rpc struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &rpc) != nil || rpc.JSONRPC != "2.0" || rpc.ID != id || len(rpc.Error) > 0 || len(rpc.Result) == 0 || string(rpc.Result) == "null" {
		return nil, "", ErrUnavailable
	}
	return rpc.Result, response.Header.Get("Mcp-Session-Id"), nil
}

// Stop at the matching response even if the downstream leaves its SSE stream open.
func readEvent(reader io.Reader, id int, maxBytes int64) ([]byte, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), int(maxBytes)+1)
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			payload := []byte(strings.Join(data, "\n"))
			var message struct {
				ID int `json:"id"`
			}
			if json.Unmarshal(payload, &message) == nil && message.ID == id {
				return payload, nil
			}
			data = nil
		} else if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	return nil, ErrUnavailable
}
