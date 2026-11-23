# Tenon

Tenon is an opinionated, modular Go framework for building production-ready web APIs.

The current foundation provides explicit application lifecycle management, layered configuration, contextual structured logging, stable application errors, and readiness checks. HTTP, database, authentication, and CLI packages are added in later v0.1 phases.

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

## Packages

| Package | Responsibility |
|---|---|
| `app` | Ordered startup, runtime monitoring, rollback, and reverse shutdown |
| `apperr` | Stable error codes with safe client details and wrapped causes |
| `config` | Defaults, YAML, environment, and explicit override loading |
| `logging` | Contextual `slog` construction and sensitive-field redaction |
| `health` | Liveness, readiness, dependency checks, and shutdown state |

## Stability

Tenon is pre-v1 software. Public APIs may change between minor releases, and every breaking change will include migration notes.
