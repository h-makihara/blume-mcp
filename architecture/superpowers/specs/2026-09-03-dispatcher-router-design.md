# Dispatcher Router Design

## Scope

This design completes Task 5 of `architecture/blume-mcp-platform-implementation-guide.md`: deterministic local routing over the Task 4 catalog and `llms.txt` snapshots. HTTP and MCP exposure remain Task 6.

## Data model

`model.Instance` gains `Description`, populated from Backstage `metadata.description`. `model.Candidate` is:

```go
type Candidate struct {
	Name   string
	Score  float64
	Reason string
	MCPURL string
}
```

The existing `index.MemoryIndex` remains responsible only for section parsing and BM25 scoring. Router-specific metadata scoring stays in `internal/router`.

## Router API

The router depends on this narrow interface:

```go
type Searcher interface {
	Search(context.Context, string, int) ([]model.Match, error)
}
```

`router.New(searcher, instances, minScore, ambiguityDelta)` creates a router and copies the instance slice. The initial implementation does not add an update API; later runtime wiring may construct a new router when the catalog snapshot changes.

`Route(ctx, query, topK) ([]model.Candidate, error)` rejects canceled contexts and returns an empty result for blank queries or non-positive `topK`.

## Normalization and scoring

Queries and instance metadata use Unicode NFKC normalization, lowercase conversion, and whitespace normalization. NFKC uses `golang.org/x/text/unicode/norm`; no custom Unicode table is introduced.

Each instance receives these deterministic boosts after normalization:

| Field | Exact | Query is substring |
|---|---:|---:|
| name | 3.0 | 1.5 |
| title | 2.5 | 1.25 |
| alias | 3.0 | 1.5 |
| description | 2.0 | 0.5 |

At most one boost is applied per field; aliases use the highest matching alias boost. Empty query or field values never match. Section relevance comes from the existing BM25 index. The router requests all section matches, groups them by instance, sorts each group by score descending, and adds at most the three highest section scores per instance.

Candidates below `minScore` are removed. Candidates sort by score descending. Priority is used only when scores are exactly equal and therefore cannot reverse relevance. Name ascending is the final tie-breaker.

The default thresholds are `minScore=0.20` and `ambiguityDelta=0.05`. Results normally obey `topK`; when `topK` is one and the two highest scores differ by less than `ambiguityDelta`, both are returned.

The reason string lists contributing signal names in this fixed order: `name`, `title`, `alias`, `description`, `llms sections`. It never includes document bodies, internal URLs, or tokens.

## Testing and performance

Tests cover English metadata, Japanese aliases, NFKC equivalence, ambiguous queries, below-threshold results, section-score aggregation, deterministic ordering, cancellation, and priority not reversing unequal relevance.

A benchmark builds 100 instances and 10,000 sections and calls `Route`. The target is less than 50 ms per operation on the development machine; the benchmark reports time without embedding a flaky wall-clock assertion in ordinary unit tests.

Verification runs:

```bash
cd dispatcher
go test -count=1 -race ./internal/index ./internal/router
go test ./internal/router -bench=. -benchmem
go vet ./...
```

## Excluded work

Vector databases, embeddings, LLM classification, HTTP handlers, MCP tools, live catalog update wiring, and persistence are outside Task 5.
