# Task 10 Report: Authentication Service, Rotation, and Safe Audit Events

## Scope

Implemented the application authentication service over the Task 9 repository port. The service validates and normalizes login input, performs dummy-hash verification for missing accounts, upgrades stale password hashes atomically with session creation, issues access/refresh pairs, rotates refresh tokens through the repository prepare callback, supports idempotent logout, and emits bounded recorder, audit-log, and tracing observations.

Safe typed errors preserve causes through `Unwrap` while public error text contains only stable authentication messages. Audit records and span attributes contain operation/outcome plus safe user and family IDs; email addresses, passwords, tokens, digests, and native causes are excluded.

## TDD Evidence

The focused RED run was:

```text
CGO_ENABLED=0 GOCACHE=<temporary> go test ./examples/identity/internal/service -run 'TestAuthService' -count=1
...
undefined: service.NewAuthService
undefined: service.AuthConfig
undefined: service.WithAuthClock
undefined: service.WithAuthIDGenerator
FAIL
```

The tests then covered successful login/session creation, indistinguishable invalid credentials, refresh callback material handling, and idempotent logout semantics with narrow repository, limiter, and recorder fakes.

## Verification

```text
CGO_ENABLED=0 GOCACHE=<temporary> go test -race ./examples/identity/internal/service -run 'TestAuthService' -count=1
ok

CGO_ENABLED=0 GOCACHE=<temporary> go test ./examples/identity/internal/service -count=1
ok

CGO_ENABLED=0 GOCACHE=<temporary> go vet ./...
ok

git diff --check
ok
```

## Review Fix Round 1

Repository lookup failures now distinguish only the repository's `gorm.ErrRecordNotFound` sentinel. Missing users and malformed credential hashes retain the same safe `invalid_credentials` fields while wrapping their causes for `errors.Is`; infrastructure failures map to a safe unavailable error with the native cause hidden from public text. Login rejects negative limiter delays fail-closed, pre-cancelled operations emit fixed error observations, and LogoutAll accepts only canonical UUIDv7 subjects before repository use or audit logging.
