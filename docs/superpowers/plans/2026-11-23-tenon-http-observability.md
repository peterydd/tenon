# Tenon HTTP and Observability Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a production-oriented Gin HTTP transport with consistent errors and health endpoints, Prometheus HTTP metrics, and explicit OpenTelemetry tracing with OTLP export.

**Architecture:** `transport/gin` owns Gin-specific server and middleware behavior. `observability/prometheus` owns collectors without depending on Gin, while the Gin metrics middleware records through that package. `observability/otel` owns SDK/provider lifecycle and never relies on a hidden dependency injection container; transport wiring receives tracer providers and propagators explicitly.

**Tech Stack:** Go 1.26+, Gin, gin-contrib/cors, Prometheus client_golang, OpenTelemetry SDK/OTLP gRPC exporter, OpenTelemetry Gin instrumentation, standard `net/http` and `log/slog`.

**Spec:** [Tenon framework design](../specs/2026-11-23-tenon-design.md), especially sections 5, 11-15.

## Global Constraints

- Keep module path `github.com/peterydd/tenon` and support Go `1.26.x` and `1.27.x`.
- Use route templates such as `/users/:id` for metric labels; never label metrics with raw request paths.
- Never log request or response bodies by default.
- Every response error contains a request ID and never exposes an internal cause, stack, SQL, or filesystem path.
- `/livez` checks only process responsiveness; `/readyz` executes the registered readiness dependencies.
- OpenTelemetry uses W3C Trace Context and OTLP; provider and propagator dependencies remain explicit.
- `observability.required=false` logs exporter initialization failure and returns a no-op provider; `true` returns the initialization error.
- All public APIs receive GoDoc. New behavior follows red-green-refactor and each task ends with Race tests and Vet.

## File Map

| File | Responsibility |
|---|---|
| `transport/gin/server.go` | Listener ownership, HTTP server lifecycle, configured timeouts |
| `transport/gin/server_test.go` | Real listener serving and graceful shutdown tests |
| `transport/gin/problem.go` | RFC 9457-like response model and safe error mapping |
| `transport/gin/problem_test.go` | Application/internal error response tests |
| `transport/gin/request_id.go` | Request ID generation, propagation, header and logging context |
| `transport/gin/recovery.go` | Panic recovery, stack logging, safe 500 response |
| `transport/gin/access_log.go` | Contextual access log after request completion |
| `transport/gin/cors.go` | Validated CORS configuration adapter |
| `transport/gin/middleware_test.go` | Request ID, panic, logging, trace correlation and CORS tests |
| `transport/gin/health.go` | `/livez` and `/readyz` route registration |
| `transport/gin/health_test.go` | Healthy, dependency failure and shutdown response tests |
| `observability/prometheus/http.go` | Private registry, runtime collectors, HTTP metric instruments |
| `observability/prometheus/http_test.go` | Metric names, labels, route cardinality and handler tests |
| `transport/gin/metrics.go` | Gin timing and in-flight middleware using `HTTPMetrics` |
| `observability/otel/provider.go` | SDK resource, tracer provider, propagator and lifecycle |
| `observability/otel/provider_test.go` | In-memory export, required/degraded behavior and shutdown tests |
| `transport/gin/tracing.go` | otelgin middleware and Trace ID logging correlation |
| `examples/http/main.go` | Explicit complete wiring example |
| `README.md` | HTTP/observability package documentation and example command |

---

### Task 1: Gin-Compatible HTTP Server Lifecycle

**Files:**
- Modify: `go.mod`, `go.sum`
- Create: `transport/gin/server.go`
- Test: `transport/gin/server_test.go`

**Interfaces:**
- Consumes: `http.Handler`, standard `net/http`, `net.Listener`, and Tenon's `app.Component`/`app.Runner` contracts.
- Produces: `gintransport.ServerConfig`, `gintransport.NewServer(http.Handler, ServerConfig) (*Server, error)`, `Name`, `Start`, `Run`, `Stop`, and `Addr`.

- [ ] **Step 1: Add Gin and CORS dependencies**

Run:

```bash
go get github.com/gin-gonic/gin@latest
go get github.com/gin-contrib/cors@latest
```

