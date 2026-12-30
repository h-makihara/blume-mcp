# Dispatcher Router Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Complete Task 5 with deterministic metadata and BM25 routing, ambiguity handling, and a representative benchmark.

**Architecture:** Keep `index.MemoryIndex` responsible for Markdown section BM25 and add a small `router.Router` that combines its matches with immutable catalog metadata. Router normalization and scoring are deterministic; priority is only a true tie-breaker.

**Tech Stack:** Go 1.20, standard library, `golang.org/x/text/unicode/norm` v0.14.0.

**Spec:** `architecture/superpowers/specs/2026-09-03-dispatcher-router-design.md`

## Global Constraints

- Preserve the existing `index.Search(context.Context, string, int) ([]model.Match, error)` API.
- Default thresholds are `minScore=0.20` and `ambiguityDelta=0.05`.
- Use NFKC, lowercase, and whitespace normalization.
- Aggregate at most the three highest BM25 section scores per instance.
- Priority may order exactly equal scores but must never alter the score.
- Use only `golang.org/x/text/unicode/norm` as a new dependency.
- Do not add HTTP, MCP, persistence, embeddings, or live catalog-update wiring.

---

### Task 1: Complete routing data models

**Files:**
- Modify: `dispatcher/internal/model/model.go`
- Modify: `dispatcher/internal/catalog/client.go`
- Modify: `dispatcher/internal/catalog/client_test.go`

**Interfaces:**
- Consumes: Backstage `metadata.description`.
- Produces: `Instance.Description` and `model.Candidate` for Router.

- [ ] **Step 1: Add a failing catalog description assertion**

Add `metadata.description` to the existing valid Component fixture and assert:

```go
if got.Description != "Agent documentation" {
	t.Fatalf("Description = %q, want Agent documentation", got.Description)
}
```

- [ ] **Step 2: Run the focused test and confirm RED**

Run:

```bash
cd dispatcher
GOCACHE=/tmp/blume-mcp-go-cache go test -count=1 ./internal/catalog
```

Expected: compile failure because `model.Instance` has no `Description` field.

- [ ] **Step 3: Add the model fields and catalog mapping**

Add to `model.Instance`:

```go
Description string
```

Add:

```go
type Candidate struct {
	Name   string
	Score  float64
	Reason string
	MCPURL string
}
```

In `parseComponent`, read `metadata["description"]` as a string and set `Description` in the returned instance.

- [ ] **Step 4: Verify GREEN**

Run:

```bash
cd dispatcher
gofmt -w internal/model/model.go internal/catalog/client.go internal/catalog/client_test.go
GOCACHE=/tmp/blume-mcp-go-cache go test -count=1 -race ./internal/catalog ./internal/model
```

- [ ] **Step 5: Commit only Task 1 files**

```bash
git add dispatcher/internal/model/model.go dispatcher/internal/catalog/client.go dispatcher/internal/catalog/client_test.go
git commit -m "feat(dispatcher): add router candidate metadata"
```

### Task 2: Specify Router behavior with tests

**Files:**
- Create: `dispatcher/internal/router/router_test.go`

**Interfaces:**
- Consumes: `model.Instance`, `model.Match`, and `Searcher.Search`.
- Produces: executable expectations for `New` and `Route`.

- [ ] **Step 1: Create the fake Searcher and core routing tests**

Use this test-local fake:

```go
type fakeSearcher struct {
	matches []model.Match
	err     error
}

func (f fakeSearcher) Search(context.Context, string, int) ([]model.Match, error) {
	return append([]model.Match(nil), f.matches...), f.err
}
```

Add table-driven tests proving:

```go
instances := []model.Instance{
	{Name: "agent", Title: "Agent", Description: "Authentication guide", MCPURL: "https://agent.example/mcp", Aliases: []string{"エージェント"}},
	{Name: "server", Title: "Server", Description: "Runtime server", MCPURL: "https://server.example/mcp"},
}
```

- `Route(ctx, "agent", 3)` ranks `agent` first by exact name.
- `Route(ctx, "エージェント", 3)` ranks `agent` first by exact alias.
- Full-width `ＡＧＥＮＴ` normalizes to the same exact name score as `agent`.
- A searcher match for `agent` contributes `llms sections` to its reason.
- A query with every score below `0.20` returns an empty slice.
- Blank query, non-positive topK, and canceled context follow the error contract.

- [ ] **Step 2: Add ambiguity and aggregation expectations**

Use equal metadata and section matches to verify:

```go
got, err := New(searcher, instances, 0.20, 0.05).Route(ctx, "shared", 1)
```

returns two candidates when the top score gap is less than `0.05`. Add four matches for one instance and assert only its three highest section scores are included.

- [ ] **Step 3: Run tests and confirm RED**

Run:

```bash
cd dispatcher
GOCACHE=/tmp/blume-mcp-go-cache go test -count=1 ./internal/router
```

Expected: compile failure because package `internal/router` has no implementation.

### Task 3: Implement deterministic Router

**Files:**
- Create: `dispatcher/internal/router/router.go`
- Modify: `dispatcher/go.mod`
- Create or modify: `dispatcher/go.sum`

