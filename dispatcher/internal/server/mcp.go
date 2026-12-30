package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"blume-mcp/dispatcher/internal/mcpclient"
)

type ToolCaller interface {
	CallTool(context.Context, string, string, json.RawMessage) (mcpclient.Result, error)
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// JSON responses and no session IDs keep the entry point stateless across replicas.
func newMCPHandler(runtime Reader, topK int, caller ToolCaller) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
				writeJSON(w, http.StatusForbidden, errorResponse{Error: "origin not allowed"})
				return
			}
		}
		if version := r.Header.Get("MCP-Protocol-Version"); version != "" && !mcpclient.SupportedVersion(version) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "unsupported protocol version"})
			return
		}
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, errorResponse{Error: "application/json required"})
			return
		}
		if !accepts(r.Header.Get("Accept"), "application/json") || !accepts(r.Header.Get("Accept"), "text/event-stream") {
			writeJSON(w, http.StatusNotAcceptable, errorResponse{Error: "accept application/json and text/event-stream"})
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRouteRequestBytes))
		if err != nil {
			writeRPC(w, http.StatusRequestEntityTooLarge, nil, nil, &rpcError{-32600, "request too large"})
			return
		}
		if !json.Valid(data) {
			writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{-32700, "parse error"})
			return
		}
		var request rpcRequest
		if json.Unmarshal(data, &request) != nil || request.JSONRPC != "2.0" || request.Method == "" || !validRPCID(request.ID) {
			writeRPC(w, http.StatusBadRequest, nil, nil, &rpcError{-32600, "invalid request"})
			return
		}
		if len(request.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		result, failure := dispatchMCP(ctx, request, runtime, topK, caller)
		writeRPC(w, http.StatusOK, request.ID, result, failure)
	})
}

func accepts(header, expected string) bool {
	for _, item := range strings.Split(header, ",") {
		typ, params, err := mime.ParseMediaType(strings.TrimSpace(item))
		if err == nil && typ == expected && params["q"] != "0" {
			return true
		}
	}
	return false
}

func validRPCID(id json.RawMessage) bool {
	if len(id) == 0 {
		return true
	}
	var s string
	if json.Unmarshal(id, &s) == nil {
		return string(id) != "null"
	}
	_, err := strconv.ParseInt(string(id), 10, 64)
	return err == nil
}

func writeRPC(w http.ResponseWriter, status int, id json.RawMessage, result any, failure *rpcError) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	response := map[string]any{"jsonrpc": "2.0", "id": id}
	if failure != nil {
		response["error"] = failure
	} else {
		response["result"] = result
	}
	writeJSON(w, status, response)
}

func decodeArguments(data json.RawMessage, target any) error {
	if len(data) == 0 {
		data = json.RawMessage("{}")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return io.ErrUnexpectedEOF
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func dispatchMCP(ctx context.Context, request rpcRequest, runtime Reader, topK int, caller ToolCaller) (any, *rpcError) {
	switch request.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string         `json:"protocolVersion"`
			Capabilities    map[string]any `json:"capabilities"`
			ClientInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"clientInfo"`
		}
		if json.Unmarshal(request.Params, &params) != nil || params.ProtocolVersion == "" || params.Capabilities == nil || params.ClientInfo.Name == "" || params.ClientInfo.Version == "" {
			return nil, &rpcError{-32602, "invalid initialize parameters"}
		}
		version := params.ProtocolVersion
		if !mcpclient.SupportedVersion(version) {
			version = mcpclient.ProtocolVersion
		}
		return map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "blume-dispatcher", "version": "1.0.0"}}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": aggregateTools()}, nil
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Meta      json.RawMessage `json:"_meta"`
		}
		if decodeArguments(request.Params, &params) != nil {
			return nil, &rpcError{-32602, "invalid tool parameters"}
		}
		return callAggregateTool(ctx, runtime, caller, topK, params.Name, params.Arguments)
	default:
		return nil, &rpcError{-32601, "method not found"}
	}
}

func aggregateTools() []map[string]any {
	text := map[string]any{"type": "string", "minLength": 1}
	schema := func(properties map[string]any, required ...string) map[string]any {
		if required == nil {
			required = []string{}
		}
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	tools := []map[string]any{
		{"name": "list_mcp_servers", "description": "List available documentation servers and their freshness.", "inputSchema": schema(map[string]any{})},
		{"name": "route_query", "description": "Find the documentation servers relevant to a query.", "inputSchema": schema(map[string]any{"query": text, "topK": map[string]any{"type": "integer", "minimum": 1, "maximum": 10}}, "query")},
		{"name": "search", "description": "Search at most two relevant documentation servers. Each hit includes server and route for get_page. Reports partial failures.", "inputSchema": schema(map[string]any{"query": text}, "query")},
		{"name": "get_page", "description": "Read a documentation page using a server name and page path returned by search (route).", "inputSchema": schema(map[string]any{"server": text, "path": text}, "server", "path")},
	}
	for _, tool := range tools {
		tool["annotations"] = map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}
	}
	return tools
}