- [ ] **Step 2: Write failing real-listener tests**

Tests construct `gin.New()` with `GET /ping`, create a server at `127.0.0.1:0`, call `Start`, run `Run` in a goroutine, issue `http.Get("http://"+server.Addr()+"/ping")`, assert `200` and body `pong`, call `Stop` with a one-second context, and assert `Run` returns nil. Separate table tests reject an empty address and negative read/write/read-header/idle timeouts; a test verifies `Run` before `Start` returns an error.

- [ ] **Step 3: Verify RED**

Run: `go test ./transport/gin -run 'TestServer' -count=1`

Expected: compilation fails because the server API is absent.

- [ ] **Step 4: Implement the server**

Use this public shape:

```go
type ServerConfig struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
}

func NewServer(handler http.Handler, cfg ServerConfig) (*Server, error)
func (s *Server) Name() string
func (s *Server) Start(context.Context) error
func (s *Server) Run(context.Context) error
func (s *Server) Stop(context.Context) error
func (s *Server) Addr() string
```

`Start` owns `net.Listen`; `Run` calls `http.Server.Serve` and normalizes `http.ErrServerClosed` to nil; `Stop` calls `Shutdown`. Guard listener state with a mutex and do not launch the serving goroutine from `Start`.

- [ ] **Step 5: Verify and commit**

Run `go test -race ./transport/gin -count=1`, `go test -race ./...`, and `go vet ./...`.

Commit: `git commit -m "feat(http): add server lifecycle"`

---

### Task 2: Request Contract and Default Middleware

**Files:**
- Create: `transport/gin/problem.go`
- Create: `transport/gin/request_id.go`
- Create: `transport/gin/recovery.go`
- Create: `transport/gin/access_log.go`
- Create: `transport/gin/cors.go`
- Test: `transport/gin/problem_test.go`
- Test: `transport/gin/middleware_test.go`

**Interfaces:**
- Consumes: `apperr.Error`, `logging.FromContext`, Gin middleware APIs, and `slog.Logger`.
- Produces: `Problem`, `Abort(*gin.Context, error)`, `ErrorHandler()`, `RequestID()`, `Recovery(*slog.Logger)`, `AccessLog(*slog.Logger)`, `CORSConfig`, and `CORS(CORSConfig) (gin.HandlerFunc, error)`.

- [ ] **Step 1: Write failing problem-response tests**

Create a Gin test router with `RequestID()` and `ErrorHandler()`. A handler calls `Abort` with `apperr.New("validation_error", 400, "Request validation failed", "email is required")`; assert status `400` and JSON fields `type`, `title`, `status`, `detail`, `request_id`. A second handler aborts with `errors.New("database password=private")`; assert status `500`, type `internal_error`, and that neither the cause nor `private` occurs in the body.

- [ ] **Step 2: Write failing middleware tests**

Tests assert that an incoming `X-Request-ID` is preserved in response and request context, an absent ID produces 32 lowercase hexadecimal characters, a panic returns safe JSON `500` while the logger receives a stack, access logs contain method/route/status/request_id, and CORS rejects an empty allow-origin list but emits the configured origin header for an allowed preflight request.

- [ ] **Step 3: Verify RED**

Run: `go test ./transport/gin -run 'TestProblem|TestRequestID|TestRecovery|TestAccessLog|TestCORS' -count=1`

- [ ] **Step 4: Implement the safe response contract**

Use:

```go
type Problem struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Detail    string `json:"detail,omitempty"`
	RequestID string `json:"request_id"`
}
```

`Abort` attaches an error with `c.Error` and stops handlers. `ErrorHandler` writes only when the response is not already written. Application errors use safe fields; all other errors map to `internal_error`, status 500, title `Internal Server Error`, detail `An unexpected error occurred`.

- [ ] **Step 5: Implement middleware**

`RequestID` trusts a non-empty incoming `X-Request-ID`, otherwise reads 16 random bytes with `crypto/rand`, hex encodes them, sets the response header, a Gin key named `request_id`, and `logging.WithRequestID` on the request context. `Recovery` uses `runtime/debug.Stack`, logs with the enriched request logger, and writes the same internal problem. `AccessLog` records method, `c.FullPath()` (or `unmatched`), status, duration, and client IP after `c.Next`. `CORS` validates non-empty origins and delegates to `gin-contrib/cors`.

