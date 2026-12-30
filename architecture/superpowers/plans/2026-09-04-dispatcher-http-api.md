# Dispatcher HTTP API Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Expose the catalog-backed deterministic Router through safe, generation-consistent route, instance, health, and readiness HTTP endpoints.

**Architecture:** Build every catalog/document/index/router generation off to the side and publish it as one immutable runtime snapshot through `atomic.Pointer`. Serve the snapshot with the Go standard library `net/http`; public responses contain only the catalog's validated public MCP URL, never internal cluster endpoints.

**Tech Stack:** Go 1.20, `net/http`, `httptest`, `sync/atomic`, existing dispatcher catalog/fetcher/index/router packages

**Spec:** `architecture/superpowers/specs/2026-09-04-dispatcher-http-api-design.md`

## Global Constraints

- Keep internal `MCPURL` for later downstream calls and return only `PublicMCPURL` through HTTP.
- Public MCP URLs must be absolute HTTPS URLs with no user information, query, or fragment, a non-empty hostname, and exact `/mcp` path.
- Requests must observe one immutable catalog/index/router generation.
- Preserve the last usable generation and mark it stale when catalog refresh fails.
- Use only the Go standard library; do not add an HTTP framework.
- Limit route request bodies to 64 KiB and reject unknown or trailing JSON.
- `ROUTER_TOP_K` defaults to 3 and must be from 1 through 10.
- `ROUTER_MIN_SCORE` defaults to 0.20 and `ROUTER_AMBIGUITY_DELTA` defaults to 0.05; both must be non-negative.
- Do not expose `/-/refresh`, `/metrics`, `/mcp`, or downstream MCP calls in this slice.

---

### Task 1: Separate public and internal MCP URLs

**Files:**
- Modify: `dispatcher/internal/model/model.go`
- Modify: `dispatcher/internal/catalog/client.go`
- Modify: `dispatcher/internal/catalog/client_test.go`
- Modify: `dispatcher/internal/router/router.go`
- Modify: `dispatcher/internal/router/router_test.go`
- Modify: `dispatcher/testdata/catalog.json`

**Interfaces:**
- Consumes: Backstage annotations `mcp-url` and `public-mcp-url`.
- Produces: `model.Instance.PublicMCPURL string`; Router candidates whose `MCPURL` value is the public URL.

- [ ] **Step 1: Add failing catalog and Router tests**

Add `AnnotationPublicMCPURL`, put a valid public URL in the catalog fixture, and assert separation:

```go
if got[0].MCPURL != "http://blume-agent.blume-mcp-int.svc.cluster.local/mcp" {
	t.Fatalf("internal MCP URL = %q", got[0].MCPURL)
}
if got[0].PublicMCPURL != "https://agent.int.mcp.example.com/mcp" {
	t.Fatalf("public MCP URL = %q", got[0].PublicMCPURL)
}
```

Add table cases rejecting `http://public.example/mcp`, user information,
fragments, missing hosts, and paths other than `/mcp`. Update a Router test to
set both URLs and require `Candidate.MCPURL == Instance.PublicMCPURL`.

- [ ] **Step 2: Run focused tests and verify RED**

Run:

```bash
cd dispatcher
GOCACHE=/tmp/blume-http-go-cache go test -count=1 ./internal/catalog ./internal/router
```

Expected: compile failure because `PublicMCPURL` and the public annotation are not defined.

- [ ] **Step 3: Implement URL separation**

Add the model field:

```go
PublicMCPURL string
```

Parse the annotation independently and validate it with a dedicated helper:

```go
func validPublicMCPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil &&
		u.Hostname() != "" && u.Fragment == "" && u.RawQuery == "" &&
		u.Path == "/mcp"
}
```

Require the public URL in `parseComponent`. Populate candidates from
`instance.PublicMCPURL`, leaving `instance.MCPURL` unchanged for later proxying.

- [ ] **Step 4: Run focused race tests**

Run:

```bash
cd dispatcher
gofmt -w internal/model/model.go internal/catalog/client.go internal/catalog/client_test.go internal/router/router.go internal/router/router_test.go
GOCACHE=/tmp/blume-http-go-cache go test -count=1 -race ./internal/catalog ./internal/router
```