**Interfaces:**
- Consumes: immutable instance slice and `Searcher`.
- Produces: `New(Searcher, []model.Instance, float64, float64) *Router` and `Route(context.Context, string, int) ([]model.Candidate, error)`.

- [ ] **Step 1: Add the Unicode dependency**

Run:

```bash
cd dispatcher
go get golang.org/x/text@v0.14.0
```

- [ ] **Step 2: Implement normalization and metadata scoring**

Use:

```go
func normalize(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(value))), " ")
}
```

Apply one exact or substring boost per field using the table from the spec. Alias scoring uses only the best matching alias. Record signal names once in the order `name`, `title`, `alias`, `description`, `llms sections`.

- [ ] **Step 3: Implement section aggregation and result ordering**

Call `Search(ctx, normalizedQuery, int(^uint(0)>>1))`, group matches by `InstanceName`, sort each group descending, and add its first three scores. Build candidates for known instances only.

Sort candidates by:

```go
if a.Score != b.Score {
	return a.Score > b.Score
}
if priorities[a.Name] != priorities[b.Name] {
	return priorities[a.Name] > priorities[b.Name]
}
return a.Name < b.Name
```

Filter below `minScore`, truncate to `topK`, except return the top two when `topK == 1`, two candidates exist, and `top.Score-second.Score < ambiguityDelta`.

- [ ] **Step 4: Run Router tests and confirm GREEN**

Run:

```bash
cd dispatcher
gofmt -w internal/router/router.go internal/router/router_test.go
GOCACHE=/tmp/blume-mcp-go-cache go test -count=1 -race ./internal/router
```

### Task 4: Lock priority semantics

**Files:**
- Modify: `dispatcher/internal/router/router_test.go`
- Modify: `dispatcher/internal/router/router.go`

**Interfaces:**
- Consumes: Router scoring and ordering.
- Produces: regression coverage that priority cannot reverse relevance.

- [ ] **Step 1: Add the priority tests**

Add two cases:

```go
// Unequal scores: low-priority relevant instance must remain first.
// Exactly equal scores: higher-priority instance must be first.
```

Assert both complete candidate orders.

- [ ] **Step 2: Run focused tests**

```bash
cd dispatcher
GOCACHE=/tmp/blume-mcp-go-cache go test -count=1 -race ./internal/router -run Priority
```

Expected: GREEN if Task 3 ordering is correct; otherwise make only the minimal comparator correction and rerun.

### Task 5: Add the representative benchmark

**Files:**
- Modify: `dispatcher/internal/router/router_test.go`

**Interfaces:**
- Consumes: complete Router and MemoryIndex.
- Produces: `BenchmarkRoute100Instances10000Sections`.

- [ ] **Step 1: Build the fixture outside the timed loop**

Create 100 instances and one `model.Document` per instance containing 100 Markdown sections, for 10,000 total sections. Replace the MemoryIndex once before `b.ResetTimer()`.

- [ ] **Step 2: Benchmark only Route**

```go
func BenchmarkRoute100Instances10000Sections(b *testing.B) {
	// Build instances, documents, index, and router here.
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Route(context.Background(), "shared routing topic", 3); err != nil {
			b.Fatal(err)
		}
	}
}
```

Run:

```bash
cd dispatcher
GOCACHE=/tmp/blume-mcp-go-cache go test ./internal/router -run '^$' -bench=BenchmarkRoute100Instances10000Sections -benchmem -benchtime=3s
```

Record the measured `ns/op`. Do not add a flaky timing assertion; report whether the development machine meets the 50 ms target.

### Task 6: Final verification

**Files:**
- Verify: `dispatcher/internal/index/*`
- Verify: `dispatcher/internal/router/*`
- Verify: `dispatcher/internal/model/model.go`
- Verify: `dispatcher/internal/catalog/*`

**Interfaces:**
- Consumes: all Task 5 changes.
- Produces: reviewable, race-clean implementation evidence.

- [ ] **Step 1: Run formatting and correctness checks**

```bash
cd dispatcher
test -z "$(gofmt -l internal/index internal/router internal/model internal/catalog)"
GOCACHE=/tmp/blume-mcp-go-cache go test -count=1 -race ./internal/index ./internal/router ./internal/model ./internal/catalog
GOCACHE=/tmp/blume-mcp-go-cache go vet ./...
git diff --check
```

- [ ] **Step 2: Run the benchmark once more**

```bash
cd dispatcher
GOCACHE=/tmp/blume-mcp-go-cache go test ./internal/router -run '^$' -bench=BenchmarkRoute100Instances10000Sections -benchmem -benchtime=3s
```

- [ ] **Step 3: Review only Task 5 changes**

```bash
git diff -- dispatcher/go.mod dispatcher/go.sum dispatcher/internal/index dispatcher/internal/router dispatcher/internal/model/model.go dispatcher/internal/catalog/client.go dispatcher/internal/catalog/client_test.go
```

- [ ] **Step 4: Commit Task 5 implementation files**

```bash
git add dispatcher/go.mod dispatcher/go.sum dispatcher/internal/index dispatcher/internal/router dispatcher/internal/model/model.go dispatcher/internal/catalog/client.go dispatcher/internal/catalog/client_test.go
git commit -m "feat(dispatcher): add deterministic local routing"
```