- [ ] **Step 6: Verify and commit**

Run package Race tests, all Race tests, and Vet.

Commit: `git commit -m "feat(http): add default middleware and errors"`

---

### Task 3: Health Endpoints

**Files:**
- Create: `transport/gin/health.go`
- Test: `transport/gin/health_test.go`

**Interfaces:**
- Consumes: `*health.Registry`.
- Produces: `RegisterHealthRoutes(router gin.IRoutes, registry *health.Registry) error`.

- [ ] **Step 1: Write failing endpoint tests**

Assert `/livez` returns `200 {"status":"up"}` even after `BeginShutdown`; `/readyz` returns `200` when checks pass, `503` with each named result when a dependency fails, and `503` after shutdown begins. Returned dependency errors must not appear in JSON.

- [ ] **Step 2: Verify RED**

Run: `go test ./transport/gin -run TestHealth -count=1`

- [ ] **Step 3: Implement routes**

Serialize status and check statuses only. Map `health.StatusUp` to `200` and down readiness to `503`. Reject a nil registry by panic only at explicit application wiring time is not allowed; make `RegisterHealthRoutes` return an error for nil router or registry.

- [ ] **Step 4: Verify and commit**

Run package Race tests, all Race tests, and Vet.

Commit: `git commit -m "feat(http): add health endpoints"`

---

### Task 4: Prometheus HTTP Metrics

**Files:**
- Modify: `go.mod`, `go.sum`
- Create: `observability/prometheus/http.go`
- Test: `observability/prometheus/http_test.go`
- Create: `transport/gin/metrics.go`
- Test: `transport/gin/metrics_test.go`

**Interfaces:**
- Consumes: Prometheus collectors and Gin request completion data.
- Produces: `prometheus.NewHTTPMetrics() (*HTTPMetrics, error)`, `Handler() http.Handler`, `Begin()`, `Observe(method, route string, status int, elapsed time.Duration)`, and `gintransport.Metrics(*HTTPMetrics) gin.HandlerFunc`.

- [ ] **Step 1: Add Prometheus dependency**

Run: `go get github.com/prometheus/client_golang@latest`

- [ ] **Step 2: Write failing collector tests**

Assert the private registry exposes Go/process collectors and Tenon metrics named `tenon_http_requests_total`, `tenon_http_request_duration_seconds`, and `tenon_http_requests_in_flight`. Invoke `Begin`, `Observe("GET", "/users/:id", 200, 10*time.Millisecond)`, then scrape `Handler` and assert labels use the route template and status `200`.

- [ ] **Step 3: Write failing Gin metrics tests**

Serve `/users/:id` twice with different concrete IDs and an unmatched path. Scrape metrics and assert both successful requests aggregate under `/users/:id`, the unmatched request uses `unmatched`, and no concrete ID appears in output.

- [ ] **Step 4: Implement collectors and adapter**

Use a private `prometheus.Registry`, register Go/process collectors, and register CounterVec/HistogramVec/Gauge with only bounded labels `method`, `route`, and `status`. Middleware increments in-flight before `c.Next`, decrements with `defer`, then observes using `c.FullPath()` or `unmatched`.

- [ ] **Step 5: Verify and commit**

Run package Race tests, all Race tests, Vet, and `go mod tidy -diff`.

Commit: `git commit -m "feat(observability): add Prometheus HTTP metrics"`

---

### Task 5: OpenTelemetry, Trace Correlation, and Integration Example

**Files:**
- Modify: `go.mod`, `go.sum`, `README.md`
- Create: `observability/otel/provider.go`
- Test: `observability/otel/provider_test.go`
- Create: `transport/gin/tracing.go`
- Test: `transport/gin/tracing_test.go`
- Create: `examples/http/main.go`
- Modify: `docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md`

