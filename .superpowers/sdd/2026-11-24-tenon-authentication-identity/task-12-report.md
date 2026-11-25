# Task 12 Report: Strict JSON Identity HTTP API

## Scope

Implemented the reference Identity Gin API in `examples/identity/internal/http` with handler-owned authentication and user-service ports. No database access, migrations, or service interfaces were widened.

## RED

Added `http_test.go` before implementation. The focused command initially failed with the expected missing constructor:

```text
examples/identity/internal/http/http_test.go:65:18: undefined: New
```

The repository's default Go build cache was not writable in this sandbox, so RED/GREEN verification used `GOCACHE=/tmp/tenon-gocache`.

## Implemented

- Strict JSON request decoding with `DisallowUnknownFields`, exactly one JSON value, `application/json` content type, JSON `Accept`, and a 64 KiB `MaxBytesReader` limit.
- Safe token, user, role, and permission DTOs. Passwords, hashes, raw tokens, and service/native error details are never serialized.
- Login, refresh, logout, logout-all, current-user, user management, role catalog, and permission catalog endpoints.
- `Cache-Control: no-store` on login, refresh, logout, and logout-all success and error responses.
- Stable service-error propagation through existing `gintransport.Abort`/`ErrorHandler`, including `WWW-Authenticate: Bearer` for 401 and bounded `Retry-After` for rate limits.
- Exact authentication and authorization route composition: authentication before `users.read`, `users.write`, `roles.read`, or `permissions.read`; `/auth/me` and `/auth/logout-all` require authentication only.
- Decimal pagination with default limit 50, maximum 100, and nonnegative offsets.

## Verification

```text
GOCACHE=/tmp/tenon-gocache CGO_ENABLED=0 go test ./examples/identity/internal/http -count=1  PASS
GOCACHE=/tmp/tenon-gocache CGO_ENABLED=0 go test -race ./examples/identity/internal/http -count=1  PASS
GOCACHE=/tmp/tenon-gocache CGO_ENABLED=0 go vet ./...  PASS
git diff --check  PASS
```

Real TCP listener verification was not required for this transport-only package; the existing sandbox listener limitation remains applicable to end-to-end server checks in the later Task 13.

The repository-wide `CGO_ENABLED=0 go test ./...` also passed for all non-listener packages, with only the pre-existing `transport/gin` server tests failing because this sandbox forbids binding `127.0.0.1:0` (`operation not permitted`).