Expected: PASS.

- [ ] **Step 5: Commit Task 1**

```bash
git add dispatcher/internal/model/model.go dispatcher/internal/catalog/client.go dispatcher/internal/catalog/client_test.go dispatcher/internal/router/router.go dispatcher/internal/router/router_test.go dispatcher/testdata/catalog.json
git commit -m "feat(dispatcher): separate public MCP URLs"
```

### Task 2: Add HTTP and Router configuration

**Files:**
- Modify: `dispatcher/internal/config/config.go`
- Create: `dispatcher/internal/config/config_test.go`

**Interfaces:**
- Consumes: `HTTP_ADDR`, `ROUTER_TOP_K`, `ROUTER_MIN_SCORE`, and `ROUTER_AMBIGUITY_DELTA` environment variables.
- Produces: `Config.HTTPAddr string`, `RouterTopK int`, `RouterMinScore float64`, and `RouterAmbiguityDelta float64`.

- [ ] **Step 1: Add failing default, environment, and validation tests**

Use `t.Setenv` and assert:

```go
want := Config{
	HTTPAddr:             ":8080",
	RouterTopK:           3,
	RouterMinScore:       0.20,
	RouterAmbiguityDelta: 0.05,
}
```

Add table validation cases for blank `HTTP_ADDR`, topK `0` and `11`, negative
minimum score, and negative ambiguity delta. Assert valid boundary values 1 and
10.

- [ ] **Step 2: Run the config tests and verify RED**

Run:

```bash
cd dispatcher
GOCACHE=/tmp/blume-http-go-cache go test -count=1 ./internal/config
```

Expected: compile failure for the new Config fields.

- [ ] **Step 3: Implement parsing and validation**

Use `os.LookupEnv` so an unset variable keeps its default while an explicitly
present malformed value is represented by an invalid sentinel (`0` for topK,
`-1` for either score) and is rejected by `Validate`. Use `strconv.Atoi` and
`strconv.ParseFloat`; `Validate` remains the single startup failure boundary.
Validation must append field-specific errors:

```go
if c.HTTPAddr == "" {
	errs = append(errs, errors.New("HTTP_ADDR must not be empty"))
}
if c.RouterTopK < 1 || c.RouterTopK > 10 {
	errs = append(errs, errors.New("ROUTER_TOP_K must be between 1 and 10"))
}
```

- [ ] **Step 4: Format and run config race tests**

```bash
cd dispatcher
gofmt -w internal/config/config.go internal/config/config_test.go
GOCACHE=/tmp/blume-http-go-cache go test -count=1 -race ./internal/config
```

Expected: PASS.

- [ ] **Step 5: Commit Task 2**

```bash
git add dispatcher/internal/config/config.go dispatcher/internal/config/config_test.go
git commit -m "feat(dispatcher): configure HTTP routing API"
```

### Task 3: Build and atomically publish runtime generations

**Files:**
- Create: `dispatcher/internal/server/runtime.go`
- Create: `dispatcher/internal/server/runtime_test.go`

**Interfaces:**
- Consumes: catalog discovery, document fetching, `index.MemoryIndex`, and `router.Router`.
- Produces: `Runtime.RefreshCatalog(context.Context) error`, `Runtime.RefreshDocuments(context.Context) error`, `Runtime.Route(context.Context, string, int) (RouteResult, error)`, and `Runtime.View() View`.

- [ ] **Step 1: Define fakes and write failing publication tests**

Use narrow dependencies matching existing implementations:

```go
type Catalog interface {
	Discover(...context.Context) ([]model.Instance, error)
}

type Fetcher interface {
	FetchMultiple(context.Context, []model.Instance) (*model.Snapshot, error)
}
```

Tests must cover initial empty state, successful catalog-to-index publication,
catalog error before readiness, catalog error after readiness preserving the
same generation with `Stale=true`, document refresh using the last catalog,
document refresh error preserving and marking the last generation stale,
name-sorted cloned instances, and a canceled context.

