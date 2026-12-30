package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"

	"blume-mcp/dispatcher/internal/model"
)

const maxRouteRequestBytes = 64 * 1024

// Reader supplies the published runtime state needed by the HTTP API.
type Reader interface {
	Route(context.Context, string, int) (RouteResult, error)
	View() View
}

// NewHandler returns the dispatcher HTTP API handler.
func NewHandler(runtime Reader, defaultTopK int, downstream ...ToolCaller) http.Handler {
	mux := http.NewServeMux()
	var caller ToolCaller
	if len(downstream) > 0 {
		caller = downstream[0]
	}
	mux.Handle("/mcp", newMCPHandler(runtime, defaultTopK, caller))
	mux.HandleFunc("/v1/route", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		handleRoute(w, r, runtime, defaultTopK)
	})
	mux.HandleFunc("/v1/instances", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		handleInstances(w, runtime)
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		writeJSON(w, http.StatusOK, healthResponse{Status: "ok"})
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if runtime.View().Ready {
			writeJSON(w, http.StatusOK, healthResponse{Status: "ready"})
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, healthResponse{Status: "not_ready"})
	})
	return mux
}

type routeRequest struct {
	Query string `json:"query"`
	TopK  int    `json:"topK"`
}

type routeResponse struct {
	Generation string         `json:"generation"`
	Stale      bool           `json:"stale"`
	Candidates []candidateDTO `json:"candidates"`
}

type candidateDTO struct {
	Name   string  `json:"name"`
	Score  float64 `json:"score"`
	Reason string  `json:"reason"`
	MCPURL string  `json:"mcpUrl"`
}

type instancesResponse struct {
	Generation string        `json:"generation"`
	Ready      bool          `json:"ready"`
	Stale      bool          `json:"stale"`
	Instances  []instanceDTO `json:"instances"`
}

// instanceDTO deliberately excludes internal URLs and catalog-only metadata.
type instanceDTO struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Priority    int      `json:"priority"`
	Aliases     []string `json:"aliases"`
	MCPURL      string   `json:"mcpUrl"`
}

type healthResponse struct {
	Status string `json:"status"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func handleRoute(w http.ResponseWriter, r *http.Request, runtime Reader, defaultTopK int) {
	request, err := decodeRouteRequest(w, r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request"})
		return
	}
	request.Query = strings.TrimSpace(request.Query)
	if request.Query == "" || request.TopK < 0 || request.TopK > 10 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request"})
		return
	}
	if request.TopK == 0 {
		request.TopK = defaultTopK
	}

	result, err := runtime.Route(r.Context(), request.Query, request.TopK)
	if err != nil {
		if errors.Is(err, ErrNotReady) {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "service unavailable"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal server error"})
		return
	}

	response := routeResponse{
		Generation: result.Generation,
		Stale:      result.Stale,
		Candidates: candidateDTOs(result.Candidates),
	}
	writeJSON(w, http.StatusOK, response)
}

func decodeRouteRequest(w http.ResponseWriter, r *http.Request) (*routeRequest, error) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRouteRequestBytes))
	decoder.DisallowUnknownFields()
	var request *routeRequest
	if err := decoder.Decode(&request); err != nil {
		return nil, err
	}
	if request == nil {
		return nil, errors.New("request must be an object")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, errors.New("request must contain one JSON value")
		}
		return nil, err
	}
	return request, nil
}

func handleInstances(w http.ResponseWriter, runtime Reader) {
	view := runtime.View()
	writeJSON(w, http.StatusOK, instancesResponse{
		Generation: view.Generation,
		Ready:      view.Ready,
		Stale:      view.Stale,
		Instances:  instanceDTOs(view.Instances),
	})
}

func candidateDTOs(candidates []model.Candidate) []candidateDTO {
	result := make([]candidateDTO, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, candidateDTO{
			Name: candidate.Name, Score: candidate.Score, Reason: candidate.Reason, MCPURL: candidate.MCPURL,
		})
	}
	return result
}

func instanceDTOs(instances []model.Instance) []instanceDTO {
	enabled := make([]model.Instance, 0, len(instances))
	for _, instance := range instances {
		if instance.Enabled {
			enabled = append(enabled, instance)
		}
	}
	sort.Slice(enabled, func(i, j int) bool { return enabled[i].Name < enabled[j].Name })
	result := make([]instanceDTO, 0, len(enabled))
	for _, instance := range enabled {
		result = append(result, instanceDTO{
			Name:        instance.Name,
			Title:       instance.Title,
			Description: instance.Description,
			Priority:    instance.Priority,
			Aliases:     append([]string{}, instance.Aliases...),
			MCPURL:      instance.PublicMCPURL,
		})
	}
	return result
}

func methodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
