# Tenon

Tenon is an opinionated, modular Go framework for building production-ready web APIs.

Tenon currently provides explicit application lifecycle management, layered configuration, contextual structured logging, stable application errors, Gin HTTP transport, health endpoints, Prometheus metrics, and OpenTelemetry tracing. Database, authentication, and CLI packages are added in later v0.1 phases.

## Requirements

- Go 1.26 or Go 1.27

## Verify

```bash
go test -race ./...
go vet ./...
```

## Foundation example

```bash
go run ./examples/foundation
```

## HTTP and observability example

```bash
TENON_HTTP_ADDR=127.0.0.1:8080 go run ./examples/http
curl http://127.0.0.1:8080/hello
curl http://127.0.0.1:8080/livez
curl http://127.0.0.1:8080/readyz
curl http://127.0.0.1:8080/metrics
```

The example keeps OTLP export disabled while retaining explicit trace instrumentation. Production applications enable `observability/otel.Config` and provide an OTLP endpoint or the standard OpenTelemetry environment variables.

## Packages

| Package | Responsibility |
|---|---|
| `app` | Ordered startup, runtime monitoring, rollback, and reverse shutdown |
| `apperr` | Stable error codes with safe client details and wrapped causes |
| `config` | Defaults, YAML, environment, and explicit override loading |
| `logging` | Contextual `slog` construction and sensitive-field redaction |
| `health` | Liveness, readiness, dependency checks, and shutdown state |
| `transport/gin` | Gin server lifecycle, safe errors, middleware, health and observability adapters |
| `observability/prometheus` | Private Prometheus registry and bounded-label HTTP metrics |
| `observability/otel` | Explicit OpenTelemetry SDK, OTLP exporter and W3C propagation lifecycle |

## Stability

Tenon is pre-v1 software. Public APIs may change between minor releases, and every breaking change will include migration notes.