- [ ] **Step 2: Run runtime tests and verify RED**

```bash
cd dispatcher
GOCACHE=/tmp/blume-http-go-cache go test -count=1 ./internal/server -run Runtime
```

Expected: compile failure because the server package and Runtime do not exist.

- [ ] **Step 3: Implement immutable state and serialized refresh**

Define public read models and a private immutable state:

```go
type RouteResult struct {
	Generation string
	Stale      bool
	Candidates []model.Candidate
}

type View struct {
	Generation string
	Ready      bool
	Stale      bool
	Instances  []model.Instance
}

type routeService interface {
	Route(context.Context, string, int) ([]model.Candidate, error)
}

type state struct {
	generation string
	ready      bool
	stale      bool
	instances  []model.Instance
	router     routeService
}
```

`Runtime` owns one `sync.Mutex`, an `atomic.Pointer[state]`, the two dependencies,
the score settings, and the last successfully discovered instance slice. Each
successful build allocates a fresh `index.MemoryIndex`, calls `Replace`, creates
a fresh Router, sorts/copies instances, and publishes only after every step
succeeds. Format a nonzero generation as:

```go
snapshot.LastFetchedAt.UTC().Format(time.RFC3339) + "/" + strconv.FormatInt(snapshot.Generation, 10)
```

`Route` loads state once and returns `ErrNotReady` if it is not usable. Copy
candidates and instances on outward-facing results. Catalog or document
refresh errors after readiness call `markStale`; it must publish a copy rather
than mutate the loaded state.

- [ ] **Step 4: Add concurrent refresh/read race coverage**

Run concurrent loops calling `View`, `Route`, and successful/error refreshes.
The assertion is that every observed ready view has a non-empty generation and
the race detector reports no races.

- [ ] **Step 5: Format and run runtime race tests**

```bash
cd dispatcher
gofmt -w internal/server/runtime.go internal/server/runtime_test.go
GOCACHE=/tmp/blume-http-go-cache go test -count=1 -race ./internal/server -run Runtime
```

Expected: PASS.

- [ ] **Step 6: Commit Task 3**

```bash
git add dispatcher/internal/server/runtime.go dispatcher/internal/server/runtime_test.go
git commit -m "feat(dispatcher): publish atomic routing generations"
```

### Task 4: Expose the HTTP contract

**Files:**
- Create: `dispatcher/internal/server/http.go`
- Create: `dispatcher/internal/server/http_test.go`

**Interfaces:**
- Consumes: a runtime reader with `Route` and `View` methods plus default topK.
- Produces: `server.NewHandler(runtime Reader, defaultTopK int) http.Handler`.

- [ ] **Step 1: Add failing handler contract tests**

Use `httptest.NewRequest` and `httptest.NewRecorder`. Cover valid route,
default topK, empty candidates, not ready, stale response, instances sorted by
name, no serialized internal URLs, health/readiness status, wrong methods, and
canceled request propagation.

Add table cases expecting HTTP 400 for malformed JSON, unknown fields, a second
JSON value, blank query, negative topK, and topK above 10. Send a body larger
than 64 KiB and expect HTTP 400.

- [ ] **Step 2: Run handler tests and verify RED**

```bash
cd dispatcher
GOCACHE=/tmp/blume-http-go-cache go test -count=1 ./internal/server -run HTTP
```

Expected: compile failure because `NewHandler` does not exist.

- [ ] **Step 3: Implement response DTOs and handlers**

Define the Reader boundary:

```go
type Reader interface {
	Route(context.Context, string, int) (RouteResult, error)
	View() View
}

func NewHandler(runtime Reader, defaultTopK int) http.Handler
```

Use a private `http.ServeMux` and explicit method checks. Decode through
`http.MaxBytesReader`, `json.Decoder.DisallowUnknownFields`, then require EOF.
Always initialize array response fields to non-nil empty slices. Map
`ErrNotReady` to 503 and all other route errors to a generic 500 body. Do not
serialize `model.Instance` directly; use a DTO containing only `name`, `title`,
`description`, `priority`, `aliases`, and public `mcpUrl`.

