package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"

	"blume-mcp/dispatcher/internal/mcpclient"
	"blume-mcp/dispatcher/internal/model"
)

func toolText(value any, failed bool) mcpclient.Result {
	data, _ := json.Marshal(value)
	return mcpclient.Result{Content: []mcpclient.Content{{Type: "text", Text: string(data)}}, IsError: failed}
}

func callAggregateTool(ctx context.Context, runtime Reader, caller ToolCaller, defaultTopK int, name string, arguments json.RawMessage) (any, *rpcError) {
	invalid := &rpcError{-32602, "invalid tool arguments"}
	switch name {
	case "list_mcp_servers":
		if decodeArguments(arguments, &struct{}{}) != nil {
			return nil, invalid
		}
		view := runtime.View()
		return toolText(instancesResponse{Generation: view.Generation, Ready: view.Ready, Stale: view.Stale, Instances: instanceDTOs(view.Instances)}, false), nil
	case "route_query":
		var args struct {
			Query string `json:"query"`
			TopK  *int   `json:"topK"`
		}
		if decodeArguments(arguments, &args) != nil || strings.TrimSpace(args.Query) == "" {
			return nil, invalid
		}
		topK := defaultTopK
		if args.TopK != nil {
			topK = *args.TopK
		}
		if topK < 1 || topK > 10 {
			return nil, invalid
		}
		result, err := runtime.Route(ctx, strings.TrimSpace(args.Query), topK)
		if err != nil {
			return toolText(errorResponse{Error: "routing unavailable"}, true), nil
		}
		return toolText(routeResponse{Generation: result.Generation, Stale: result.Stale, Candidates: candidateDTOs(result.Candidates)}, false), nil
	case "search":
		var args struct {
			Query string `json:"query"`
		}
		if decodeArguments(arguments, &args) != nil || strings.TrimSpace(args.Query) == "" {
			return nil, invalid
		}
		return aggregateSearch(ctx, runtime, caller, strings.TrimSpace(args.Query)), nil
	case "get_page":
		var args struct {
			Server string `json:"server"`
			Path   string `json:"path"`
		}
		if decodeArguments(arguments, &args) != nil || args.Server == "" || !validPagePath(args.Path) {
			return nil, invalid
		}
		view := runtime.View()
		if !view.Ready {
			return toolText(errorResponse{Error: "service unavailable"}, true), nil
		}
		instance, ok := findInstance(view.Instances, args.Server)
		if !ok {
			return nil, &rpcError{-32602, "unknown server"}
		}
		if caller == nil {
			return toolText(errorResponse{Error: "downstream unavailable"}, true), nil
		}
		params, _ := json.Marshal(map[string]string{"route": args.Path})
		result, err := caller.CallTool(ctx, instance.MCPURL, "get_page", params)
		if err != nil || result.IsError {
			return toolText(errorResponse{Error: downstreamError(err)}, true), nil
		}
		return toolText(map[string]any{"server": instance.Name, "path": args.Path, "generation": view.Generation, "stale": view.Stale, "content": result.Content}, false), nil
	default:
		return nil, &rpcError{-32602, "unknown tool"}
	}
}

func validPagePath(path string) bool {
	u, err := url.Parse(path)
	return err == nil && strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && !strings.Contains(path, "\\") && u.Scheme == "" && u.Host == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func findInstance(instances []model.Instance, name string) (model.Instance, bool) {
	for _, instance := range instances {
		if instance.Enabled && instance.Name == name {
			return instance, true
		}
	}
	return model.Instance{}, false
}

func downstreamError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "downstream timeout"
	}
	return "downstream unavailable"
}

func aggregateSearch(ctx context.Context, runtime Reader, caller ToolCaller, query string) mcpclient.Result {
	route, err := runtime.Route(ctx, query, 1) // router includes a second candidate only when ambiguous
	if err != nil {
		return toolText(errorResponse{Error: "routing unavailable"}, true)
	}
	candidates := route.Candidates
	if len(candidates) > 2 {
		candidates = candidates[:2]
	}
	type outcome struct {
		hits []map[string]any
		err  error
	}
	outcomes := make([]outcome, len(candidates))
	params, _ := json.Marshal(map[string]string{"query": query})
	var wg sync.WaitGroup
	for i, candidate := range candidates {
		wg.Add(1)
		go func(i int, candidate model.Candidate) {
			defer wg.Done()
			instance, ok := findInstance(route.Instances, candidate.Name)
			if !ok || caller == nil {
				outcomes[i].err = mcpclient.ErrUnavailable
				return
			}
			result, err := caller.CallTool(ctx, instance.MCPURL, "search_docs", params)
			if err != nil {
				outcomes[i].err = err
				return
			}
			if result.IsError || len(result.Content) != 1 || result.Content[0].Type != "text" || json.Unmarshal([]byte(result.Content[0].Text), &outcomes[i].hits) != nil {
				outcomes[i].err = mcpclient.ErrUnavailable
				return
			}
			for _, hit := range outcomes[i].hits {
				if hit == nil {
					outcomes[i].err = mcpclient.ErrUnavailable
					return
				}
				hit["server"] = candidate.Name
			}
		}(i, candidate)
	}
	wg.Wait()
	hits := []map[string]any{}
	failures := []map[string]string{}
	for i, outcome := range outcomes {
		if outcome.err != nil {
			failures = append(failures, map[string]string{"server": candidates[i].Name, "error": downstreamError(outcome.err)})
		} else {
			hits = append(hits, outcome.hits...)
		}
	}
	failed := len(candidates) > 0 && len(failures) == len(candidates)
	return toolText(map[string]any{"generation": route.Generation, "stale": route.Stale, "partial": len(failures) > 0 && !failed, "results": hits, "errors": failures}, failed)
}
