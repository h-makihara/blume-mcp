# Dispatcher HTTP API Design

**Date:** 2026-09-04

**Status:** Approved for implementation planning

## Scope

This design covers the first delivery slice of Task 6 in
`architecture/blume-mcp-platform-implementation-guide.md`. It exposes the
already implemented catalog, fetcher, in-memory index, and deterministic router
through these HTTP endpoints:

- `POST /v1/route`
- `GET /v1/instances`
- `GET /healthz`
- `GET /readyz`

The aggregate MCP endpoint, downstream MCP client, manual refresh endpoint, and
Prometheus metrics remain in the next Task 6 slice.

## Design Goals

- A request observes one internally consistent catalog, index, and router
  generation.
- Internal cluster endpoints are never returned by the public HTTP API.
- Catalog or document refresh failures preserve the last usable generation and
  expose stale state.
- The implementation uses the Go standard library and narrow interfaces rather
  than introducing a web framework.
- HTTP input is bounded and validated before it reaches the router.

## Endpoint URL Separation

`model.Instance` gains `PublicMCPURL` in addition to the existing `MCPURL`.

- `MCPURL` is the internal cluster URL used only by the future downstream MCP
  client.
- `PublicMCPURL` comes from the Backstage annotation
  `blume-mcp.openai.example/public-mcp-url` and is safe to return to clients.

The catalog client requires both values for an enabled instance. The internal
URL continues to use the existing SSRF-oriented cluster allowlist validation.
The public URL must be an absolute HTTPS URL with no user information, query,
or fragment, a non-empty hostname, and the exact `/mcp` path. It is
display-only and is never accepted as a fetch or proxy target.

Router candidates continue to use the existing JSON field name `mcpUrl`, but
the value is populated from `PublicMCPURL`. `/v1/instances` also returns only
the public URL.

## Runtime Snapshot

The server reads an immutable runtime snapshot containing:

- the catalog instances;
- the router built for those instances and the current index;
- the document generation and publication time;
- `ready` and `stale` state.

The current snapshot is held behind an atomic pointer. Slices are copied before
publication and are not mutated afterward. HTTP handlers load the pointer once
per request, so a request cannot combine instances from one refresh with a
router or generation from another.

A refresh constructs the next state off to the side in this order:

1. discover and validate catalog instances;
2. fetch documents while retaining previous successful documents according to
   the existing fetcher contract;
3. allocate a new in-memory section index and populate it without mutating the
   index referenced by the current snapshot;
4. construct a router over that new index with the configured thresholds;
5. atomically publish the complete runtime snapshot.

No partially built state is published. When catalog discovery fails and a
usable snapshot already exists, the same instances, index, and router remain
available and a copied snapshot is published with `stale=true`. Before any
usable generation exists, refresh failure leaves `ready=false`.

## HTTP Contracts

All JSON responses use `Content-Type: application/json`. Error responses have
the stable shape `{"error":"<message>"}` and do not contain internal URLs,
tokens, response bodies, or wrapped transport details.

### `POST /v1/route`

Request:

```json
{
  "query": "Agent authentication",
  "topK": 3
}
```

`query` is required after whitespace trimming. `topK` is optional; zero or an
omitted value uses `ROUTER_TOP_K`, whose default is 3. Negative values and
values greater than 10 are rejected. The request body is limited to 64 KiB,
unknown JSON fields are rejected, and exactly one JSON object is accepted.

Success response:

```json
{
  "generation": "2026-09-04T12:00:00Z/42",
  "stale": false,
  "candidates": [
    {
      "name": "agent",
      "score": 3.5,
      "reason": "name, llms sections",
      "mcpUrl": "https://agent.int.mcp.example.com/mcp"
    }
  ]
}
```

Candidate scores are raw deterministic router scores; the API does not imply a
zero-to-one probability. No match is a successful HTTP 200 response with an
empty `candidates` array. Invalid input returns HTTP 400. A router failure
returns HTTP 500 with a generic error. If no usable runtime snapshot exists,
the endpoint returns HTTP 503.

### `GET /v1/instances`

The response contains the current generation, `ready`, `stale`, and a stable
name-sorted array of enabled instances. Each instance exposes `name`, `title`,
`description`, `priority`, `aliases`, and `mcpUrl`, where `mcpUrl` is always the
public URL. Owner, environment, internal LLMS URL, and internal MCP URL are not
returned in this first API contract.

The endpoint returns HTTP 200 before readiness as well, using generation `""`
and an empty instance array when no catalog snapshot has been published.

### Health and Readiness

`GET /healthz` returns HTTP 200 with `{"status":"ok"}` whenever the process can
serve requests. It does not perform network calls.

`GET /readyz` returns HTTP 200 with `{"status":"ready"}` only after an indexed
runtime snapshot has been published. Before that it returns HTTP 503 with
`{"status":"not_ready"}`. A later refresh failure does not make an already
usable snapshot unready; it makes the snapshot stale.

Unsupported methods return HTTP 405. Unknown paths return HTTP 404 through the
standard `http.ServeMux` behavior.

## Configuration and Process Wiring

Configuration gains:

- `HTTP_ADDR`, default `:8080`;
- `ROUTER_TOP_K`, default `3`, valid range 1 through 10;
- `ROUTER_MIN_SCORE`, default `0.20`, non-negative;
- `ROUTER_AMBIGUITY_DELTA`, default `0.05`, non-negative.

The dispatcher process performs an initial catalog discovery followed by a
document refresh, then starts the HTTP server. A successful catalog refresh
immediately performs a document refresh for the discovered instance set before
publishing it. An LLMS interval tick refreshes documents for the last
successfully discovered instance set without another catalog request. Server
shutdown is tied to the signal context and uses a bounded graceful shutdown.
Both refresh paths share one serialization lock so ticker events cannot build
and publish overlapping generations.

## Testing

Catalog tests verify that internal and public URLs are parsed separately, that
invalid public URLs are rejected, and that public URLs never become fetch
targets.

Runtime tests verify atomic publication, initial failure, stale last-known-good
behavior, deterministic instance ordering, and concurrent route/read/refresh
access under the race detector.

HTTP tests use `httptest` and cover:

- valid routing and public URL output;
- default and explicit `topK`;
- empty candidates;
- malformed, oversized, trailing, and unknown-field JSON;
- invalid `query` and `topK`;
- not-ready and stale responses;
- instances output without internal URLs;
- health, readiness, and method handling;
- canceled request propagation.

Final verification runs formatting checks, `go test -count=1 -race ./...`,
`go vet ./...`, and `git diff --check` from `dispatcher/`.

## Deferred Work

The following remain for the second Task 6 slice:

- `POST /-/refresh` and administrator authentication;
- `GET /metrics` and structured request metrics;
- Streamable HTTP `POST /mcp`;
- downstream MCP initialize and tool calls;
- the aggregate tools `list_mcp_servers`, `route_query`, `search`, and
  `get_page`;
- two-candidate bounded parallel fan-out and downstream timeout mapping.