- [ ] **Step 4: Format and run all server race tests**

```bash
cd dispatcher
gofmt -w internal/server/http.go internal/server/http_test.go
GOCACHE=/tmp/blume-http-go-cache go test -count=1 -race ./internal/server
```

Expected: PASS.

- [ ] **Step 5: Commit Task 4**

```bash
git add dispatcher/internal/server/http.go dispatcher/internal/server/http_test.go
git commit -m "feat(dispatcher): expose routing HTTP API"
```

### Task 5: Wire refresh and graceful HTTP serving into main

**Files:**
- Modify: `dispatcher/cmd/dispatcher/main.go`
- Create: `dispatcher/cmd/dispatcher/main_test.go`

**Interfaces:**
- Consumes: validated Config, catalog Client, Fetcher, Runtime, and Handler.
- Produces: an HTTP process with initial refresh, serialized periodic refreshes, and bounded graceful shutdown.

- [ ] **Step 1: Extract and test the process loop**

Move orchestration behind a function that can be tested without calling
`os.Exit`:

```go
func run(ctx context.Context, cfg config.Config, runtime runtimeService, listener net.Listener) error
```

Define `runtimeService` with `RefreshCatalog`, `RefreshDocuments`, `Route`, and
`View`. Tests use a local listener and short positive intervals to assert an
initial catalog refresh, both periodic refresh methods, `/healthz`, and clean
return after context cancellation.

- [ ] **Step 2: Run main tests and verify RED**

```bash
cd dispatcher
GOCACHE=/tmp/blume-http-go-cache go test -count=1 ./cmd/dispatcher
```

Expected: compile failure because the testable `run` function does not exist.

- [ ] **Step 3: Implement process wiring**

In `main`, load the token file, build catalog/fetcher/runtime, create a TCP
listener using `cfg.HTTPAddr`, and call `run` with a signal context listening for
`os.Interrupt` and `syscall.SIGTERM`.

`run` performs `RefreshCatalog` before serving, logs a sanitized refresh error
without preventing startup, starts `http.Server.Serve`, and handles both
refresh tickers in its select loop. On cancellation, call `Shutdown` with a
fresh 10-second context. Treat `http.ErrServerClosed` as success.

- [ ] **Step 4: Format and run main and server race tests**

```bash
cd dispatcher
gofmt -w cmd/dispatcher/main.go cmd/dispatcher/main_test.go
GOCACHE=/tmp/blume-http-go-cache go test -count=1 -race ./cmd/dispatcher ./internal/server
```

Expected: PASS.

- [ ] **Step 5: Commit Task 5**

```bash
git add dispatcher/cmd/dispatcher/main.go dispatcher/cmd/dispatcher/main_test.go
git commit -m "feat(dispatcher): serve routing API"
```

### Task 6: Final verification and review

**Files:**
- Verify: all files under `dispatcher/`
- Review: all changes after commit `dfaf0e7`

**Interfaces:**
- Consumes: Tasks 1 through 5.
- Produces: a reviewed, race-tested Task 6 HTTP slice ready for integration.

- [ ] **Step 1: Run formatting, race tests, vet, and diff checks**

```bash
cd dispatcher
test -z "$(gofmt -l .)"
GOCACHE=/tmp/blume-http-go-cache go test -count=1 -race ./...
GOCACHE=/tmp/blume-http-go-cache go vet ./...
cd ..
git diff --check dfaf0e7..HEAD
```

Expected: all commands exit 0.

- [ ] **Step 2: Review scope and security boundaries**

```bash
git diff --stat dfaf0e7..HEAD
git diff dfaf0e7..HEAD -- dispatcher
```

Confirm that no handler serializes internal `MCPURL` or `LLMSURL`, old runtime
snapshots never share a mutated index, errors do not include transport details,
and no deferred endpoint is exposed.

- [ ] **Step 3: Request independent code review**

Review `dfaf0e7..HEAD` against the design spec. Fix Critical and Important
findings, rerun Step 1, and record any non-blocking Minor notes.