**Interfaces:**
- Consumes: OpenTelemetry SDK/exporter, otelgin, `logging.WithTraceID`, Gin, and all phase packages.
- Produces: `otel.Config`, `otel.New(context.Context, Config, *slog.Logger) (*Provider, error)`, `otel.NewWithExporter(Config, sdktrace.SpanExporter) (*Provider, error)`, `Provider.TracerProvider()`, `Provider.Propagator()`, `Name`, `Start`, `Stop`, `gintransport.Tracing(serviceName string, provider trace.TracerProvider, propagator propagation.TextMapPropagator)`, and `TraceContext()`.

- [ ] **Step 1: Add OpenTelemetry dependencies**

Run `go get` for `go.opentelemetry.io/otel`, `go.opentelemetry.io/otel/sdk`, `go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc`, and `go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin` at resolved latest compatible versions.

- [ ] **Step 2: Write failing provider tests**

Use `tracetest.NewInMemoryExporter` with `NewWithExporter`, start a span, force flush, and assert service name/version/environment resource attributes and exported span. Assert the propagator injects `traceparent`. Package-internal tests call an unexported constructor with an exporter factory that returns an error: `Required=true` returns the cause; `Required=false` logs the failure and returns a no-op provider. The injected factory is a function argument, not mutable package state. Assert `Stop` shuts down once and implements `app.Component`.

- [ ] **Step 3: Write failing Gin tracing tests**

Use an SDK provider with in-memory exporter. Install `Tracing` then `TraceContext` and a handler that logs via `logging.FromContext`. Send a request with a valid W3C `traceparent`; assert response handling creates a server span and the captured log contains the active Trace ID.

- [ ] **Step 4: Implement provider lifecycle**

`Config` contains `ServiceName`, `ServiceVersion`, `Environment`, `Endpoint`, `Insecure`, `Required`, and `Disabled`. Validate non-empty service name. `Disabled` returns an explicit no-op provider without constructing an exporter. Build a resource with service and deployment attributes, a batch span processor for OTLP and simple span processor for the injected test exporter, `ParentBased(AlwaysSample())`, and a composite TraceContext+Baggage propagator. Do not mutate OpenTelemetry global providers.

- [ ] **Step 5: Implement Gin tracing adapter**

`Tracing` delegates to otelgin with explicit tracer provider and propagator. `TraceContext` runs after instrumentation, reads `trace.SpanContextFromContext`, and adds a valid Trace ID to the request context through `logging.WithTraceID`.

- [ ] **Step 6: Add the complete example and documentation**

The example explicitly wires logger, health registry, Prometheus, no-op/test-disabled telemetry, middleware in the order RequestID → Tracing → TraceContext → AccessLog → Metrics → CORS → Recovery → ErrorHandler. This nesting lets Recovery write the final 500 before Metrics and AccessLog observe the result. It registers health routes, `/metrics`, and `GET /hello`. It runs through `app.New(telemetry, server, readiness)` so shutdown marks readiness down, then stops the server, then closes the exporter, and uses `signal.NotifyContext`. README documents `go run ./examples/http` and the exposed endpoints. Mark roadmap stage 2 completed only after final verification.

- [ ] **Step 7: Final verification and commit**

Run:

```bash
gofmt -w transport observability examples
go mod tidy
go mod tidy -diff
go test -race ./...
go vet ./...
test -z "$(gofmt -l .)"
git diff --check
```

Build and run the example, request `/hello`, `/livez`, `/readyz`, and `/metrics`, send `SIGTERM`, and assert a clean exit.

Commit: `git commit -m "feat(observability): add OpenTelemetry integration"`

## Phase Exit Criteria

- A real ephemeral listener serves and gracefully shuts down.
- Request IDs, application errors, panic recovery, access logs and CORS have Race-tested behavior.
- Health routes use correct status codes without exposing dependency causes.
- Metrics use bounded route-template labels and expose runtime/process metrics.
- W3C propagation creates a server span and logging receives its Trace ID.
- OTLP initialization obeys `Required`; no OpenTelemetry globals are mutated.
- The integrated example builds, serves all documented endpoints, and exits cleanly on `SIGTERM`.
- `go test -race ./...`, `go vet ./...`, formatting, tidy, and independent code review pass.
